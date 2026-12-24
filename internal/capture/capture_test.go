package capture

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/rudnibh/rewind/internal/diff"
	"github.com/rudnibh/rewind/internal/ocr"
)

type fakeProvider struct {
	imgs []image.Image
	idx  int
}

func (f *fakeProvider) Name() string { return "fake" }
func (f *fakeProvider) Grab(_ context.Context, _ int) (image.Image, error) {
	img := f.imgs[f.idx%len(f.imgs)]
	f.idx++
	return img, nil
}

type fakeInspector struct {
	infos []WindowInfo
	idx   int
}

func (f *fakeInspector) Name() string { return "fake-win" }
func (f *fakeInspector) ActiveWindow(_ context.Context) (WindowInfo, error) {
	info := f.infos[f.idx%len(f.infos)]
	f.idx++
	return info, nil
}

func makeSolid(c color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func TestIsExcluded(t *testing.T) {
	apps := []string{"1password", "bitwarden"}
	titles := []string{"incognito", "private browsing"}

	tests := []struct {
		name string
		info WindowInfo
		want bool
	}{
		{"normal code editor", WindowInfo{"Code", "main.go"}, false},
		{"password manager app", WindowInfo{"Bitwarden", "Vault"}, true},
		{"incognito browser title", WindowInfo{"Firefox", "Research — Private Browsing"}, true},
		{"case insensitive", WindowInfo{"CHROME", "New Tab - Incognito"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsExcluded(tt.info, apps, titles); got != tt.want {
				t.Errorf("IsExcluded(%+v) = %v, want %v", tt.info, got, tt.want)
			}
		})
	}
}

func TestCapturerInMemoryDedupAndPause(t *testing.T) {
	jobs := make(chan ocr.Job, 10)
	prov := &fakeProvider{imgs: []image.Image{
		makeSolid(color.White),
		makeSolid(color.White), // identical -> skipped
		makeSolid(color.Black), // excluded window -> skipped
		makeSolid(color.Black), // allowed -> captured
	}}
	insp := &fakeInspector{infos: []WindowInfo{
		{AppName: "Code", WindowTitle: "main.go"},
		{AppName: "Code", WindowTitle: "main.go"},
		{AppName: "1Password", WindowTitle: "Vault"},
		{AppName: "Terminal", WindowTitle: "zsh"},
	}}

	c := New(Options{
		Interval:     time.Second,
		ExcludedApps: []string{"1password"},
		Provider:     prov,
		Inspector:    insp,
		Differ:       diff.NewPixel(0.1),
		Jobs:         jobs,
	})

	ctx := context.Background()
	var prev image.Image
	for range 4 {
		prev = c.captureOnce(ctx, time.Now(), prev)
	}

	c.Pause()
	c.captureOnce(ctx, time.Now(), prev)
	if !c.IsPaused() {
		t.Fatal("expected paused state")
	}

	m := c.Metrics()
	if m.Captured != 2 {
		t.Errorf("Captured = %d, want 2", m.Captured)
	}
	if m.SkippedDiff != 1 {
		t.Errorf("SkippedDiff = %d, want 1", m.SkippedDiff)
	}
	if m.SkippedExcluded != 1 {
		t.Errorf("SkippedExcluded = %d, want 1", m.SkippedExcluded)
	}

	job := <-jobs
	if len(job.ImageData) == 0 || job.ImagePath != "" {
		t.Errorf("expected in-memory PNG bytes with empty ImagePath, got len=%d path=%q", len(job.ImageData), job.ImagePath)
	}
}

func TestNewFrameIDUnique(t *testing.T) {
	now := time.Now()
	id1 := newFrameID(now)
	id2 := newFrameID(now)
	if id1 == id2 {
		t.Errorf("expected unique frame IDs, both were %q", id1)
	}
}
