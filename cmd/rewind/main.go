package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/rudnibh/rewind/internal/capture"
	"github.com/rudnibh/rewind/internal/config"
	"github.com/rudnibh/rewind/internal/diff"
)

func main() {
	cfg, err := config.FromFlags()
	if err != nil {
		slog.Error("startup failed", "err", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel)
	logger.Info("rewind starting",
		"interval", cfg.Interval,
		"dataDir", cfg.DataDir,
	)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	d := diff.NewPHash(10)
	c := capture.New(cfg.DataDir, cfg.Interval, logger, d)
	if err := c.Run(ctx); err != nil {
		logger.Error("capture loop exited with error", "err", err)
		os.Exit(1)
	}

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