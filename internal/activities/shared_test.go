package activities

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/abihf/video-upscaler/internal/utils/ffprog"
	"golang.org/x/sys/unix"
)

func TestMediaProcessesDieWithServer(t *testing.T) {
	if scratch := os.Getenv("UPSCALER_CRASH_TEST_SCRATCH"); scratch != "" {
		ctx := context.Background()
		switch os.Getenv("UPSCALER_CRASH_TEST_STAGE") {
		case "probe":
			_, _ = Info(ctx, "fixture.mkv", filepath.Join(scratch, "cache"), scratch)
		case "mux":
			_ = Merge(ctx, "fixture.mkv", "video.mkv", scratch, "output.mkv")
		case "encode":
			progress, err := ffprog.Start()
			if err != nil {
				t.Fatal(err)
			}
			defer progress.Close()
			_, _ = Upscale(ctx, "fixture.mkv", filepath.Join(scratch, "cache"), scratch, nil, progress)
		}
		return
	}
	t.Run("probe", func(t *testing.T) { testParentDeath(t, "probe", "vspipe") })
	t.Run("encode", func(t *testing.T) { testParentDeath(t, "encode", "vspipe", "ffmpeg") })
	t.Run("mux", func(t *testing.T) { testParentDeath(t, "mux", "mkvmerge") })
}

func testParentDeath(t *testing.T, stage string, tools ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range tools {
		script := "#!/bin/sh\nprintf '%s\\n' \"$$\" > \"$UPSCALER_CRASH_TEST_SCRATCH/" + tool + ".pid\"\nexec /bin/sleep 60\n"
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("UPSCALER_CRASH_TEST_SCRATCH", dir)
	t.Setenv("UPSCALER_CRASH_TEST_STAGE", stage)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	parent := exec.Command(os.Args[0], "-test.run=^TestMediaProcessesDieWithServer$")
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	defer parent.Wait()
	defer parent.Process.Kill()
	var fds []unix.PollFd
	for _, tool := range tools {
		deadline := time.Now().Add(5 * time.Second)
		for {
			raw, _ := os.ReadFile(filepath.Join(dir, tool+".pid"))
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 0 {
				fd, err := unix.PidfdOpen(pid, 0)
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Close(fd)
				defer unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
				fds = append(fds, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN})
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not start", tool)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	for _, fd := range fds {
		for {
			n, err := unix.Poll([]unix.PollFd{fd}, 3000)
			if err == unix.EINTR {
				continue
			}
			if err != nil || n == 0 {
				t.Errorf("media process survived server SIGKILL: poll returned %d, %v", n, err)
			}
			break
		}
	}
}
