package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/abihf/video-upscaler/internal/media"
	"github.com/abihf/video-upscaler/internal/queue"
	"github.com/abihf/video-upscaler/internal/web"
	"github.com/abihf/video-upscaler/internal/worker"
	dashboard "github.com/abihf/video-upscaler/web"
)

func main() {
	temp := flag.String("temp-dir", env("TEMP_DIR", "/var/cache/upscalers"), "scratch directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *temp); err != nil {
		slog.Error("upscaler stopped", "error", err)
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func run(ctx context.Context, temp string) (err error) {
	addr := env("UPSCALER_LISTEN_ADDR", "127.0.0.1:8080")
	dev := dashboard.Assets == nil
	if dev {
		host, _, err := net.SplitHostPort(addr)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return errors.New("development server requires a loopback IP in UPSCALER_LISTEN_ADDR")
		}
	}
	lib, err := media.Open(os.Getenv("UPSCALER_MEDIA_ROOT"))
	if err != nil {
		return err
	}
	defer lib.Close()
	store, err := queue.Open(env("UPSCALER_STATE_DIR", "/var/lib/video-upscaler"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	w := worker.New(store, lib, temp)
	var handler http.Handler
	apiKey := os.Getenv("UPSCALER_API_KEY")
	if dev {
		handler = web.NewDev(store, lib, w, apiKey)
	} else {
		handler, err = web.New(store, lib, w, os.Getenv("UPSCALER_DASHBOARD_PASSWORD"), apiKey, dashboard.Assets)
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(temp, 0700); err != nil {
		return err
	}
	if err := w.Recover(ctx); err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return nil
		}
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute,
	}
	workCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	httpDone, workerDone := make(chan error, 1), make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		httpDone <- err
	}()
	go func() { workerDone <- w.Run(workCtx) }()
	slog.Info("upscaler listening", "addr", listener.Addr())
	select {
	case <-ctx.Done():
	case err = <-httpDone:
		httpDone = nil
	case err = <-workerDone:
		workerDone = nil
	}
	stopWorker()
	err = errors.Join(err, server.Shutdown(context.Background()))
	if httpDone != nil {
		err = errors.Join(err, <-httpDone)
	}
	if workerDone != nil {
		err = errors.Join(err, <-workerDone)
	}
	return err
}
