package queue

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	if other, err := Open(dir); err == nil {
		other.Close()
		t.Fatal("second store acquired lock")
	}
	low, err := s.Enqueue("A1080p.mkv", "A2160p.mkv", 5, false)
	if err != nil {
		t.Fatal(err)
	}
	high, err := s.Enqueue("B1080p.mkv", "B2160p.mkv", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue("B1080p.mkv", "B2160p.mkv", 1, false); err != ErrConflict {
		t.Fatalf("duplicate: %v", err)
	}
	j, err := s.Claim()
	if err != nil || j.ID != high || j.Attempt != 1 {
		t.Fatalf("claim: %+v %v", j, err)
	}
	if err := s.Cancel(high); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginPublish(high); err != ErrConflict {
		t.Fatalf("publish after cancel: %v", err)
	}
	if err := s.Finish(high, "failed", "interrupted"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	j, err = s.Claim()
	if err != nil || j.ID != low {
		t.Fatalf("reopen claim: %+v %v", j, err)
	}
	history, err := s.List("history", 1)
	if err != nil || len(history) != 1 || history[0].Status != "cancelled" {
		t.Fatalf("history: %+v %v", history, err)
	}
}

func TestLockAcrossProcesses(t *testing.T) {
	if dir := os.Getenv("TEST_UPSCALER_LOCK_DIR"); dir != "" {
		s, err := Open(dir)
		if os.Getenv("TEST_UPSCALER_LOCK_HELD") == "true" {
			if err == nil {
				s.Close()
				t.Fatal("child acquired held lock")
			}
		} else if err != nil {
			t.Fatal(err)
		} else {
			s.Close()
		}
		return
	}
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	child := func(held string) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestLockAcrossProcesses$")
		cmd.Env = append(os.Environ(), "TEST_UPSCALER_LOCK_DIR="+dir, "TEST_UPSCALER_LOCK_HELD="+held)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child failed: %v\n%s", err, out)
		}
	}
	child("true")
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	child("false")
}

func TestConcurrentEnqueueAndPublishCancel(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var count atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if _, err := s.Enqueue("a1080p.mkv", "a2160p.mkv", 5, false); err == nil {
				count.Add(1)
			} else if !errors.Is(err, ErrConflict) {
				t.Errorf("duplicate enqueue: %v", err)
			}
		})
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatalf("enqueues: %d", count.Load())
	}
	before, err := s.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.Enqueue("b1080p.mkv", "b2160p.mkv", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Enqueue(before.Input, before.Output, 1, true)
	if err != nil || id != before.ID {
		t.Fatalf("force changed job identity: %d, %v", id, err)
	}
	first, err := s.Claim()
	if err != nil || first.ID != id || first.Created != before.Created {
		t.Fatalf("force changed FIFO age: %+v, %v", first, err)
	}
	if _, err := s.Enqueue(first.Input, first.Output, 5, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("force on running: %v", err)
	}
	var cancelErr, publishErr error
	wg.Go(func() { cancelErr = s.Cancel(id) })
	wg.Go(func() { publishErr = s.BeginPublish(id) })
	wg.Wait()
	if !((cancelErr == nil && errors.Is(publishErr, ErrConflict)) ||
		(publishErr == nil && errors.Is(cancelErr, ErrConflict))) {
		t.Fatalf("cancel=%v publish=%v; want exactly one winner", cancelErr, publishErr)
	}
	if err := s.Finish(id, "succeeded", ""); err != nil {
		t.Fatal(err)
	}
	second, err := s.Claim()
	if err != nil || second.ID != next {
		t.Fatalf("second claim: %+v, %v", second, err)
	}
	if err := s.Retry(next, "retryable"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(); !errors.Is(err, ErrMissing) {
		t.Fatalf("delayed job claimed: %v", err)
	}
	delayed, err := s.Get(next)
	if err != nil || delayed.Due <= time.Now().Unix() || delayed.Attempt != 1 {
		t.Fatalf("delayed job: %+v, %v", delayed, err)
	}
}
