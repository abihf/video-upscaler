package web

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
	"github.com/abihf/video-upscaler/internal/worker"
)

type server struct {
	store   *queue.Store
	lib     *media.Library
	worker  *worker.Worker
	changes sync.Mutex // serialize enqueue and removal
}

const normalPriority = 3

func New(store *queue.Store, lib *media.Library, w *worker.Worker, password, apiKey string, assets fs.FS) (http.Handler, error) {
	passDigest, keyDigest := sha256.Sum256([]byte(password)), sha256.Sum256([]byte(apiKey))
	if strings.TrimSpace(password) == "" || strings.TrimSpace(apiKey) == "" || subtle.ConstantTimeCompare(passDigest[:], keyDigest[:]) == 1 {
		return nil, errors.New("UPSCALER_DASHBOARD_PASSWORD and UPSCALER_API_KEY must be nonempty and different")
	}
	return newHandler(store, lib, w, password, apiKey, assets, false), nil
}

func NewDev(store *queue.Store, lib *media.Library, w *worker.Worker, apiKey string) http.Handler {
	return newHandler(store, lib, w, "", apiKey, nil, true)
}

func newHandler(store *queue.Store, lib *media.Library, w *worker.Worker, password, apiKey string, assets fs.FS, dev bool) http.Handler {
	passDigest, keyDigest := sha256.Sum256([]byte(password)), sha256.Sum256([]byte(apiKey))
	s := &server{store: store, lib: lib, worker: w}
	dashboard := http.NewServeMux()
	dashboard.HandleFunc("GET /dashboard/api/jobs", s.jobs)
	dashboard.HandleFunc("POST /dashboard/api/jobs", s.enqueue)
	dashboard.HandleFunc("GET /dashboard/api/files", s.files)
	dashboard.HandleFunc("POST /dashboard/api/jobs/{id}/cancel", s.cancel)
	dashboard.HandleFunc("POST /dashboard/api/jobs/{id}/retry", s.retry)
	dashboard.HandleFunc("POST /dashboard/api/files/remove-upscaled", s.remove)
	basic := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if dev {
				host := r.Host
				if h, _, err := net.SplitHostPort(host); err == nil {
					host = h
				}
				if !net.ParseIP(strings.Trim(host, "[]")).IsLoopback() && !strings.EqualFold(host, "localhost") {
					failure(w, 403, "development dashboard requires a loopback host")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			username, password, ok := r.BasicAuth()
			if !ok || !equalDigest(username, sha256.Sum256([]byte("admin"))) || !equalDigest(password, passDigest) {
				w.Header().Set("WWW-Authenticate", `Basic realm="video-upscaler", charset="UTF-8"`)
				failure(w, 401, "authentication required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	mux := http.NewServeMux()
	mux.Handle("/dashboard/api/", basic(http.NewCrossOriginProtection().Handler(dashboard)))
	if strings.TrimSpace(apiKey) != "" {
		requireAPIKey := func(next http.HandlerFunc, allowAPIKeyHeader bool) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				scheme, key, ok := strings.Cut(r.Header.Get("Authorization"), " ")
				validBearer := ok && strings.EqualFold(scheme, "Bearer") && equalDigest(key, keyDigest)
				if !validBearer && !(allowAPIKeyHeader && equalDigest(r.Header.Get("X-API-Key"), keyDigest)) {
					w.Header().Set("WWW-Authenticate", "Bearer")
					failure(w, 401, "authentication required")
					return
				}
				next(w, r)
			}
		}
		mux.HandleFunc("POST /api/v1/jobs", requireAPIKey(s.enqueue, false))
		mux.HandleFunc("POST /api/v1/webhooks/sonarr", requireAPIKey(s.sonarrWebhook, true))
	}
	if assets != nil {
		mux.Handle("GET /{$}", basic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/dashboard/queue", http.StatusFound)
		})))
		index := basic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			content, err := fs.ReadFile(assets, "index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(content))
		}))
		for _, path := range []string{"GET /dashboard/{$}", "GET /dashboard/queue", "GET /dashboard/history", "GET /dashboard/files", "GET /dashboard/files/{path...}"} {
			mux.Handle(path, index)
		}
		mux.Handle("/", basic(http.FileServerFS(assets)))
	}
	return mux
}

func equalDigest(s string, expected [sha256.Size]byte) bool {
	digest := sha256.Sum256([]byte(s))
	return subtle.ConstantTimeCompare(digest[:], expected[:]) == 1
}

func jsonResponse(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func failure(w http.ResponseWriter, status int, message string) {
	jsonResponse(w, status, map[string]string{"error": message})
}

func respondError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, media.ErrInvalid):
		failure(w, 400, media.ErrInvalid.Error())
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, queue.ErrMissing):
		failure(w, 404, "file or job not found")
	case errors.Is(err, media.ErrExists), errors.Is(err, queue.ErrConflict):
		failure(w, 409, err.Error())
	default:
		slog.Error("dashboard request failed", "error", err)
		failure(w, 500, "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err == nil && utf8.Valid(body) {
		decoder := json.NewDecoder(strings.NewReader(string(body)))
		decoder.DisallowUnknownFields()
		if decoder.Decode(dst) == nil && decoder.Decode(new(any)) == io.EOF {
			return true
		}
	}
	failure(w, 400, "invalid JSON body")
	return false
}

func (s *server) enqueue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path     string `json:"path"`
		Priority string `json:"priority"`
		Force    bool   `json:"force"`
	}
	body.Priority = "default"
	if !decode(w, r, &body) {
		return
	}
	priority, ok := map[string]int{"high": 1, "default": normalPriority, "scan": 4, "low": 5}[body.Priority]
	if !ok || body.Path == "" {
		failure(w, 400, "valid path and priority required")
		return
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	id, err := s.enqueueLocked(body.Path, priority, body.Force)
	if err != nil {
		respondError(w, err)
		return
	}
	queued(w, id)
}

// enqueueLocked validates the library path and enqueues it. Callers must hold s.changes.
func (s *server) enqueueLocked(path string, priority int, force bool) (int64, error) {
	output, err := s.lib.EnqueuePath(path)
	if err != nil {
		return 0, err
	}
	return s.store.Enqueue(path, output, priority, force)
}

func (s *server) retry(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		failure(w, 404, "job not found")
		return
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	job, err := s.store.Get(id)
	if err != nil {
		respondError(w, err)
		return
	}
	if job.Status != "failed" && job.Status != "cancelled" {
		respondError(w, queue.ErrConflict)
		return
	}
	newID, err := s.enqueueLocked(job.Input, job.Priority, false)
	if err != nil {
		respondError(w, err)
		return
	}
	queued(w, newID)
}

func queued(w http.ResponseWriter, id int64) {
	jsonResponse(w, 202, struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}{id, "queued"})
}

func (s *server) jobs(w http.ResponseWriter, r *http.Request) {
	view, page := r.URL.Query().Get("view"), 1
	if view == "" {
		view = "queue"
	}
	if view != "queue" && view != "history" {
		failure(w, 400, "invalid view")
		return
	}
	if value := r.URL.Query().Get("page"); value != "" {
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil || n < 1 {
			failure(w, 400, "invalid page")
			return
		}
		page = int(n)
	}
	jobs, err := s.store.List(view, page)
	if err != nil {
		respondError(w, err)
		return
	}
	var progress *worker.Progress
	if view == "queue" {
		progress = s.worker.Progress()
	}
	jsonResponse(w, 200, struct {
		Jobs     []queue.Job      `json:"jobs"`
		Progress *worker.Progress `json:"progress"`
	}{jobs, progress})
}

func (s *server) files(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir = "."
	}
	files, err := s.lib.List(dir)
	if err != nil {
		respondError(w, err)
		return
	}
	jsonResponse(w, 200, map[string][]media.Entry{"files": files})
}

func (s *server) cancel(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		failure(w, 404, "job not found")
		return
	}
	if err := s.store.Cancel(id); err != nil {
		respondError(w, err)
		return
	}
	s.worker.SignalCancel(id)
	w.WriteHeader(202)
}

func (s *server) remove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &body) {
		return
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	active, err := s.store.Active(body.Path)
	if err == nil {
		if active {
			err = queue.ErrConflict
		} else {
			err = s.lib.RemoveUpscaled(body.Path)
		}
	}
	if err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(204)
}
