package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
)

func TestRecoverPublishedAndCancelled(t *testing.T) {
	for _, state := range []string{"succeeded", "cancelled", "failed", "queued"} {
		t.Run(state, func(t *testing.T) {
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
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			const input, output, stage = "ep.1080p.mkv", "ep.2160p.mkv", ".upscale-test"
			must(os.WriteFile(filepath.Join(lib.Name(), input), []byte("source"), 0600))
			id, err := store.Enqueue(input, output, 3, false)
			must(err)
			_, err = store.Claim()
			must(err)
			must(os.WriteFile(filepath.Join(lib.Name(), stage), []byte("stage"), 0600))
			must(store.Stage(id, stage))
			switch state {
			case "succeeded":
				must(store.BeginPublish(id))
				must(lib.Link(stage, output))
			case "cancelled":
				must(store.Cancel(id))
			case "failed":
				must(os.WriteFile(filepath.Join(lib.Name(), output), []byte("late"), 0600))
			}
			w := New(store, lib, t.TempDir())
			must(w.Recover(context.Background()))
			j, err := store.Get(id)
			must(err)
			if j.Status != state {
				t.Fatalf("got %+v, want %s", j, state)
			}
			if _, err := lib.Lstat(stage); !os.IsNotExist(err) {
				t.Fatalf("stage not cleaned: %v", err)
			}
			if state == "failed" {
				b, err := os.ReadFile(filepath.Join(lib.Name(), output))
				must(err)
				if string(b) != "late" {
					t.Fatalf("late file overwritten: %q", b)
				}
			}
		})
	}
}

func TestAttemptWithFakeTools(t *testing.T) {
	for _, scenario := range []string{"retry-success", "retry-exhausted", "cancel", "late-output", "shutdown", "link-applied-error", "link-unknown", "link-conflict"} {
		t.Run(scenario, func(t *testing.T) {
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
			bin, scratch := t.TempDir(), t.TempDir()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			script := func(name, body string) {
				t.Helper()
				must(os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0700))
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			t.Setenv("MODE", scenario)
			t.Setenv("PROBE_COUNT", filepath.Join(bin, "probes"))
			muxStarted := filepath.Join(bin, "mux-started")
			t.Setenv("MUX_STARTED", muxStarted)
			const in, out = "e.1080p.mkv", "e.2160p.mkv"
			t.Setenv("FINAL", filepath.Join(lib.Name(), out))
			cacheArgs := filepath.Join(bin, "cache-args")
			t.Setenv("CACHE_ARGS", cacheArgs)
			script("vspipe", `for arg do
  case "$arg" in cache=*) printf '%s\n' "$arg" >> "$CACHE_ARGS";; esac
done
if [ "$1" = "-i" ]; then
  if [ -e "$PROBE_COUNT" ]; then
    [ "$MODE" != retry-exhausted ] || exit 1
  else
    : > "$PROBE_COUNT"
    case "$MODE" in retry-*) exit 1;; esac
  fi
  printf 'FPS: 24000/1001\nFrames: 100\n'
elif [ "$MODE" = cancel ]; then
  exec sleep 60
else
  printf 'video'
fi`)
			script("ffmpeg", `printf 'frame=42\nfps=30\nout_time=00:00:01.000000\n' >&3
if [ "$MODE" = cancel ]; then exec sleep 60; fi
for dest do :; done
cat > "$dest"`)
			script("mkvmerge", `if [ "$MODE" = late-output ]; then printf late > "$FINAL"; fi
printf muxed > "$2"
if [ "$MODE" = shutdown ]; then
  : > "$MUX_STARTED"
  exec sleep 60
fi`)
			must(os.WriteFile(filepath.Join(lib.Name(), in), []byte("source"), 0600))
			id, err := store.Enqueue(in, out, 3, false)
			must(err)
			w := New(store, lib, scratch)
			ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			first, err := store.Claim()
			must(err)
			want := "failed"
			switch scenario {
			case "cancel", "shutdown":
				var wg sync.WaitGroup
				var runErr error
				defer wg.Wait()
				defer stop()
				wg.Go(func() { runErr = w.run(ctx, first) })
				deadline := time.Now().Add(5 * time.Second)
				for {
					p := w.Progress()
					_, muxErr := os.Stat(muxStarted)
					if scenario == "cancel" && p != nil && p.FPS == "30" && p.Time == "00:00:01.000000" ||
						scenario == "shutdown" && muxErr == nil {
						if scenario == "shutdown" {
							args, err := os.ReadFile(cacheArgs)
							lines := strings.Split(strings.TrimSpace(string(args)), "\n")
							if err != nil || len(lines) != 2 || lines[0] != lines[1] ||
								!strings.HasPrefix(lines[0], "cache="+filepath.Join(scratch, "bestsource-cache", in+"-")) {
								t.Errorf("probe and encode must share the persistent cache: %q (%v)", args, err)
							}
						}
						if scenario == "cancel" {
							b, err := json.Marshal(p)
							if err != nil || !strings.Contains(string(b), `"percent":42`) {
								t.Errorf("running progress: %s (%v)", b, err)
							}
							dirs, err := filepath.Glob(filepath.Join(scratch, out+"-*"))
							if err != nil || len(dirs) != 1 {
								t.Errorf("expected scratch directory named %s-<suffix>, got %v (%v)", out, dirs, err)
							}
						}
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("subprocess did not reach expected stage: progress %+v, mux marker %v", p, muxErr)
					}
					time.Sleep(10 * time.Millisecond)
				}
				if scenario == "cancel" {
					must(store.Cancel(id))
					w.SignalCancel(id)
					want = "cancelled"
				} else {
					stop()
					want = "running"
				}
				wg.Wait()
				must(runErr)
			case "link-applied-error", "link-unknown", "link-conflict":
				runErr := w.attempt(ctx, first, func(stage, output string) error {
					switch scenario {
					case "link-applied-error":
						if err := lib.Link(stage, output); err != nil {
							return err
						}
						return syscall.EEXIST
					case "link-conflict":
						if err := os.WriteFile(filepath.Join(lib.Name(), output), []byte("late"), 0600); err != nil {
							return err
						}
						return syscall.EEXIST
					default:
						return syscall.EIO
					}
				})
				if scenario == "link-unknown" {
					if !errors.Is(runErr, syscall.EIO) {
						t.Fatalf("expected worker to stop on uncertain publication, got %v", runErr)
					}
					j, err := store.Get(id)
					must(err)
					if j.Status != "running" || !j.Publishing || j.Stage == "" {
						t.Fatalf("lost publication evidence: %+v", j)
					}
					// Simulate a link that only becomes visible after the failed RPC.
					must(lib.Link(j.Stage, out))
					must(w.Recover(ctx))
					if _, err := lib.Lstat(j.Stage); !os.IsNotExist(err) {
						t.Fatalf("recovery did not clean staging: %v", err)
					}
				} else {
					must(runErr)
				}
				if scenario != "link-conflict" {
					want = "succeeded"
				}
			case "retry-success", "retry-exhausted":
				must(w.run(ctx, first))
				j, err := store.Get(id)
				must(err)
				if j.Status != "queued" || j.Due <= time.Now().Unix() || w.Progress() != nil {
					t.Fatalf("retry not delayed or progress not cleared: %+v", j)
				}
				deadline := time.Now().Add(12 * time.Second)
				for time.Now().Unix() < j.Due {
					if time.Now().After(deadline) {
						t.Fatal("retry did not become due")
					}
					time.Sleep(100 * time.Millisecond)
				}
				again, err := store.Claim()
				must(err)
				if again.ID != id || again.Attempt != 2 {
					t.Fatalf("not the second attempt: %+v", again)
				}
				must(w.run(ctx, again))
				args, err := os.ReadFile(cacheArgs)
				must(err)
				lines := strings.Split(strings.TrimSpace(string(args)), "\n")
				if len(lines) < 2 || lines[0] != lines[1] {
					t.Errorf("retry changed the cache argument: %q", args)
				}
				if scenario == "retry-success" {
					want = "succeeded"
				}
			default:
				must(w.run(ctx, first))
			}
			job, err := store.Get(id)
			must(err)
			if job.Status != want || w.Progress() != nil {
				t.Fatalf("finished: %+v, want %s, progress %+v", job, want, w.Progress())
			}
			f, err := lib.Open(out)
			if want != "succeeded" && scenario != "late-output" && scenario != "link-conflict" {
				if !os.IsNotExist(err) {
					t.Fatalf("unexpected output: %v", err)
				}
			} else {
				must(err)
				defer f.Close()
				content, err := io.ReadAll(f)
				must(err)
				want := "muxed"
				if scenario == "late-output" || scenario == "link-conflict" {
					want = "late"
				}
				if string(content) != want {
					t.Fatalf("output %q, want %q", content, want)
				}
			}
			left, err := filepath.Glob(filepath.Join(scratch, out+"-*"))
			must(err)
			if len(left) != 0 && scenario != "link-unknown" {
				t.Fatalf("scratch not cleaned: %v", left)
			}
			if scenario == "shutdown" {
				if job.Cancel || job.Publishing || job.Stage == "" {
					t.Fatalf("shutdown lost interrupted attempt evidence: %+v", job)
				}
				if _, err := lib.Lstat(job.Stage); err != nil {
					t.Fatal(err)
				}
				must(w.Recover(context.Background()))
				j, err := store.Get(id)
				must(err)
				if j.Status != "queued" {
					t.Fatalf("unpublished shutdown job did not retry: %+v", j)
				}
			}
		})
	}
}
