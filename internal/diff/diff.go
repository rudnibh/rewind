package diff

import (
	"fmt"
	"image"

	"github.com/corona10/goimagehash"
)

type Differ interface {
	Changed(a, b image.Image) (bool, error)
}

type PHash struct {
	Threshold int
}

func NewPHash(threshold int) *PHash {
	return &PHash{Threshold: threshold}
}

func (p *PHash) Changed(a, b image.Image) (bool, error) {
	ha, err := goimagehash.PerceptionHash(a)
	if err != nil {
		return false, fmt.Errorf("hash a: %w", err)
	}
	hb, err := goimagehash.PerceptionHash(b)
	if err != nil {
		return false, fmt.Errorf("hash b: %w", err)
	}
	dist, err := ha.Distance(hb)
	if err != nil {
		return false, fmt.Errorf("hamming distance: %w", err)
	}
	return dist > p.Threshold, nil
}

type Pixel struct {
	Threshold float64
}

func NewPixel(threshold float64) *Pixel {
	return &Pixel{Threshold: threshold}
}

func (p *Pixel) Changed(a, b image.Image) (bool, error) {
	boundsA := a.Bounds()
	boundsB := b.Bounds()
	if boundsA != boundsB {
		return true, nil
	}

	total := boundsA.Dx() * boundsA.Dy()
	if total == 0 {
		return false, nil
	}

	var diff int
	for y := boundsA.Min.Y; y < boundsA.Max.Y; y++ {
		for x := boundsA.Min.X; x < boundsA.Max.X; x++ {
			ra, ga, ba, _ := a.At(x, y).RGBA()
			rb, gb, bb, _ := b.At(x, y).RGBA()
			if ra != rb || ga != gb || ba != bb {
				diff++
			}
		}
	}

	ratio := float64(diff) / float64(total)
	return ratio > p.Threshold, nil
}
