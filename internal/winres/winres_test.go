package winres

import (
	"bytes"
	"debug/pe"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var targets = []struct {
	arch                string
	machine, relocation uint16
}{
	{"amd64", pe.IMAGE_FILE_MACHINE_AMD64, 3},
	{"arm64", pe.IMAGE_FILE_MACHINE_ARM64, 2},
}

func TestResourceObjects(t *testing.T) {
	src := image.NewNRGBA(image.Rect(3, 5, 35, 21))
	for y := range 16 {
		for x := range 32 {
			src.SetNRGBA(3+x, 5+y, color.NRGBA{R: 255, A: 255})
		}
	}
	opts := Options{Name: `A & B "Go"`, Description: "Zürich <app> 🚀", Company: "A&B", Icon: src}
	for _, tc := range targets {
		t.Run(tc.arch, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "rsrc_windows_"+tc.arch+".syso")
			if err := Syso(path, tc.arch, opts); err != nil {
				t.Fatal(err)
			}
			f, r := openResources(t, path, tc.machine)
			relocs := f.Section(".rsrc").Relocs
			if len(relocs) != 9 || len(f.Symbols) != 1 || f.Symbols[0].Name != ".rsrc" {
				t.Fatalf("unexpected relocations or symbols: %v %v", relocs, f.Symbols)
			}
			for _, reloc := range relocs {
				if reloc.Type != tc.relocation || reloc.SymbolTableIndex != 0 {
					t.Errorf("unexpected resource relocation %+v", reloc)
				}
			}
			checkIcons(t, r, true)
			checkManifest(t, r, opts)
			checkVersions(t, r, opts)
		})
	}
}

// Inspect appbundle's actual output after cross-compilation. At this point
// the linker must have fixed up every resource address in the image.
func TestLinkedExample(t *testing.T) {
	dir := os.Getenv("GO_SHELL_WINDOWS_BUILDS")
	if dir == "" {
		t.Skip("requires the packaged Windows examples")
	}
	opts := Options{Name: "Example", Description: "Example"}
	for _, tc := range targets {
		t.Run(tc.arch, func(t *testing.T) {
			f, r := openResources(t, filepath.Join(dir, tc.arch, "Example.exe"), tc.machine)
			h, ok := f.OptionalHeader.(*pe.OptionalHeader64)
			if !ok || h.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI || r.addr == 0 ||
				h.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_RESOURCE].VirtualAddress != r.addr {
				t.Fatal("expected a GUI executable with a resource directory")
			}
			checkIcons(t, r, false)
			checkManifest(t, r, opts)
			checkVersions(t, r, opts)
		})
	}
}

type resourceSection struct {
	data []byte
	addr uint32
}

func openResources(t *testing.T, path string, machine uint16) (*pe.File, resourceSection) {
	t.Helper()
	f, err := pe.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if f.Machine != machine {
		t.Fatalf("machine %#x, want %#x", f.Machine, machine)
	}
	rsrc := f.Section(".rsrc")
	if rsrc == nil {
		t.Fatal("missing resource section")
	}
	data, err := rsrc.Data()
	if err != nil {
		t.Fatal(err)
	}
	return f, resourceSection{data, rsrc.VirtualAddress}
}

func (r resourceSection) get(t *testing.T, kind, id, lang uint32) []byte {
	t.Helper()
	offset := uint32(0)
	for level, want := range []uint32{kind, id, lang} {
		dir := r.data[offset:]
		count := int(le.Uint16(dir[14:]))
		found := false
		for i := range count {
			entry := dir[16+8*i:]
			if le.Uint32(entry) == want {
				target := le.Uint32(entry[4:])
				if (target>>31 == 1) != (level < 2) {
					t.Fatal("invalid subdirectory flag")
				}
				offset = target & 0x7fffffff
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing resource %d/%d/%d", kind, id, lang)
		}
	}
	start := le.Uint32(r.data[offset:]) - r.addr
	n := le.Uint32(r.data[offset+4:])
	if start%4 != 0 || uint64(start)+uint64(n) > uint64(len(r.data)) {
		t.Fatalf("bad resource address %#x, size %d", start, n)
	}
	return r.data[start : start+n]
}

func checkIcons(t *testing.T, r resourceSection, checkPadding bool) {
	t.Helper()
	group := r.get(t, 14, 1, 0)
	if len(group) != 6+5*14 || !bytes.Equal(group[:6], []byte{0, 0, 1, 0, 5, 0}) {
		t.Fatalf("bad icon group: %x", group)
	}
	for i, size := range []int{256, 64, 48, 32, 16} {
		entry := group[6+14*i:]
		icon := r.get(t, 3, uint32(le.Uint16(entry[12:])), 0)
		if entry[0] != byte(size) || entry[1] != byte(size) || le.Uint16(entry[6:]) != 32 || int(le.Uint32(entry[8:])) != len(icon) {
			t.Fatalf("bad icon entry for size %d: %x", size, entry[:14])
		}
		img, err := png.Decode(bytes.NewReader(icon))
		if err != nil || img.Bounds().Size() != image.Pt(size, size) {
			t.Fatalf("bad PNG for size %d: %v", size, err)
		}
		if !checkPadding {
			continue
		}
		_, _, _, top := img.At(0, 0).RGBA()
		red, _, _, alpha := img.At(size/2, size/2).RGBA()
		if top != 0 || red != 65535 || alpha != 65535 {
			t.Errorf("%dpx icon lost padding or color", size)
		}
	}
}

func checkManifest(t *testing.T, r resourceSection, opts Options) {
	t.Helper()
	var app struct {
		Identity struct {
			Name string `xml:"name,attr"`
		} `xml:"assemblyIdentity"`
		Description string `xml:"description"`
		DPI         string `xml:"application>windowsSettings>dpiAwareness"`
		LongPaths   bool   `xml:"application>windowsSettings>longPathAware"`
		Controls    struct {
			Version string `xml:"version,attr"`
		} `xml:"dependency>dependentAssembly>assemblyIdentity"`
	}
	if err := xml.Unmarshal(r.get(t, 24, 1, 0x409), &app); err != nil {
		t.Fatal(err)
	}
	if app.Identity.Name != opts.Name || app.Description != opts.Description || !strings.EqualFold(app.DPI, "PerMonitorV2,System") || !app.LongPaths || app.Controls.Version != "6.0.0.0" {
		t.Errorf("unexpected manifest %+v", app)
	}
}

func checkVersions(t *testing.T, r resourceSection, opts Options) {
	t.Helper()
	for _, lang := range []uint32{0, 0x409} {
		info := r.get(t, 16, 1, lang)
		if int(le.Uint16(info)) != len(info) || le.Uint16(info[2:]) != 52 || le.Uint32(info[40:]) != 0xfeef04bd {
			t.Fatal("invalid VS_VERSION_INFO")
		}
		if bytes.Contains(info, wide("CompanyName")) != (opts.Company != "") {
			t.Error("unexpected company field")
		}
		for _, s := range []string{fmt.Sprintf("%04x04b0", lang), opts.Name, opts.Description, opts.Company, opts.Name + ".exe", "0.0.0.0"} {
			if s != "" && !bytes.Contains(info, wide(s)) {
				t.Errorf("missing version string %q", s)
			}
		}
		if le.Uint32(info[len(info)-4:]) != 1200<<16|lang {
			t.Error("wrong Translation")
		}
	}
}

func TestSysoPreservesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rsrc_windows_amd64.syso")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := Options{Name: "App", Icon: image.NewRGBA(image.Rect(0, 0, 8, 8))}
	if err := Syso(path, "amd64", opts); !os.IsExist(err) {
		t.Fatalf("Syso error = %v, want file exists", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "original" {
		t.Fatalf("existing resource changed: %q, %v", b, err)
	}
}

func TestInvalidResources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.syso")
	icon := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for _, tc := range []struct {
		arch string
		opts Options
	}{
		{"invalid", Options{Icon: icon}},
		{"amd64", Options{}},
		{"amd64", Options{Icon: image.NewRGBA(image.Rectangle{})}},
		{"amd64", Options{Icon: icon, Company: "a\x00b"}},
		{"amd64", Options{Icon: icon, Description: strings.Repeat("x", 32768)}},
	} {
		if err := Syso(path, tc.arch, tc.opts); err == nil {
			t.Error("invalid resource input accepted")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("failed generation left a resource object behind")
		}
	}
}
