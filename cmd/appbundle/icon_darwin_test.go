package main

import (
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Check both the bundle resources and macOS's interpretation of the catalog.
// Older versions of assetutil don't know about icon layer stacks.
func TestMacIcons(t *testing.T) {
	host, err := exec.Command("sw_vers", "-productVersion").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		minos           string
		fullBleed, icns bool
		layers          int
	}{
		{"14.0", true, true, 1},
		{"26.0", false, false, 2},
	} {
		t.Run(tc.minos, func(t *testing.T) {
			src := image.NewRGBA(image.Rect(0, 0, 128, 128))
			r := src.Bounds()
			if !tc.fullBleed {
				r = image.Rect(48, 16, 80, 112)
			}
			draw.Draw(src, r, image.NewUniform(color.RGBA{0x40, 0x80, 0xc0, 0xff}), image.Point{}, draw.Src)
			dir := t.TempDir()
			if err := writeMacIcons(dir, tc.minos, src); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(filepath.Join(dir, "icon.icns"))
			if (tc.icns && err != nil) || (!tc.icns && !os.IsNotExist(err)) {
				t.Fatalf("icon.icns: %v, expected present=%t", err, tc.icns)
			}
			path := filepath.Join(dir, "Assets.car")
			if info, err := os.Stat(path); err != nil || info.Size() == 0 {
				t.Fatalf("missing or empty catalog: %v", err)
			}
			if needsICNS(strings.TrimSpace(string(host))) {
				return
			}
			if out, err := exec.Command("assetutil", "-Z", path).CombinedOutput(); err != nil {
				t.Fatalf("invalid catalog: %v\n%s", err, out)
			}
			out, err := exec.Command("assetutil", "-I", path).Output()
			if err != nil {
				t.Fatal(err)
			}
			var assets []struct {
				Name, AssetType, Appearance         string
				LayerCount, PixelWidth, PixelHeight int
			}
			if err := json.Unmarshal(out, &assets); err != nil {
				t.Fatal(err)
			}
			var images int
			stack := make(map[string]int)
			for _, a := range assets {
				switch a.AssetType {
				case "IconImageStack":
					if a.Name == "AppIcon" {
						stack[a.Appearance] = a.LayerCount
					}
				case "Image":
					images++
					if a.PixelWidth != 1024 || a.PixelHeight != 1024 {
						t.Errorf("artwork size %dx%d", a.PixelWidth, a.PixelHeight)
					}
				}
			}
			if images != 1 {
				t.Errorf("got %d bitmaps, want one shared bitmap", images)
			}
			for _, appearance := range []string{"NSAppearanceNameAqua", "NSAppearanceNameDarkAqua", "ISAppearanceTintable"} {
				if stack[appearance] != tc.layers {
					t.Errorf("%s: %d layers, want %d", appearance, stack[appearance], tc.layers)
				}
			}
		})
	}
}
