package capture

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rudnibh/rewind/internal/diff"
	"github.com/rudnibh/rewind/internal/ocr"
)

// Metrics tracks runtime capture & deduplication statistics.
type Metrics struct {
	Captured        int64 `json:"captured"`
	SkippedDiff     int64 `json:"skipped_diff"`
	SkippedExcluded int64 `json:"skipped_excluded"`
	DroppedQueue    int64 `json:"dropped_queue"`
	Errors          int64 `json:"errors"`
	DedupRatio      int   `json:"dedup_ratio_pct"`
	Paused          bool  `json:"paused"`
	Provider        string `json:"provider"`
	Inspector       string `json:"inspector"`
}

// Options configures a Capturer instance.
type Options struct {
	Interval       time.Duration
	Display        int
	ExcludedApps   []string
	ExcludedTitles []string
	Provider       ScreenProvider
	Inspector      WindowInspector
	Logger         *slog.Logger
	Differ         diff.Differ
	Jobs           chan<- ocr.Job
}

// Capturer periodically grabs screenshots in memory, skips excluded/unchanged
// frames, and dispatches PNG bytes to the OCR worker queue.
type Capturer struct {
	logger    *slog.Logger
	provider  ScreenProvider
	inspector WindowInspector
	jobs      chan<- ocr.Job

	mu             sync.RWMutex
	interval       time.Duration
	display        int
	differ         diff.Differ
	excludedApps   []string
	excludedTitles []string

	paused          atomic.Bool
	captured        atomic.Int64
	skippedDiff     atomic.Int64
	skippedExcluded atomic.Int64
	droppedQueue    atomic.Int64
	errors          atomic.Int64
}

// New creates a Capturer with auto-detected screen and window providers.
func New(opts Options) *Capturer {
	if opts.Provider == nil {
		opts.Provider = AutoProvider()
	}
	if opts.Inspector == nil {
		opts.Inspector = AutoInspector()
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Interval < time.Second {
		opts.Interval = 5 * time.Second
	}
	return &Capturer{
		logger:         opts.Logger,
		provider:       opts.Provider,
		inspector:      opts.Inspector,
		jobs:           opts.Jobs,
		interval:       opts.Interval,
		display:        opts.Display,
		differ:         opts.Differ,
		excludedApps:   append([]string(nil), opts.ExcludedApps...),
		excludedTitles: append([]string(nil), opts.ExcludedTitles...),
	}
}

// Pause suspends frame capturing until Resume is called.
func (c *Capturer) Pause() { c.paused.Store(true) }

// Resume re-enables frame capturing.
func (c *Capturer) Resume() { c.paused.Store(false) }

// IsPaused reports whether capture is currently paused.
func (c *Capturer) IsPaused() bool { return c.paused.Load() }

// SetExclusions updates the active exclusion lists safely at runtime.
func (c *Capturer) SetExclusions(apps, titles []string) {
	c.mu.Lock()
	c.excludedApps = append([]string(nil), apps...)
	c.excludedTitles = append([]string(nil), titles...)
	c.mu.Unlock()
}

// SetDiffer swaps the perceptual diff strategy safely at runtime.
func (c *Capturer) SetDiffer(d diff.Differ) {
	c.mu.Lock()
	c.differ = d
	c.mu.Unlock()
}

// SetInterval updates the capture interval on the next loop cycle.
func (c *Capturer) SetInterval(d time.Duration) {
	if d < time.Second {
		return
	}
	c.mu.Lock()
	c.interval = d
	c.mu.Unlock()
}

// Metrics returns a snapshot of capture and deduplication counters.
func (c *Capturer) Metrics() Metrics {
	captured := c.captured.Load()
	skippedDiff := c.skippedDiff.Load()
	totalEvaluated := captured + skippedDiff
	ratio := 0
	if totalEvaluated > 0 {
		ratio = int((skippedDiff * 100) / totalEvaluated)
	}
	return Metrics{
		Captured:        captured,
		SkippedDiff:     skippedDiff,
		SkippedExcluded: c.skippedExcluded.Load(),
		DroppedQueue:    c.droppedQueue.Load(),
		Errors:          c.errors.Load(),
		DedupRatio:      ratio,
		Paused:          c.paused.Load(),
		Provider:        c.provider.Name(),
		Inspector:       c.inspector.Name(),
	}
}

// Run loops until ctx is canceled. It never writes plaintext screenshots to disk.
func (c *Capturer) Run(ctx context.Context) error {
	interval := c.getInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	c.logger.Info("capture loop started",
		"interval", interval,
		"provider", c.provider.Name(),
		"inspector", c.inspector.Name(),
	)

	var prev image.Image
	// Capture one initial frame promptly if unpaused.
	prev = c.captureOnce(ctx, time.Now(), prev)

	for {
		select {
		case <-ctx.Done():
			c.logger.Info("capture loop stopped")
			return nil
		case t := <-ticker.C:
			if next := c.getInterval(); next != interval {
				interval = next
				ticker.Reset(interval)
				c.logger.Info("capture interval updated", "interval", interval)
			}
			prev = c.captureOnce(ctx, t, prev)
		}
	}
}

func (c *Capturer) captureOnce(ctx context.Context, t time.Time, prev image.Image) image.Image {
	if c.paused.Load() {
		return prev
	}

	c.mu.RLock()
	excludedApps := c.excludedApps
	excludedTitles := c.excludedTitles
	display := c.display
	differ := c.differ
	c.mu.RUnlock()

	winInfo, _ := c.inspector.ActiveWindow(ctx)
	if IsExcluded(winInfo, excludedApps, excludedTitles) {
		c.skippedExcluded.Add(1)
		c.logger.Debug("frame excluded by privacy rule", "app", winInfo.AppName)
		return prev
	}

	img, err := c.provider.Grab(ctx, display)
	if err != nil {
		if ctx.Err() == nil {
			c.errors.Add(1)
			c.logger.Error("screenshot failed", "provider", c.provider.Name(), "err", err)
		}
		return prev
	}

	if prev != nil && differ != nil {
		changed, err := differ.Changed(prev, img)
		if err != nil {
			c.logger.Error("diff failed", "err", err)
		} else if !changed {
			c.skippedDiff.Add(1)
			c.logger.Debug("frame unchanged, skipping")
			return prev
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		c.errors.Add(1)
		c.logger.Error("encode png failed", "err", err)
		return prev
	}

	bounds := img.Bounds()
	job := ocr.Job{
		ImageData:   buf.Bytes(),
		Timestamp:   t,
		FrameID:     newFrameID(t),
		AppName:     winInfo.AppName,
		WindowTitle: winInfo.WindowTitle,
		Width:       bounds.Dx(),
		Height:      bounds.Dy(),
	}

	select {
	case c.jobs <- job:
		c.captured.Add(1)
		return img
	default:
		c.droppedQueue.Add(1)
		c.logger.Warn("ocr queue full, dropping frame")
		return prev
	}
}

func (c *Capturer) getInterval() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.interval
}

func newFrameID(t time.Time) string {
	var b [2]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%d-%s", t.UnixMilli(), hex.EncodeToString(b[:]))
}
