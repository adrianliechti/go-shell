package shell

import (
	"image"
	"testing"
)

func TestIOSurfacePatches(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 13, 7))
	p := caImage{size: img.Rect.Size()}
	defer p.close()
	if err := p.update([]*image.RGBA{img}); err != nil {
		t.Fatal(err)
	}
	first := p.buffer
	if err := p.update([]*image.RGBA{
		img.SubImage(image.Rect(2, 1, 5, 6)).(*image.RGBA),
		img.SubImage(image.Rect(8, 3, 13, 7)).(*image.RGBA),
	}); err != nil {
		t.Fatal(err)
	}
	if p.buffer == nil || p.buffer == first {
		t.Fatal("modified a buffer still referenced by Core Animation")
	}
}
