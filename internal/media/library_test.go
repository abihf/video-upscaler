package media

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUpscaleMarked(t *testing.T) {
	for _, tc := range []struct {
		name, dir, kind string
		want            bool
	}{
		{"same folder", "media/Show/Season", "file", true},
		{"show folder", "media/Show", "file", true},
		{"library root", "media", "file", true},
		{"no marker", "", "", false},
		{"above root", ".", "file", false},
		{"sibling folder", "media/Other", "file", false},
		{"directory marker", "media/Show", "directory", false},
		{"symlink marker", "media/Show", "symlink", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "media")
			if err := os.MkdirAll(filepath.Join(root, "Show", "Season"), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.dir != "" {
				dir := filepath.Join(parent, tc.dir)
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				marker := filepath.Join(dir, ".upscale")
				var err error
				switch tc.kind {
				case "file":
					err = os.WriteFile(marker, nil, 0600)
				case "directory":
					err = os.Mkdir(marker, 0700)
				case "symlink":
					target := filepath.Join(dir, "real-marker")
					if err := os.WriteFile(target, nil, 0600); err != nil {
						t.Fatal(err)
					}
					err = os.Symlink(target, marker)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			lib, err := Open(root)
			if err != nil {
				t.Fatal(err)
			}
			defer lib.Close()
			got, err := lib.UpscaleMarked("Show/Season/Show.1080p.mkv")
			if err != nil || got != tc.want {
				t.Fatalf("UpscaleMarked = %v, %v; want %v, nil", got, err, tc.want)
			}
		})
	}
}

func TestRemovalRequiresExactSource(t *testing.T) {
	dir := t.TempDir()
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	put := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("Show.S01E01.2160p.mkv")
	put("Other.S01E01.1080p.mkv")
	if err := lib.RemoveUpscaled("Show.S01E01.2160p.mkv"); err == nil {
		t.Fatal("removed without exact source")
	}
	if _, err := lib.Stat("Show.S01E01.2160p.mkv"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("Other.S01E01.1080p.mkv", filepath.Join(dir, "Show.S01E01.1080p.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := lib.RemoveUpscaled("Show.S01E01.2160p.mkv"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("removal with a symlinked source: %v", err)
	}
	if _, err := lib.Stat("Show.S01E01.2160p.mkv"); err != nil {
		t.Fatal(err)
	}
	if err := lib.Remove("Show.S01E01.1080p.mkv"); err != nil {
		t.Fatal(err)
	}
	put("Show.S01E01.1080p.mkv")
	if err := lib.RemoveUpscaled("Show.S01E01.1080p.mkv"); err == nil {
		t.Fatal("accepted 1080p target")
	}
	entries, err := lib.List(".")
	if err != nil || len(entries) != 3 {
		t.Fatalf("files: %+v %v", entries, err)
	}
	states := make(map[string]string)
	for _, entry := range entries {
		states[entry.Name] = entry.State
	}
	for _, source := range []string{"Show.S01E01.1080p.mkv", "Other.S01E01.1080p.mkv"} {
		if states[source] != "upscaled" {
			t.Fatalf("%s: %v", source, states)
		}
	}
	if err := lib.RemoveUpscaled("Show.S01E01.2160p.mkv"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Show.S01E01.1080p.mkv")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Show.S01E01.2160p.mkv")); !os.IsNotExist(err) {
		t.Fatalf("target remains: %v", err)
	}
}

func TestEnqueueConfinement(t *testing.T) {
	dir := t.TempDir()
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	for _, name := range []string{"e.1080p.mkv", "e.720p.mkv", ".e.1080p.mkv"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(dir, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"alias/e.1080p.mkv", "./e.1080p.mkv", "../e.1080p.mkv", filepath.Join(dir, "e.1080p.mkv"), "e.720p.mkv", ".e.1080p.mkv"} {
		if _, err := lib.EnqueuePath(path); !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %q: %v", path, err)
		}
	}
	if got, err := lib.EnqueuePath("e.1080p.mkv"); err != nil || got != "e.2160p.mkv" {
		t.Fatalf("derived path %q: %v", got, err)
	}
}
