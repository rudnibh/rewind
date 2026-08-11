package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/rudnibh/rewind/internal/capture"
	"github.com/rudnibh/rewind/internal/config"
	"github.com/rudnibh/rewind/internal/diff"
	"github.com/rudnibh/rewind/internal/ocr"
	"github.com/rudnibh/rewind/internal/server"
	"github.com/rudnibh/rewind/internal/store"
)

func main() {
	passphrase := flag.String("passphrase", "", "encryption passphrase (required)")

	cfg, err := config.FromFlags()
	if err != nil {
		slog.Error("startup failed", "err", err)
		os.Exit(1)
	}

	if *passphrase == "" {
		slog.Error("--passphrase is required")
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel)
	logger.Info("rewind starting",
		"interval", cfg.Interval,
		"dataDir", cfg.DataDir,
		"workers", runtime.NumCPU(),
	)

	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		logger.Error("create data dir", "err", err)
		os.Exit(1)
	}

	enc, err := store.NewEncryptor(cfg.DataDir, *passphrase)
	if err != nil {
		logger.Error("init encryptor", "err", err)
		os.Exit(1)
	}

	s, err := store.NewDiskStore(cfg.DataDir, enc)
	if err != nil {
		logger.Error("init store", "err", err)
		os.Exit(1)
	}
	defer s.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := server.New(s, "127.0.0.1:7474", logger)
	go func() {
		if err := srv.Run(ctx); err != nil {
			logger.Error("server error", "err", err)
		}
	}()

	jobs := make(chan ocr.Job, 32)

	ocrWorker := ocr.New(runtime.NumCPU(), s)
	errs := ocrWorker.Run(ctx, jobs)

	go func() {
		for err := range errs {
			logger.Error("ocr error", "err", err)
		}
	}()

	d := diff.NewPHash(10)
	c := capture.New(cfg.DataDir, cfg.Interval, logger, d, jobs)
	if err := c.Run(ctx); err != nil {
		logger.Error("capture loop exited with error", "err", err)
		os.Exit(1)
	}

	close(jobs)
	logger.Info("shutdown complete")
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	h := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: l})
	return slog.New(h)
}