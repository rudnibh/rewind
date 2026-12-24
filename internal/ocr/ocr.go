package ocr

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/nfnt/resize"
	"github.com/rudnibh/rewind/internal/store"
)

const (
	defaultLang         = "eng"
	defaultThumbWidth   = 480
	defaultThumbQuality = 78
	defaultTimeout      = 20 * time.Second
)

// Job describes a captured screenshot waiting to be OCR'd, thumbnailed, and encrypted.
type Job struct {
	// ImageData holds raw PNG bytes in memory so plaintext never touches disk.
	ImageData []byte
	// ImagePath is an optional fallback path for legacy callers and tests.
	ImagePath   string
	Timestamp   time.Time
	FrameID     string
	AppName     string
	WindowTitle string
	Width       int
	Height      int
}

// Options configures OCR worker pool behavior.
type Options struct {
	Workers      int
	Lang         string
	ThumbWidth   int
	ThumbQuality int
	Timeout      time.Duration
}

// Worker runs a bounded pool of Tesseract OCR workers feeding a store.Store.
type Worker struct {
	workers      int
	lang         string
	thumbWidth   int
	thumbQuality int
	timeout      time.Duration
	store        store.Store
	ocrFunc      func(ctx context.Context, imgData []byte, lang string) (string, error)
}

// New creates a Worker with sensible defaults.
func New(workers int, s store.Store) *Worker {
	return NewWithOptions(Options{Workers: workers}, s)
}

// NewWithOptions creates a Worker configured with opts.
func NewWithOptions(opts Options, s store.Store) *Worker {
	if opts.Workers < 1 {
		opts.Workers = 1
	}
	if opts.Lang == "" {
		opts.Lang = defaultLang
	}
	if opts.ThumbWidth <= 0 {
		opts.ThumbWidth = defaultThumbWidth
	}
	if opts.ThumbQuality <= 0 || opts.ThumbQuality > 100 {
		opts.ThumbQuality = defaultThumbQuality
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	return &Worker{
		workers:      opts.Workers,
		lang:         opts.Lang,
		thumbWidth:   opts.ThumbWidth,
		thumbQuality: opts.ThumbQuality,
		timeout:      opts.Timeout,
		store:        s,
		ocrFunc:      runTesseractBytes,
	}
}

// Run consumes jobs until the jobs channel is closed or ctx is canceled.
// The returned error channel is closed only after all workers have finished.
func (w *Worker) Run(ctx context.Context, jobs <-chan Job) <-chan error {
	errs := make(chan error, w.workers*2)

	var wg sync.WaitGroup
	for range w.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if err := w.process(ctx, job); err != nil {
					select {
					case errs <- fmt.Errorf("ocr %s: %w", job.FrameID, err):
					default:
					}
				}
			}
		}()
	}

	go func() {
		wg.Wait()
		close(errs)
	}()

	return errs
}

func (w *Worker) process(ctx context.Context, job Job) error {
	imageData := job.ImageData
	removePath := false

	if len(imageData) == 0 && job.ImagePath != "" {
		data, err := os.ReadFile(job.ImagePath)
		if err != nil {
			return fmt.Errorf("read image: %w", err)
		}
		imageData = data
		removePath = true
	}
	if len(imageData) == 0 {
		return fmt.Errorf("empty image payload")
	}

	// Ensure cleanup if a legacy path-based job was submitted.
	if removePath {
		defer func() { _ = os.Remove(job.ImagePath) }()
	}

	ocrCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()

	start := time.Now()
	text, err := w.ocrFunc(ocrCtx, imageData, w.lang)
	ocrDur := time.Since(start).Milliseconds()
	if err != nil {
		// If OCR timed out or failed transiently on shutdown, still return error without hanging.
		return err
	}

	thumbData, width, height, thumbErr := GenerateThumbnail(imageData, w.thumbWidth, w.thumbQuality)
	if thumbErr == nil {
		if job.Width == 0 {
			job.Width = width
		}
		if job.Height == 0 {
			job.Height = height
		}
	}

	f := store.Frame{
		ID:          job.FrameID,
		Timestamp:   job.Timestamp,
		Text:        text,
		AppName:     job.AppName,
		WindowTitle: job.WindowTitle,
		Width:       job.Width,
		Height:      job.Height,
		OCRDuration: ocrDur,
		ImagePath:   job.ImagePath,
	}

	if err := w.store.SaveFrame(f, imageData, thumbData); err != nil {
		return fmt.Errorf("save frame: %w", err)
	}
	return nil
}

// GenerateThumbnail decodes PNG bytes and produces a compact JPEG thumbnail.
func GenerateThumbnail(pngData []byte, maxWidth, quality int) ([]byte, int, int, error) {
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("decode png: %w", err)
	}
	bounds := img.Bounds()
	origW, origH := bounds.Dx(), bounds.Dy()

	target := img
	if origW > maxWidth && maxWidth > 0 {
		target = resize.Resize(uint(maxWidth), 0, img, resize.Bilinear)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, target, &jpeg.Options{Quality: quality}); err != nil {
		return nil, origW, origH, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), origW, origH, nil
}

func runTesseractBytes(ctx context.Context, imgData []byte, lang string) (string, error) {
	if lang == "" {
		lang = defaultLang
	}
	var stdout, stderr bytes.Buffer

	cmd := exec.CommandContext(ctx, "tesseract", "stdin", "stdout", "--psm", "3", "-l", lang)
	cmd.Stdin = bytes.NewReader(imgData)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tesseract: %w — stderr: %s", err, strings.TrimSpace(stderr.String()))
	}

	return strings.TrimSpace(stdout.String()), nil
}

// runTesseract preserves file-based execution for compatibility with unit tests.
func runTesseract(imagePath string) (string, error) {
	data, err := os.ReadFile(imagePath)
	if err != nil {
		return "", fmt.Errorf("read image: %w", err)
	}
	return runTesseractBytes(context.Background(), data, defaultLang)
}
