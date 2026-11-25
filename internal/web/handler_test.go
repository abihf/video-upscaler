package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
	"github.com/abihf/video-upscaler/internal/worker"
)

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
