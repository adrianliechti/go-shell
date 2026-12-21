package main

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestMacIcon(t *testing.T) {
	blue := color.RGBA{40, 80, 200, 255}
	red := color.RGBA{220, 30, 30, 255}

	full := image.NewRGBA(image.Rect(0, 0, 512, 512))
	draw.Draw(full, full.Bounds(), image.NewUniform(blue), image.Point{}, draw.Src)

	// a rounded square of its own, with a margin
	rounded := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	draw.DrawMask(rounded, rounded.Bounds(), image.NewUniform(blue), image.Point{}, squircle(image.Rect(32, 32, 992, 992)), image.Point{}, draw.Src)

	glyph := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	draw.Draw(glyph, image.Rect(412, 412, 612, 612), image.NewUniform(red), image.Point{}, draw.Src)

	for _, tc := range []struct {
		name   string
		src    image.Image
		center color.RGBA
		top    func(color.RGBA) bool // inside the shape, near its top edge
	}{
		{"full-bleed", full, blue, func(c color.RGBA) bool { return c == blue }},
		{"rounded", rounded, blue, func(c color.RGBA) bool { return c == blue }},
		{"glyph", glyph, red, func(c color.RGBA) bool { return c.A == 255 && c.R > 230 && c.G > 230 && c.B > 230 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := macIcon(macArtwork(tc.src))
			if b := img.Bounds(); b != image.Rect(0, 0, 1024, 1024) {
				t.Fatalf("bounds %v", b)
			}
			if c := img.RGBAAt(512, 512); c != tc.center {
				t.Errorf("center %v, want %v", c, tc.center)
			}
			if c := img.RGBAAt(512, 120); !tc.top(c) {
				t.Errorf("near the top of the shape: %v", c)
			}
			if c := img.RGBAAt(4, 4); c.A != 0 {
				t.Errorf("corner of the canvas: %v, want transparent", c)
			}
			// outside the shape's corner, the canvas is (nearly) clear
			if c := img.RGBAAt(104, 104); c.A > 60 {
				t.Errorf("outside the shape's corner: %v", c)
			}
			// the shadow below the shape
			if c := img.RGBAAt(512, 930); c.A == 0 || c.A > 128 || c.R > 10 {
				t.Errorf("shadow below the shape: %v", c)
			}
		})
	}
}
