package ffprog

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

type Progress struct {
	mu     sync.RWMutex
	fps    string
	time   string
	frame  int64
	r      io.Closer
	Writer *os.File
}

func (p *Progress) String() string {
	fps, time, _ := p.Values()
	return fmt.Sprintf("Current FPS: %s, Time: %s", fps, time)
}

// Values returns -1 for the frame count until FFmpeg reports one.
func (p *Progress) Values() (string, string, int64) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.fps, p.time, p.frame
}

func (p *Progress) Close() {
	_ = p.r.Close()
	_ = p.Writer.Close()
}

func Start() (*Progress, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}

	progress := &Progress{r: r, Writer: w, frame: -1}
	go func() {
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				break
			}

			if fpsStr, ok := strings.CutPrefix(line, "fps="); ok {
				progress.mu.Lock()
				progress.fps = strings.TrimSpace(fpsStr)
				progress.mu.Unlock()
			} else if timeStr, ok := strings.CutPrefix(line, "out_time="); ok {
				progress.mu.Lock()
				progress.time = strings.TrimSpace(timeStr)
				progress.mu.Unlock()
			} else if frameStr, ok := strings.CutPrefix(line, "frame="); ok {
				if n, err := strconv.ParseInt(strings.TrimSpace(frameStr), 10, 64); err == nil && n >= 0 {
					progress.mu.Lock()
					progress.frame = n
					progress.mu.Unlock()
				}
			}
		}
	}()
	return progress, nil
}
