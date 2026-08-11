package ocr

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/rudnibh/rewind/internal/store"
)


func writeSolidPNG(t *testing.T, c color.Color) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "*.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, c)
		}
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

func TestRunTesseract_BlankImage(t *testing.T) {
	imgPath := writeSolidPNG(t, color.White)
	text, err := runTesseract(imgPath)
	if err != nil {
		t.Fatalf("runTesseract returned error: %v", err)
	}
	if text != "" {
		t.Errorf("expected empty text from blank image, got %q", text)
	}
}

func TestProcess_WritesEncryptedFiles(t *testing.T) {
	dir := t.TempDir()
	enc, err := store.NewEncryptor(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.NewDiskStore(dir, enc)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	w := New(1, s)
	imgPath := writeSolidPNG(t, color.White)

	err = w.process(Job{
		ImagePath: imgPath,
		Timestamp: time.Now(),
		FrameID:   "test-frame-1",
	})
	if err != nil {
		t.Fatalf("process returned error: %v", err)
	}

	if _, err := os.Stat(imgPath); !os.IsNotExist(err) {
		t.Error("raw image should be removed after encryption")
	}
}
