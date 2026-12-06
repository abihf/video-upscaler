package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
	"github.com/abihf/video-upscaler/internal/worker"
)

func TestDashboardRoutes(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":    {Data: []byte("<html>dashboard</html>")},
		"assets/app.js": {Data: []byte("app")},
	}
	h := newHandler(nil, nil, nil, "password", "api-key", assets, false)
	for _, tc := range []struct {
		path string
		auth bool
		code int
		body string
	}{
		{"/", true, 302, ""},
		{"/", false, 401, ""},
		{"/dashboard/", true, 200, "dashboard"},
		{"/dashboard/history", true, 200, "dashboard"},
		{"/dashboard/files/Title/Season%20%231", true, 200, "dashboard"},
		{"/dashboard/files/Title/S1", false, 401, ""},
		{"/assets/app.js", true, 200, "app"},
		{"/dashboard/api/not-found", true, 404, ""},
		{"/dashboard/not-found", true, 404, ""},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		if tc.auth {
			r.SetBasicAuth("admin", "password")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("%s: got %d %q, want %d containing %q", tc.path, w.Code, w.Body.String(), tc.code, tc.body)
		}
		if tc.path == "/" && tc.auth && w.Header().Get("Location") != "/dashboard/queue" {
			t.Errorf("root redirect: got %q", w.Header().Get("Location"))
		}
	}
}

func TestDevDashboardWithoutCredentials(t *testing.T) {
	lib, err := media.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	h := NewDev(nil, lib, nil, "")
	for _, tc := range []struct {
		method, url, origin string
		want                int
	}{
		{"GET", "http://127.0.0.1:5173/dashboard/api/files", "", 200},
		{"GET", "http://example.test/dashboard/api/files", "", 403},
		{"POST", "http://127.0.0.1:5173/dashboard/api/jobs", "https://example.test", 403},
		{"POST", "http://127.0.0.1:8080/api/v1/jobs", "", 404},
	} {
		r := httptest.NewRequest(tc.method, tc.url, nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		if res.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.url, res.Code, tc.want)
		}
	}
}

func TestHTTPAuthEligibilityAndRemoval(t *testing.T) {
	lib, err := media.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	store, err := queue.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	w := worker.New(store, lib, t.TempDir())
	h, err := New(store, lib, w, "password", "api-key", nil)
	if err != nil {
		t.Fatal(err)
	}
	req := func(method, route, auth, body string, cross bool, want int) {
		t.Helper()
		r := httptest.NewRequest(method, "http://dashboard.local"+route, strings.NewReader(body))
		if auth == "basic" {
			r.SetBasicAuth("admin", "password")
		} else {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		if cross {
			r.Header.Set("Origin", "https://elsewhere.example")
		}
		res := httptest.NewRecorder()
		h.ServeHTTP(res, r)
		if res.Code != want {
			t.Fatalf("%s %s got %d want %d: %s", method, route, res.Code, want, res.Body)
		}
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(lib.Name(), path), []byte(path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const external = "/api/v1/jobs"
	const internal = "/dashboard/api/jobs"
	const remove = "/dashboard/api/files/remove-upscaled"
	const body = `{"path":"e.1080p.mkv"}`
	const target = `{"path":"e.2160p.mkv"}`
	write("e.1080p.mkv")
	req("POST", external, "basic", body, false, 401)
	req("POST", internal, "api-key", body, false, 401)
	req("POST", internal, "basic", body, true, 403)
	req("POST", external, "api-key", `{"path":"e.1080p.mkv","output":"bad"}`, false, 400)
	req("POST", external, "api-key", `{"path":"missing.1080p.mkv"}`, false, 404)
	req("POST", external, "api-key", body, false, 202)
	req("POST", internal, "basic", body, false, 409)
	write("e.2160p.mkv")
	req("POST", remove, "api-key", target, false, 401)
	req("POST", remove, "basic", target, false, 409)
	req("POST", internal+"/2/cancel", "basic", "", false, 404)
	req("POST", internal+"/1/cancel", "basic", "", false, 202)
	req("POST", internal+"/1/cancel", "basic", "", false, 409)
	req("POST", internal, "basic", body, false, 409)
	req("POST", external, "api-key", body, false, 409)
	req("POST", remove, "basic", body, false, 400)
	req("POST", remove, "basic", target, true, 403)
	req("POST", remove, "basic", target, false, 204)
	if _, err := lib.Stat("e.1080p.mkv"); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Stat("e.2160p.mkv"); !os.IsNotExist(err) {
		t.Fatalf("target not removed: %v", err)
	}
	req("GET", internal+"?view=history&page=1", "basic", "", false, 200)
	req("GET", "/dashboard/api/files", "basic", "", false, 200)
}

func retryFixture(t *testing.T) (http.Handler, *queue.Store, *media.Library) {
	t.Helper()
	lib, err := media.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.Close() })
	store, err := queue.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h, err := New(store, lib, worker.New(store, lib, t.TempDir()), "password", "api-key", nil)
	if err != nil {
		t.Fatal(err)
	}
	return h, store, lib
}

func writeLibraryFile(t *testing.T, lib *media.Library, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(lib.Name(), name), []byte(name), 0600); err != nil {
		t.Fatal(err)
	}
}

// seedJob inserts a job and moves it to state: "failed" (claimed, then finished), "cancelled", or stays "queued".
func seedJob(t *testing.T, store *queue.Store, input, state string, priority int) int64 {
	t.Helper()
	output, err := media.Output(input)
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.Enqueue(input, output, priority, false)
	if err != nil {
		t.Fatal(err)
	}
	switch state {
	case "failed":
		job, err := store.Claim()
		if err != nil || job.ID != id {
			t.Fatalf("claimed job %d, %v; want %d", job.ID, err, id)
		}
		if err := store.Finish(id, "failed", "boom"); err != nil {
			t.Fatal(err)
		}
	case "cancelled":
		if err := store.Cancel(id); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func postRetry(h http.Handler, id int64, auth string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", fmt.Sprintf("http://dashboard.local/dashboard/api/jobs/%d/retry", id), nil)
	if auth == "basic" {
		r.SetBasicAuth("admin", "password")
	} else {
		r.Header.Set("Authorization", "Bearer "+auth)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, r)
	return res
}

func TestHTTPRetryFailedAndCancelled(t *testing.T) {
	for _, state := range []string{"failed", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			h, store, lib := retryFixture(t)
			input := "retry." + state + ".1080p.mkv"
			writeLibraryFile(t, lib, input)
			id := seedJob(t, store, input, state, 1)
			before, err := store.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if res := postRetry(h, id, "api-key"); res.Code != 401 {
				t.Fatalf("bearer retry got %d, want 401", res.Code)
			}
			res := postRetry(h, id, "basic")
			if res.Code != 202 {
				t.Fatalf("retry got %d, want 202: %s", res.Code, res.Body)
			}
			var got struct {
				ID     int64  `json:"id"`
				Status string `json:"status"`
			}
			if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if got.ID == id || got.Status != "queued" {
				t.Fatalf("response %+v, want a new queued job", got)
			}
			fresh, err := store.Get(got.ID)
			if err != nil {
				t.Fatal(err)
			}
			output, err := media.Output(input)
			if err != nil {
				t.Fatal(err)
			}
			if fresh.Status != "queued" || fresh.Attempt != 0 || fresh.Input != input || fresh.Output != output || fresh.Priority != 1 {
				t.Fatalf("fresh job %+v", fresh)
			}
			after, err := store.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if after != before {
				t.Fatalf("original job changed: before %+v, after %+v", before, after)
			}
		})
	}
}

func TestHTTPRetryRejections(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, store *queue.Store, lib *media.Library) int64
		want  int
	}{
		{"missing job", func(t *testing.T, store *queue.Store, lib *media.Library) int64 {
			return 999
		}, 404},
		{"missing source", func(t *testing.T, store *queue.Store, lib *media.Library) int64 {
			return seedJob(t, store, "gone.1080p.mkv", "failed", 1)
		}, 404},
		{"existing output", func(t *testing.T, store *queue.Store, lib *media.Library) int64 {
			writeLibraryFile(t, lib, "out.1080p.mkv")
			writeLibraryFile(t, lib, "out.2160p.mkv")
			return seedJob(t, store, "out.1080p.mkv", "failed", 1)
		}, 409},
		{"active duplicate", func(t *testing.T, store *queue.Store, lib *media.Library) int64 {
			writeLibraryFile(t, lib, "dup.1080p.mkv")
			id := seedJob(t, store, "dup.1080p.mkv", "failed", 1)
			seedJob(t, store, "dup.1080p.mkv", "queued", 3)
			return id
		}, 409},
		{"queued job", func(t *testing.T, store *queue.Store, lib *media.Library) int64 {
			writeLibraryFile(t, lib, "q.1080p.mkv")
			return seedJob(t, store, "q.1080p.mkv", "queued", 3)
		}, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, store, lib := retryFixture(t)
			id := tc.setup(t, store, lib)
			if res := postRetry(h, id, "basic"); res.Code != tc.want {
				t.Fatalf("retry got %d, want %d: %s", res.Code, tc.want, res.Body)
			}
		})
	}
}
