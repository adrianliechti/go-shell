package main

import (
	"image"

	"golang.org/x/image/draw"

	"github.com/adrianliechti/go-shell/internal/iconcar"
)

const iconSize = iconcar.Size

// macArtwork scales the PNG to the icon canvas. A square design already
// supplies the face of the icon. For a glyph, preserve its padding and
// transparency so macOS can draw the background separately.
func macArtwork(src image.Image) (*image.RGBA, bool) {
	canvas := image.NewRGBA(image.Rect(0, 0, iconSize, iconSize))
	draw.CatmullRom.Scale(canvas, canvas.Bounds(), src, src.Bounds(), draw.Src, nil)
	r, fullBleed := filled(canvas)
	if fullBleed && r != canvas.Bounds() {
		cropped := image.NewRGBA(canvas.Bounds())
		draw.CatmullRom.Scale(cropped, cropped.Bounds(), canvas, r, draw.Src, nil)
		return cropped, true
	}
	return canvas, fullBleed
}

// filled returns the bounds of an icon's visible part, and whether it
// fills them as a square: nearly square, at least half the canvas wide,
// and covered for nine tenths at least (a superellipse covers about 94%,
// a circle 79%).
func filled(img *image.RGBA) (image.Rectangle, bool) {
	var r image.Rectangle
	opaque := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y).A >= 128 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
				opaque++
			}
		}
	}
	w, h := r.Dx(), r.Dy()
	square := w >= b.Dx()/2 && abs(w-h) <= max(w, h)/20
	return r, square && opaque*10 >= w*h*9
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
