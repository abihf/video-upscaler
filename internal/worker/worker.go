package worker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/abihf/video-upscaler/internal/activities"
	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
	"github.com/abihf/video-upscaler/internal/utils/ffprog"
)

type Worker struct {
	store *queue.Store
	lib   *media.Library
	temp  string

	mu          sync.Mutex
	id          int64
	cancel      context.CancelFunc
	progress    *ffprog.Progress
	totalFrames int64
}

type Progress struct {
	ID      int64  `json:"id"`
	FPS     string `json:"fps"`
	Time    string `json:"time"`
	Percent *int   `json:"percent,omitempty"`
	// Remaining is HH:MM:SS, omitted when it cannot be estimated.
	Remaining string `json:"remaining,omitempty"`
}

func New(store *queue.Store, lib *media.Library, temp string) *Worker {
	return &Worker{store: store, lib: lib, temp: temp}
}

func (w *Worker) Progress() *Progress {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.id == 0 {
		return nil
	}
	p := &Progress{ID: w.id}
	if w.progress != nil {
		var frame int64
		p.FPS, p.Time, frame = w.progress.Values()
		if frame >= 0 && w.totalFrames > 0 {
			percent := int(100 * float64(min(frame, w.totalFrames)) / float64(w.totalFrames))
			p.Percent = &percent
		}
		if frame >= 0 && frame < w.totalFrames {
			p.Remaining = remaining(w.totalFrames-frame, p.FPS)
		}
	}
	return p
}

// remaining formats ceil(frames / fps) as HH:MM:SS, or returns "" when the rate is invalid.
func remaining(frames int64, fps string) string {
	rate, err := strconv.ParseFloat(fps, 64)
	if err != nil || rate <= 0 || math.IsInf(rate, 0) || math.IsNaN(rate) {
		return ""
	}
	seconds := math.Ceil(float64(frames) / rate)
	if math.IsInf(seconds, 0) || math.IsNaN(seconds) || seconds >= 1<<63 {
		return ""
	}
	s := int64(seconds)
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s%3600/60, s%60)
}

func (w *Worker) SignalCancel(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.id == id {
		w.cancel()
	}
}

func (w *Worker) Run(ctx context.Context) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		job, err := w.store.Claim()
		switch {
		case errors.Is(err, queue.ErrMissing):
			select {
			case <-tick.C:
			case <-ctx.Done():
			}
		case err != nil:
			return err
		default:
			if err := w.run(ctx, job); err != nil {
				return fmt.Errorf("job %d: %w", job.ID, err)
			}
		}
	}
	return nil
}

func (w *Worker) run(parent context.Context, job queue.Job) error {
	return w.attempt(parent, job, w.lib.Link)
}

func (w *Worker) attempt(parent context.Context, job queue.Job, link func(string, string) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	w.mu.Lock()
	w.id, w.cancel = job.ID, cancel
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.id, w.cancel, w.progress = 0, nil, nil
		w.totalFrames = 0
		w.mu.Unlock()
	}()
	current, err := w.store.Get(job.ID)
	if err != nil {
		return err
	}
	if current.Cancel {
		return w.store.Finish(job.ID, "cancelled", "")
	}
	if parent.Err() != nil {
		return nil
	}
	if err := w.eligible(job); err != nil {
		return w.store.Finish(job.ID, "failed", err.Error())
	}

	var scratch, stage string
	defer func() {
		if parent.Err() != nil {
			// Stage commands have waited for their children. Scratch is disposable;
			// the recorded staging inode is the only recovery evidence.
			w.clean("", scratch)
		}
	}()
	finish := func(cause error, retry bool) error {
		if parent.Err() != nil {
			return nil // keep the running record and staging file for recovery
		}
		var err error
		if retry && job.Attempt < 2 {
			err = w.store.Retry(job.ID, cause.Error())
		} else {
			err = w.store.Finish(job.ID, "failed", cause.Error())
		}
		if err == nil {
			w.clean(stage, scratch)
		}
		return err
	}
	prefix := filepath.Base(job.Output)
	if len(prefix) > 240 {
		// Leave room for the random suffix within Linux's usual 255-byte limit.
		prefix = strings.ToValidUTF8(prefix[:240], "")
	}
	scratch, err = os.MkdirTemp(w.temp, prefix+"-*")
	if err != nil {
		return finish(err, false)
	}
	input := filepath.Join(w.lib.Name(), job.Input)
	cacheDir := filepath.Join(w.temp, "bestsource-cache")
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return finish(err, false)
	}
	cachePrefix := filepath.Base(input)
	if len(cachePrefix) > 160 {
		// Leave room for the hash and the suffix BestSource appends.
		cachePrefix = strings.ToValidUTF8(cachePrefix[:160], "")
	}
	cacheFile := filepath.Join(cacheDir, fmt.Sprintf("%s-%x", cachePrefix, sha256.Sum256([]byte(input))))
	probeCtx, stop := context.WithTimeout(ctx, 6*time.Hour)
	info, err := activities.Info(probeCtx, input, cacheFile, scratch)
	stop()
	if err != nil {
		return finish(err, true)
	}
	progress, err := ffprog.Start()
	if err != nil {
		return finish(err, false)
	}
	defer progress.Close()
	totalFrames, parseErr := strconv.ParseInt(info["Frames"], 10, 64)
	if parseErr != nil {
		totalFrames = 0
	}
	w.mu.Lock()
	w.progress = progress
	w.totalFrames = totalFrames
	w.mu.Unlock()
	encodeCtx, stop := context.WithTimeout(ctx, 6*time.Hour)
	video, err := activities.Upscale(encodeCtx, input, cacheFile, scratch, info, progress)
	stop()
	if err != nil {
		return finish(err, true)
	}
	if ctx.Err() != nil {
		return finish(ctx.Err(), false)
	}
	stage = filepath.Join(filepath.Dir(job.Output), ".upscale-"+rand.Text()+".mkv")
	file, err := w.lib.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		stage = "" // never clean a path we did not create
		return finish(err, false)
	}
	closeErr := file.Close()
	if err := w.store.Stage(job.ID, stage); err != nil {
		return err
	}
	if closeErr != nil {
		return finish(closeErr, false)
	}
	muxCtx, stop := context.WithTimeout(ctx, 6*time.Hour)
	err = activities.Merge(muxCtx, input, video, scratch, filepath.Join(w.lib.Name(), stage))
	stop()
	if err != nil {
		return finish(err, true)
	}
	staged, err := w.lib.Lstat(stage)
	if err != nil {
		return finish(err, true)
	}
	if !staged.Mode().IsRegular() || staged.Size() == 0 {
		return finish(errors.New("invalid staged mux"), true)
	}
	if err := w.syncMux(stage, job.Input); err != nil {
		return finish(err, true)
	}
	if ctx.Err() != nil {
		return finish(ctx.Err(), false)
	}
	// Recheck both naming rules now that a potentially long encode is done.
	if err := w.eligible(job); err != nil {
		return finish(err, false)
	}
	if err := w.store.BeginPublish(job.ID); err != nil {
		if errors.Is(err, queue.ErrConflict) {
			return finish(err, false)
		}
		return err
	}
	if linkErr := link(stage, job.Output); linkErr != nil {
		// NFS may apply the link and then report an error. Never discard
		// the staging inode unless failure is definitive.
		same, inspectErr := w.sameRegularFile(stage, job.Output)
		if !same {
			if (inspectErr == nil && errors.Is(linkErr, fs.ErrExist)) ||
				((inspectErr == nil || errors.Is(inspectErr, fs.ErrNotExist)) &&
					isLinkRejection(linkErr)) {
				return finish(fmt.Errorf("publish hard link: %w", linkErr), false)
			}
			return fmt.Errorf("hard link outcome uncertain: %w", errors.Join(linkErr, inspectErr))
		}
	}
	// From here on, preserve the staging inode on any error for startup recovery.
	if err := w.sync(filepath.Dir(job.Output)); err != nil {
		return err
	}
	if err := w.store.Finish(job.ID, "succeeded", ""); err != nil {
		return err
	}
	w.clean(stage, scratch)
	return nil
}

func (w *Worker) eligible(job queue.Job) error {
	output, err := w.lib.EnqueuePath(job.Input)
	if err == nil && output != job.Output {
		return media.ErrInvalid
	}
	return err
}

func (w *Worker) sync(path string) error {
	f, err := w.lib.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func (w *Worker) syncMux(stage, input string) error {
	source, err := w.lib.Lstat(input)
	if err != nil {
		return err
	}
	staged, err := w.lib.Open(stage)
	if err != nil {
		return err
	}
	defer staged.Close()
	// Preserve source read access for media players, without granting write access.
	if err := staged.Chmod(0600 | source.Mode().Perm()&0044); err != nil {
		return err
	}
	return staged.Sync()
}

func (w *Worker) clean(stage, scratch string) {
	if stage != "" {
		if err := w.lib.Remove(stage); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("clean staging", "path", stage, "error", err)
		}
	}
	if scratch != "" {
		if err := os.RemoveAll(scratch); err != nil {
			slog.Warn("clean scratch", "path", scratch, "error", err)
		}
	}
}

func (w *Worker) Recover(ctx context.Context) error {
	jobs, err := w.store.Interrupted()
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if job.Stage != "" && (!strings.HasPrefix(filepath.Base(job.Stage), ".upscale-") ||
			filepath.Dir(job.Stage) != filepath.Dir(job.Output)) {
			return fmt.Errorf("job %d has invalid staging path", job.ID)
		}
		published, err := w.published(job)
		if err != nil {
			return err
		}
		switch {
		case published:
			if err := w.sync(filepath.Dir(job.Output)); err != nil {
				return err
			}
			err = w.store.Finish(job.ID, "succeeded", "")
		case job.Cancel:
			err = w.store.Finish(job.ID, "cancelled", "")
		default:
			const interrupted = "interrupted before publication"
			switch eligibility := w.eligible(job); {
			case eligibility != nil:
				err = w.store.Finish(job.ID, "failed", eligibility.Error())
			case job.Attempt < 2:
				err = w.store.Retry(job.ID, interrupted)
			default:
				err = w.store.Finish(job.ID, "failed", interrupted)
			}
		}
		if err != nil {
			return err
		}
		w.clean(job.Stage, "")
	}
	return nil
}

func (w *Worker) published(job queue.Job) (bool, error) {
	if job.Stage == "" || !job.Publishing {
		return false, nil
	}
	same, err := w.sameRegularFile(job.Stage, job.Output)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return same, err
}

func (w *Worker) sameRegularFile(stagePath, outputPath string) (bool, error) {
	stage, err := w.lib.Lstat(stagePath)
	if err != nil {
		return false, err
	}
	out, err := w.lib.Lstat(outputPath)
	if err != nil {
		return false, err
	}
	return stage.Mode().IsRegular() && out.Mode().IsRegular() && os.SameFile(stage, out), nil
}

func isLinkRejection(err error) bool {
	return errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EMLINK) ||
		errors.Is(err, fs.ErrPermission)
}
