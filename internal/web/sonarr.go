package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
)

func (s *server) sonarrWebhook(w http.ResponseWriter, r *http.Request) {
	var event struct {
		Type        string            `json:"eventType"`
		Batch       []json.RawMessage `json:"episodeFiles"`
		EpisodeFile *struct {
			Path      string `json:"path"`
			MediaInfo struct {
				Width  int `json:"width"`
				Height int `json:"height"`
			} `json:"mediaInfo"`
		} `json:"episodeFile"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || !utf8.Valid(body) || json.Unmarshal(body, &event) != nil || strings.TrimSpace(event.Type) == "" {
		failure(w, 400, "invalid Sonarr event")
		return
	}
	if event.Type != "Download" || (event.EpisodeFile == nil && event.Batch != nil) {
		w.WriteHeader(204)
		return
	}
	file := event.EpisodeFile
	if file == nil || !filepath.IsAbs(file.Path) || strings.HasSuffix(file.Path, string(filepath.Separator)) ||
		strings.ContainsRune(file.Path, 0) {
		respondError(w, media.ErrInvalid)
		return
	}
	for _, part := range strings.Split(file.Path, string(filepath.Separator)) {
		if part == "." || part == ".." {
			respondError(w, media.ErrInvalid)
			return
		}
	}
	path, err := filepath.Rel(s.lib.Name(), file.Path)
	if err != nil || !filepath.IsLocal(path) || path == "." {
		respondError(w, media.ErrInvalid)
		return
	}
	if file.MediaInfo.Width != 1920 || file.MediaInfo.Height != 1080 {
		w.WriteHeader(204)
		return
	}
	output, err := media.Output(path)
	if err != nil {
		w.WriteHeader(204)
		return
	}

	s.changes.Lock()
	defer s.changes.Unlock()
	// Check active jobs first: the worker publishes before clearing the active job.
	active, err := s.store.Active(output)
	if err != nil {
		respondError(w, err)
		return
	}
	if active {
		w.WriteHeader(204)
		return
	}
	output, err = s.lib.EnqueuePath(path)
	if errors.Is(err, media.ErrExists) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		respondError(w, err)
		return
	}
	marked, err := s.lib.UpscaleMarked(path)
	if err != nil {
		respondError(w, err)
		return
	}
	if !marked {
		w.WriteHeader(204)
		return
	}
	id, err := s.store.Enqueue(path, output, normalPriority, false)
	if errors.Is(err, queue.ErrConflict) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		respondError(w, err)
		return
	}
	queued(w, id)
}
