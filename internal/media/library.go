package media

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	ErrInvalid = errors.New("invalid media path or filename")
	ErrExists  = errors.New("2160p output already exists")
	Episode    = regexp.MustCompile(`S\d{2}E\d{2}`)
)

type Library struct{ *os.Root }
type Entry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Dir   bool   `json:"dir"`
	State string `json:"state,omitempty"`
}

func Open(dir string) (*Library, error) {
	if dir == "" {
		return nil, errors.New("UPSCALER_MEDIA_ROOT is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	return &Library{root}, nil
}

func Output(path string) (string, error) {
	base := filepath.Base(path)
	if filepath.Ext(base) != ".mkv" || !strings.Contains(base, "1080p") || strings.Contains(base, "2160p") {
		return "", ErrInvalid
	}
	return filepath.Join(filepath.Dir(path), strings.Replace(base, "1080p", "2160p", 1)), nil
}

func (l *Library) visible(path string) (fs.FileInfo, error) {
	if !fs.ValidPath(path) || strings.ContainsRune(path, 0) {
		return nil, ErrInvalid
	}
	if path == "." {
		return l.Stat(".")
	}
	var info fs.FileInfo
	prefix := ""
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			return nil, ErrInvalid
		}
		prefix = filepath.Join(prefix, part)
		var err error
		info, err = l.Lstat(prefix)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (i < len(parts)-1 && !info.IsDir()) {
			return nil, ErrInvalid
		}
	}
	return info, nil
}

func (l *Library) regular(path string) (fs.FileInfo, error) {
	info, err := l.visible(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, ErrInvalid
	}
	return info, err
}

func (l *Library) destination(path string, entries []fs.DirEntry) (string, error) {
	out, err := Output(path)
	if err != nil {
		return "", err
	}
	if entries == nil {
		if _, err := l.regular(path); err != nil {
			return "", err
		}
	}
	if _, err = l.Lstat(out); err == nil {
		return "", ErrExists
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if ep := Episode.FindString(filepath.Base(path)); ep != "" {
		if entries == nil {
			entries, err = fs.ReadDir(l.FS(), filepath.Dir(path))
			if err != nil {
				return "", err
			}
		}
		for _, e := range entries {
			n := e.Name()
			if e.Type().IsRegular() && !strings.HasPrefix(n, ".") && filepath.Ext(n) == ".mkv" &&
				strings.Contains(n, "2160p") && Episode.FindString(n) == ep {
				return "", ErrExists
			}
		}
	}
	return out, nil
}

func (l *Library) EnqueuePath(path string) (string, error) {
	return l.destination(path, nil)
}

// UpscaleMarked checks the ancestors of a validated library-relative source.
func (l *Library) UpscaleMarked(path string) (bool, error) {
	if !fs.ValidPath(path) {
		return false, ErrInvalid
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		info, err := l.Lstat(filepath.Join(dir, ".upscale"))
		if err == nil && info.Mode().IsRegular() {
			return true, nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		if dir == "." {
			return false, nil
		}
	}
}

func (l *Library) List(dir string) ([]Entry, error) {
	info, err := l.visible(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrInvalid
	}
	entries, err := fs.ReadDir(l.FS(), dir)
	if err != nil {
		return nil, err
	}
	list := []Entry{}
	for _, e := range entries {
		name := e.Name()
		if !fs.ValidPath(name) || strings.HasPrefix(name, ".") || (!e.IsDir() && (!e.Type().IsRegular() || filepath.Ext(name) != ".mkv")) {
			continue
		}
		ent := Entry{Name: name, Path: filepath.Join(dir, name), Dir: e.IsDir()}
		if !ent.Dir {
			_, err := l.destination(ent.Path, entries)
			switch {
			case err == nil:
				ent.State = "ready"
			case errors.Is(err, ErrExists):
				ent.State = "upscaled"
			case errors.Is(err, ErrInvalid):
				ent.State = "ineligible"
			default:
				return nil, err
			}
		}
		list = append(list, ent)
	}
	return list, nil
}

func (l *Library) RemoveUpscaled(path string) error {
	base := filepath.Base(path)
	if !strings.Contains(base, "2160p") {
		return ErrInvalid
	}
	source := filepath.Join(filepath.Dir(path), strings.Replace(base, "2160p", "1080p", 1))
	if out, err := Output(source); err != nil || out != path {
		return ErrInvalid
	}
	targetInfo, err := l.regular(path)
	if err != nil {
		return err
	}
	srcInfo, err := l.regular(source)
	if err != nil {
		return err
	}
	if os.SameFile(srcInfo, targetInfo) {
		return ErrInvalid
	}
	return l.Remove(path)
}
