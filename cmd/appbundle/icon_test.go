package main

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestMacArtwork(t *testing.T) {
	blue := color.RGBA{40, 80, 200, 255}
	red := color.RGBA{220, 30, 30, 255}

	full := image.NewRGBA(image.Rect(0, 0, 512, 512))
	draw.Draw(full, full.Bounds(), image.NewUniform(blue), image.Point{}, draw.Src)

	// a square of its own, with a margin
	inset := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	draw.Draw(inset, image.Rect(32, 32, 992, 992), image.NewUniform(blue), image.Point{}, draw.Src)

	// a disc covers too little of its square to be the icon's face
	disc := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	for y := range 1024 {
		for x := range 1024 {
			if dx, dy := x-512, y-512; dx*dx+dy*dy <= 400*400 {
				disc.SetRGBA(x, y, blue)
			}
		}
	}

	glyph := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	draw.Draw(glyph, image.Rect(412, 412, 612, 612), image.NewUniform(red), image.Point{}, draw.Src)

	for _, tc := range []struct {
		name           string
		src            image.Image
		fullBleed      bool
		center, corner color.RGBA
	}{
		{"full-bleed", full, true, blue, blue},
		{"inset", inset, true, blue, blue},
		{"disc", disc, false, blue, color.RGBA{}},
		{"glyph", glyph, false, red, color.RGBA{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			art, fullBleed := macArtwork(tc.src)
			if b := art.Bounds(); b != image.Rect(0, 0, iconSize, iconSize) {
				t.Fatalf("bounds %v", b)
			}
			if fullBleed != tc.fullBleed {
				t.Errorf("full bleed %t, want %t", fullBleed, tc.fullBleed)
			}
			if c := art.RGBAAt(512, 512); c != tc.center {
				t.Errorf("center %v, want %v", c, tc.center)
			}
			// A full-bleed design is cropped to fill the canvas; a glyph
			// keeps its transparent padding.
			if c := art.RGBAAt(2, 2); c != tc.corner {
				t.Errorf("corner %v, want %v", c, tc.corner)
			}
		})
	}
}
