package capture

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/kbinani/screenshot"
	"github.com/rudnibh/rewind/internal/diff"
	"github.com/rudnibh/rewind/internal/ocr"
)

type Capturer struct {
	dataDir  string
	interval time.Duration
	logger   *slog.Logger
	differ   diff.Differ
	jobs     chan<- ocr.Job
}

func New(dataDir string, interval time.Duration, logger *slog.Logger, d diff.Differ, jobs chan<- ocr.Job) *Capturer {
	return &Capturer{
		dataDir:  dataDir,
		interval: interval,
		logger:   logger,
		differ:   d,
		jobs:     jobs,
	}
}

func (c *Capturer) Run(ctx context.Context) error {
	if err := os.MkdirAll(c.dataDir, 0700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	c.logger.Info("capture loop started", "interval", c.interval)

	var prev image.Image

	for {
		select {
		case <-ctx.Done():
			c.logger.Info("capture loop stopped")
			return nil
		case t := <-ticker.C:
			img, err := c.grab()
			if err != nil {
				c.logger.Error("screenshot failed", "err", err)
				continue
			}

			if prev != nil {
				changed, err := c.differ.Changed(prev, img)
				if err != nil {
					c.logger.Error("diff failed", "err", err)
				}
				if !changed {
					c.logger.Debug("frame unchanged, skipping")
					continue
				}
			}

			imgPath, err := c.save(img, t)
			if err != nil {
				c.logger.Error("save failed", "err", err)
				continue
			}

			prev = img
			c.logger.Debug("frame saved", "path", imgPath)

			select {
			case c.jobs <- ocr.Job{
				ImagePath: imgPath,
				Timestamp: t,
				FrameID:   strconv.FormatInt(t.Unix(), 10),
			}:
			default:
				c.logger.Warn("ocr queue full, dropping frame")
			}
		}
	}
}

func (c *Capturer) grab() (image.Image, error) {
	bounds := screenshot.GetDisplayBounds(0)
	img, err := screenshot.CaptureRect(bounds)
	if err != nil {
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	return img, nil
}

func (c *Capturer) save(img image.Image, t time.Time) (string, error) {
	path := c.framePath(t)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", fmt.Errorf("create frame dir: %w", err)
	}
	return path, saveAsPNG(img, path)
}

func (c *Capturer) framePath(t time.Time) string {
	dir := filepath.Join(c.dataDir, "frames", t.Format("2006/01/02"))
	return filepath.Join(dir, strconv.FormatInt(t.Unix(), 10)+".png")
}


func saveAsPNG(img image.Image, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create file: %w", err)
	}
	defer f.Close()

	if err := png.Encode(f, img); err != nil {
		return fmt.Errorf("encode png: %w", err)
	}
	return nil
}
