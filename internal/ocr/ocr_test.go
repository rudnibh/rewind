package ocr

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/rudnibh/rewind/internal/store"
)

func solidPNGBytes(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeSolidPNG(t *testing.T, c color.Color) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "*.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(solidPNGBytes(t, 100, 100, c)); err != nil {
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

func TestGenerateThumbnail(t *testing.T) {
	raw := solidPNGBytes(t, 800, 400, color.RGBA{230, 220, 250, 255})
	thumb, w, h, err := GenerateThumbnail(raw, 400, 80)
	if err != nil {
		t.Fatalf("GenerateThumbnail: %v", err)
	}
	if w != 800 || h != 400 {
		t.Errorf("got dims %dx%d, want 800x400", w, h)
	}
	if len(thumb) == 0 || thumb[0] != 0xff || thumb[1] != 0xd8 {
		t.Errorf("expected JPEG thumbnail bytes")
	}
}

func TestProcess_InMemoryAndEncrypted(t *testing.T) {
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
	w.ocrFunc = func(_ context.Context, _ []byte, _ string) (string, error) {
		return "hello from memory ocr", nil
	}

	raw := solidPNGBytes(t, 640, 360, color.White)
	err = w.process(context.Background(), Job{
		ImageData:   raw,
		Timestamp:   time.Now(),
		FrameID:     "test-mem-1",
		AppName:     "Code",
		WindowTitle: "ocr.go",
	})
	if err != nil {
		t.Fatalf("process returned error: %v", err)
	}

	f, err := s.GetFrame("test-mem-1")
	if err != nil {
		t.Fatalf("GetFrame: %v", err)
	}
	if f.Text != "hello from memory ocr" || f.Width != 640 {
		t.Errorf("unexpected saved frame: %+v", f)
	}
	thumb, err := s.LoadFrameThumb(f)
	if err != nil || len(thumb) == 0 {
		t.Errorf("expected encrypted thumbnail, err=%v len=%d", err, len(thumb))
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

	err = w.process(context.Background(), Job{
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
