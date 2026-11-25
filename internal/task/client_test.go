package task

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
)

func TestRemoveRejectsRawUnsafePathsWithoutRequest(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(204)
	}))
	defer server.Close()
	t.Setenv("UPSCALER_MEDIA_ROOT", dir)
	t.Setenv("UPSCALER_DASHBOARD_PASSWORD", "secret")
	t.Setenv("UPSCALER_URL", server.URL)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	badDir := filepath.Join(dir, "bad\xff")
	if err := os.Mkdir(badDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(badDir)
	for _, path := range []string{
		dir + "/missing/../movie.2160p.mkv",
		dir + "/link/../movie.2160p.mkv",
		"missing/../movie.2160p.mkv",
		dir + "/movie\xff.2160p.mkv",
		"valid-name-in-invalid-directory.2160p.mkv",
	} {
		if err := RemoveUpscaled(context.Background(), path); err == nil {
			t.Errorf("accepted unsafe removal path %q", path)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("sent %d destructive requests", got)
	}
}

func TestScanSendsOnlyUnmatchedEpisodes(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Mkdir(filepath.Join(dir, "show"), 0700))
	for _, file := range []string{"show/S01E01.1080p.mkv", "show/S01E02.1080p.mkv", "show/alt.S01E02.2160p.mkv", "movie.1080p.mkv"} {
		must(os.WriteFile(filepath.Join(dir, file), nil, 0600))
	}
	paths := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != "POST" || r.URL.Path != "/api/v1/jobs" || r.Header.Get("Authorization") != "Bearer machine" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || body["priority"] != "scan" || body["output"] != nil {
			t.Errorf("bad enqueue request %v, %v", r, body)
			w.WriteHeader(400)
			return
		}
		if path, ok := body["path"].(string); ok {
			paths <- path
		}
		w.WriteHeader(202)
		_, _ = io.WriteString(w, `{"id":1,"status":"queued"}`)
	}))
	defer server.Close()
	t.Setenv("UPSCALER_MEDIA_ROOT", dir)
	t.Setenv("UPSCALER_API_KEY", "machine")
	t.Setenv("UPSCALER_URL", server.URL)
	must(Scan(context.Background(), dir))
	close(paths)
	var got []string
	for path := range paths {
		got = append(got, path)
	}
	if !slices.Equal(got, []string{"show/S01E01.1080p.mkv"}) {
		t.Fatal(got)
	}
}
