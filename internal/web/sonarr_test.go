package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
)

func TestSonarrWebhook(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "media")
	season := filepath.Join(root, "Show", "Season 1")
	if err := os.MkdirAll(season, 0700); err != nil {
		t.Fatal(err)
	}
	lib, err := media.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	store, err := queue.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h, err := New(store, lib, nil, "password", "api-key", nil)
	if err != nil {
		t.Fatal(err)
	}

	const route = "/api/v1/webhooks/sonarr"
	send := func(t *testing.T, h http.Handler, key, body string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", route, strings.NewReader(body))
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body)
		}
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(season, "Show.S01E01.1080p.mkv")
	write(source)
	payload := func(path, info string) string {
		return fmt.Sprintf(`{"eventType":"Download","series":{"title":"Show"},"episodeFile":{"path":%q,"sourcePath":"/downloads/other.mkv","quality":"WEBDL-1080p","mediaInfo":%s}}`, path, info)
	}
	const hd = `{"width":1920,"height":1080,"videoCodec":"h264"}`
	body := payload(source, hd)

	t.Run("authentication and no-op events", func(t *testing.T) {
		send(t, NewDev(store, lib, nil, ""), "api-key", body, 404)
		send(t, h, "", body, 401)
		send(t, h, "wrong", body, 401)
		send(t, h, "api-key", `{"eventType":"Test"}`, 204)
		send(t, h, "api-key", `{"eventType":"Grab"}`, 204)
		send(t, h, "api-key", `{"eventType":"Download","episodeFiles":[]}`, 204)
	})
	t.Run("custom API key header", func(t *testing.T) {
		for _, tc := range []struct {
			path string
			key  string
			want int
		}{
			{route, "api-key", http.StatusNoContent},
			{route, "wrong", http.StatusUnauthorized},
			{"/api/v1/jobs", "api-key", http.StatusUnauthorized},
		} {
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(`{"eventType":"Test"}`))
			r.Header.Set("x-api-key", tc.key)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Errorf("%s: got %d, want %d: %s", tc.path, w.Code, tc.want, w.Body)
			}
		}
	})
	t.Run("invalid data", func(t *testing.T) {
		for _, bad := range []string{
			`{`, `null`, body + `{}`, body + "\xff", body + strings.Repeat(" ", 65536),
			`{"eventType":"Download"}`, payload("", hd), payload("relative.1080p.mkv", hd),
			payload(season+"/../Season 1/Show.S01E01.1080p.mkv", hd),
			payload(root+"-other/Show.S01E01.1080p.mkv", hd),
		} {
			send(t, h, "api-key", bad, 400)
		}
	})
	t.Run("file path with trailing slash", func(t *testing.T) {
		send(t, h, "api-key", payload(source+"/", hd), 400)
	})
	t.Run("file used as directory", func(t *testing.T) {
		send(t, h, "api-key", payload(source+"/Nested.1080p.mkv", hd), 400)
	})
	t.Run("dimensions and output naming", func(t *testing.T) {
		write(filepath.Join(root, ".upscale"))
		for _, info := range []string{`null`, `{"width":1280,"height":720}`, `{"width":3840,"height":2160}`, `{"width":1920,"height":800}`} {
			send(t, h, "api-key", payload(source, info), 204)
		}
		send(t, h, "api-key", payload(filepath.Join(season, "Show.mkv"), hd), 204)
		send(t, h, "api-key", payload(filepath.Join(season, "missing.1080p.mkv"), hd), 404)
		link := filepath.Join(season, "Link.1080p.mkv")
		if err := os.Symlink(source, link); err != nil {
			t.Fatal(err)
		}
		send(t, h, "api-key", payload(link, hd), 400)
		link = filepath.Join(root, "Alias")
		if err := os.Symlink(season, link); err != nil {
			t.Fatal(err)
		}
		send(t, h, "api-key", payload(filepath.Join(link, filepath.Base(source)), hd), 400)
		if err := os.Remove(filepath.Join(root, ".upscale")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("inherited marker and deduplication", func(t *testing.T) {
		send(t, h, "api-key", body, 204)
		write(filepath.Join(root, "Show", ".upscale"))
		other := filepath.Join(season, "Show.S01E02.1080p.mkv")
		write(other)
		write(filepath.Join(season, "Alternate.S01E02.2160p.mkv"))
		send(t, h, "api-key", payload(other, hd), 204)
		other = filepath.Join(season, "Show.S01E03.1080p.mkv")
		write(other)
		write(filepath.Join(season, "Show.S01E03.2160p.mkv"))
		send(t, h, "api-key", payload(other, hd), 204)
		send(t, h, "api-key", body, 202)
		send(t, h, "api-key", body, 204)
		job, err := store.Claim()
		if err != nil {
			t.Fatal(err)
		}
		send(t, h, "api-key", body, 204)
		write(filepath.Join(root, job.Output))
		if err := store.Finish(job.ID, "succeeded", ""); err != nil {
			t.Fatal(err)
		}
		send(t, h, "api-key", body, 204)
	})
	jobs, err := store.List("history", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Input != "Show/Season 1/Show.S01E01.1080p.mkv" ||
		jobs[0].Output != "Show/Season 1/Show.S01E01.2160p.mkv" || jobs[0].Priority != 3 {
		t.Fatalf("unexpected jobs: %+v", jobs)
	}
	jobs, err = store.List("queue", 1)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("unexpected active jobs: %+v, %v", jobs, err)
	}
}
