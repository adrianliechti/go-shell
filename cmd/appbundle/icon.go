package main

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/draw"
	"golang.org/x/image/vector"

	"github.com/adrianliechti/go-shell/internal/iconcar"
)

// The macOS icon grid: icons are drawn on a canvas of 1024 pixels, in a
// rounded square of 824 centered on it, over a soft shadow.
const (
	iconSize = iconcar.Size
	iconGrid = 824
)

// macArtwork normalizes the PNG once for both formats. A square design
// already supplies the face of the icon. For a glyph, preserve its padding
// and transparency so macOS can draw the background separately.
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

// macIcon draws the flattened icon for macOS versions before 26.
func macIcon(canvas *image.RGBA, fullBleed bool) *image.RGBA {
	o := (iconSize - iconGrid) / 2
	grid := image.Rect(o, o, o+iconGrid, o+iconGrid)
	face := image.NewRGBA(canvas.Bounds())
	if fullBleed {
		draw.CatmullRom.Scale(face, grid, canvas, canvas.Bounds(), draw.Src, nil)
	} else {
		// a light gradient, from top to bottom, and the glyph on it
		for y := grid.Min.Y; y < grid.Max.Y; y++ {
			t := float64(y-grid.Min.Y) / iconGrid
			v := math.Round(255 - 22*t) // (a touch bluer: blue stays at 255 longer)
			c := color.RGBA{uint8(v), uint8(v), uint8(min(255, v+4)), 255}
			draw.Draw(face, image.Rect(grid.Min.X, y, grid.Max.X, y+1), image.NewUniform(c), image.Point{}, draw.Src)
		}
		draw.CatmullRom.Scale(face, grid, canvas, canvas.Bounds(), draw.Over, nil)
	}

	mask := squircle(grid)
	out := image.NewRGBA(canvas.Bounds())
	shadow := image.NewAlpha(canvas.Bounds())
	draw.Draw(shadow, shadow.Bounds().Add(image.Pt(0, 10)), mask, image.Point{}, draw.Src)
	draw.DrawMask(out, out.Bounds(), image.NewUniform(color.NRGBA{A: 82}), image.Point{}, blur(shadow, 12), image.Point{}, draw.Over)
	draw.DrawMask(out, out.Bounds(), face, image.Point{}, mask, image.Point{}, draw.Over)
	return out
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

// squircle returns the coverage of the macOS icon shape in r.
func squircle(r image.Rectangle) *image.Alpha {
	const n, steps = 5.0, 720
	cx, cy := float64(r.Min.X+r.Max.X)/2, float64(r.Min.Y+r.Max.Y)/2
	rx, ry := float64(r.Dx())/2, float64(r.Dy())/2
	z := vector.NewRasterizer(iconSize, iconSize)
	for i := range steps {
		t := float64(i) / steps * 2 * math.Pi
		c, s := math.Cos(t), math.Sin(t)
		x := cx + rx*math.Copysign(math.Pow(math.Abs(c), 2/n), c)
		y := cy + ry*math.Copysign(math.Pow(math.Abs(s), 2/n), s)
		if i == 0 {
			z.MoveTo(float32(x), float32(y))
		} else {
			z.LineTo(float32(x), float32(y))
		}
	}
	z.ClosePath()
	a := image.NewAlpha(image.Rect(0, 0, iconSize, iconSize))
	z.Draw(a, a.Bounds(), image.Opaque, image.Point{})
	return a
}

// blur blurs a mask with a Gaussian of standard deviation sigma.
func blur(a *image.Alpha, sigma float64) *image.Alpha {
	r := int(math.Ceil(3 * sigma))
	k := make([]float64, 2*r+1)
	sum := 0.0
	for i := range k {
		d := float64(i - r)
		k[i] = math.Exp(-d * d / (2 * sigma * sigma))
		sum += k[i]
	}
	for i := range k {
		k[i] /= sum
	}
	b := a.Bounds()
	pass := func(src *image.Alpha, dx, dy int) *image.Alpha {
		dst := image.NewAlpha(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				v := 0.0
				for i, w := range k {
					if p := image.Pt(x+(i-r)*dx, y+(i-r)*dy); p.In(b) {
						v += w * float64(src.Pix[src.PixOffset(p.X, p.Y)])
					}
				}
				dst.Pix[dst.PixOffset(x, y)] = uint8(math.Round(v))
			}
		}
		return dst
	}
	return pass(pass(a, 1, 0), 0, 1)
}
