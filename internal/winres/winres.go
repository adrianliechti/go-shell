// Package winres generates the Windows resources linked into an appbundle
// executable. The shell loads its window icon from RT_GROUP_ICON #1.
package winres

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"

	"golang.org/x/image/draw"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	rtManifest  = 24
	langEN      = 0x0409
)

type Options struct {
	Name        string
	Description string
	Company     string

	Icon image.Image
}

// Syso creates a resource object for arch ("amd64" or "arm64") at path.
// appbundle removes the object after linking, so never replace an existing file.
func Syso(path string, arch string, opts Options) error {
	if opts.Description == "" {
		opts.Description = opts.Name
	}
	for _, s := range []string{opts.Name, opts.Description, opts.Company} {
		if strings.IndexByte(s, 0) >= 0 {
			return errors.New("winres: embedded NUL in application metadata")
		}
	}

	icons, group, err := iconResources(opts.Icon)
	if err != nil {
		return err
	}

	// Entries at each level (type, ID, language) are sorted by numeric ID.
	// Provide both neutral and en-US version information for Explorer.
	versions := directory(1)
	for _, lang := range []uint16{0, langEN} {
		info, err := versionInfo(opts, lang)
		if err != nil {
			return err
		}
		versions.children = append(versions.children, resource{id: uint32(lang), data: info})
	}

	obj, err := object(arch, []resource{
		directory(rtIcon, icons...),
		directory(rtGroupIcon, directory(1, resource{data: group})),
		directory(rtVersion, versions),
		directory(rtManifest, directory(1, resource{id: langEN, data: manifest(opts)})),
	})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(obj)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// GRPICONDIR is an ICO directory with resource IDs in place of file offsets.
// Each entry names a separate, language-neutral PNG.
func iconResources(src image.Image) ([]resource, []byte, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, nil, errors.New("winres: missing or empty icon")
	}
	sizes := [...]int{256, 64, 48, 32, 16}
	group := []byte{0, 0, 1, 0, byte(len(sizes)), 0}
	icons := make([]resource, len(sizes))
	b := src.Bounds()
	side := max(b.Dx(), b.Dy())
	for i, size := range sizes {
		// Fit non-square artwork into the icon without stretching it.
		w := max(1, (size*b.Dx()+side/2)/side)
		h := max(1, (size*b.Dy()+side/2)/side)
		dst := image.NewNRGBA(image.Rect(0, 0, size, size))
		r := image.Rect(0, 0, w, h).Add(image.Pt((size-w)/2, (size-h)/2))
		draw.CatmullRom.Scale(dst, r, src, b, draw.Src, nil)
		var buf bytes.Buffer
		if err := png.Encode(&buf, dst); err != nil {
			return nil, nil, err
		}

		id := i + 1
		icons[i] = directory(uint32(id), resource{data: buf.Bytes()})
		// Size 256 is encoded as zero. One plane, 32 bits per pixel.
		group = append(group, byte(size), byte(size), 0, 0, 1, 0, 32, 0)
		group = le.AppendUint32(group, uint32(buf.Len()))
		group = le.AppendUint16(group, uint16(id))
	}
	return icons, group, nil
}

func manifest(opts Options) []byte {
	escape := func(text string) string {
		var buf bytes.Buffer
		xml.EscapeText(&buf, []byte(text))
		return buf.String()
	}
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="%s" version="1.0.0.0" processorArchitecture="*"/>
  <description>%s</description>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2,System</dpiAwareness>
      <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
    </windowsSettings>
  </application>
</assembly>
`, escape(opts.Name), escape(opts.Description))
}
