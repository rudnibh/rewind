package ocr

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/rudnibh/rewind/internal/store"
)

type Job struct {
	ImagePath string
	Timestamp time.Time
	FrameID   string
}

type Worker struct {
	workers int
	store   store.Store
}

func New(workers int, s store.Store) *Worker {
	if workers < 1 {
		workers = 1
	}
	return &Worker{workers: workers, store: s}
}

func (w *Worker) Run(ctx context.Context, jobs <-chan Job) <-chan error {
	errs := make(chan error, w.workers)

	var wg sync.WaitGroup
	for range w.workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if err := ctx.Err(); err != nil {
					return
				}
				if err := w.process(job); err != nil {
					errs <- fmt.Errorf("ocr %s: %w", job.ImagePath, err)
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

func (w *Worker) process(job Job) error {
	imageData, err := os.ReadFile(job.ImagePath)
	if err != nil {
		return fmt.Errorf("read image: %w", err)
	}

	text, err := runTesseract(job.ImagePath)
	if err != nil {
		return err
	}

	f := store.Frame{
		ID:        job.FrameID,
		Timestamp: job.Timestamp,
		Text:      text,
		ImagePath: job.ImagePath,
	}

	if err := w.store.SaveFrame(f, imageData); err != nil {
		return fmt.Errorf("save frame: %w", err)
	}

	return os.Remove(job.ImagePath)
}

func runTesseract(imagePath string) (string, error) {
	var stdout, stderr bytes.Buffer

	cmd := exec.Command("tesseract", imagePath, "stdout", "--psm", "3", "-l", "eng")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("tesseract: %w — stderr: %s", err, stderr.String())
	}

	return strings.TrimSpace(stdout.String()), nil
}
