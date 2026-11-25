package task

import (
	"context"
	"errors"
	"fmt"

	"github.com/abihf/video-upscaler/internal/media"
)

func Scan(ctx context.Context, dirName string) error {
	c, err := newClient("UPSCALER_API_KEY")
	if err != nil {
		return err
	}
	dir, err := c.relative(dirName)
	if err != nil {
		return err
	}
	lib, err := media.Open(c.root)
	if err != nil {
		return err
	}
	defer lib.Close()
	var scan func(string) error
	scan = func(dir string) error {
		entries, err := lib.List(dir)
		if err != nil {
			return err
		}
		episodes := make(map[string]bool)
		var result error
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return errors.Join(result, err)
			}
			if entry.Dir {
				result = errors.Join(result, scan(entry.Path))
			} else if ep := media.Episode.FindString(entry.Name); entry.State == "ready" && ep != "" && !episodes[ep] {
				episodes[ep] = true
				if err := c.enqueue(ctx, entry.Path, "scan", false); err != nil {
					result = errors.Join(result, fmt.Errorf("enqueue %s: %w", entry.Path, err))
				} else {
					fmt.Printf("Queued %s\n", entry.Path)
				}
			}
		}
		return result
	}
	return scan(dir)
}
