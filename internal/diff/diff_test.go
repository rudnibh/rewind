package diff

import (
	"image"
	"image/color"
	"testing"
)

func solidImage(c color.Color, w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func gradientImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8((x + y) % 256)
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return img
}

func invertedGradientImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(255 - (x+y)%256)
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return img
}

func TestPixelChanged(t *testing.T) {
	tests := []struct {
		name      string
		a, b      image.Image
		threshold float64
		want      bool
	}{
		{
			name:      "identical images",
			a:         solidImage(color.White, 10, 10),
			b:         solidImage(color.White, 10, 10),
			threshold: 0.01,
			want:      false,
		},
		{
			name:      "completely different",
			a:         solidImage(color.White, 10, 10),
			b:         solidImage(color.Black, 10, 10),
			threshold: 0.01,
			want:      true,
		},
		{
			name:      "different sizes always changed",
			a:         solidImage(color.White, 10, 10),
			b:         solidImage(color.White, 20, 20),
			threshold: 0.0,
			want:      true,
		},
		{
			name:      "high threshold ignores small diff",
			a:         solidImage(color.White, 100, 100),
			b:         solidImage(color.Black, 100, 100),
			threshold: 1.01,
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := NewPixel(tt.threshold)
			got, err := d.Changed(tt.a, tt.b)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("Changed() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPHashChanged(t *testing.T) {
	tests := []struct {
		name      string
		a, b      image.Image
		threshold int
		want      bool
	}{
		{
			name:      "identical images",
			a:         gradientImage(64, 64),
			b:         gradientImage(64, 64),
			threshold: 5,
			want:      false,
		},
		{
			name:      "gradient vs inverted gradient",
			a:         gradientImage(64, 64),
			b:         invertedGradientImage(64, 64),
			threshold: 5,
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := NewPHash(tt.threshold)
			got, err := d.Changed(tt.a, tt.b)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("Changed() = %v, want %v", got, tt.want)
			}
		})
	}
}
