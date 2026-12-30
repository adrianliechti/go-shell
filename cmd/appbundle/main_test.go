package main

import (
	"bytes"
	"encoding/xml"
	"slices"
	"testing"
)

func TestIconMetadata(t *testing.T) {
	data := plist("Example", "com.example.app", "1", "26.0", "", "", "", false)
	if !bytes.Contains(data, []byte("<key>CFBundleIconName</key>\n        <string>AppIcon</string>")) {
		t.Error("missing AppIcon name")
	}
	if bytes.Contains(data, []byte("<key>CFBundleIconFile</key>")) {
		t.Error("unexpected icon.icns reference")
	}
}

func TestSupportedMinos(t *testing.T) {
	for minos, want := range map[string]bool{
		"14.0": false, "15.6.1": false, "25.9": false, "": false, "x": false,
		"26": true, "26.0": true, "27.3": true,
	} {
		if got := supportedMinos(minos); got != want {
			t.Errorf("supportedMinos(%q) = %t, want %t", minos, got, want)
		}
	}
}

func TestPlistMetadataRoundTrip(t *testing.T) {
	for _, optional := range []struct{ copyright, microphone, camera string }{
		{},
		{`© A & B <company> "2026"`, `Dictate <prompts> & "notes"`, `Show <video> & "calls"`},
	} {
		copyright, microphone := optional.copyright, optional.microphone
		t.Run(copyright, func(t *testing.T) {
			name := `Research & Notes <desktop> "edition"`
			id, version, minos := "com.example.a&b", "1.0<2", "26.0&later"
			var decoded struct {
				Dict struct {
					Elements []struct {
						XMLName xml.Name
						Text    string `xml:",chardata"`
					} `xml:",any"`
				} `xml:"dict"`
			}
			if err := xml.Unmarshal(plist(name, id, version, minos, copyright, microphone, optional.camera, false), &decoded); err != nil {
				t.Fatalf("invalid plist XML: %v", err)
			}
			values := make(map[string]string)
			entries := decoded.Dict.Elements
			if len(entries)%2 != 0 {
				t.Fatal("plist dictionary has an unmatched key/value")
			}
			for i := 0; i < len(entries); i += 2 {
				if entries[i].XMLName.Local != "key" {
					t.Fatalf("expected key, got %s", entries[i].XMLName.Local)
				}
				if entries[i+1].XMLName.Local == "string" {
					values[entries[i].Text] = entries[i+1].Text
				}
			}
			for key, want := range map[string]string{
				"CFBundleName": name, "CFBundleDisplayName": name,
				"CFBundleExecutable": name, "CFBundleIdentifier": id,
				"CFBundleVersion": version, "CFBundleShortVersionString": version,
				"LSMinimumSystemVersion": minos,
			} {
				if got := values[key]; got != want {
					t.Errorf("%s = %q, want %q", key, got, want)
				}
			}
			got, present := values["NSHumanReadableCopyright"]
			if got != copyright || present != (copyright != "") {
				t.Errorf("copyright = %q (present %t), want %q", got, present, copyright)
			}
			got, present = values["NSCameraUsageDescription"]
			if got != optional.camera || present != (optional.camera != "") {
				t.Errorf("camera = %q (present %t), want %q", got, present, optional.camera)
			}
			got, present = values["NSMicrophoneUsageDescription"]
			if got != microphone || present != (microphone != "") {
				t.Errorf("microphone = %q (present %t), want %q", got, present, microphone)
			}
		})
	}
}

func TestBrowserMetadata(t *testing.T) {
	for _, browser := range []bool{false, true} {
		data := plist("My Browser", "com.example.browser", "1", "26.0", "© A & B", "Dictate", "", browser)
		var doc struct {
			Lists []struct {
				Dicts []struct {
					Keys   []string `xml:"key"`
					Values []string `xml:"string"`
					Types  []string `xml:"array>string"`
				} `xml:"dict"`
			} `xml:"dict>array"`
		}
		if err := xml.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"CFBundleURLTypes", "CFBundleDocumentTypes"} {
			if bytes.Contains(data, []byte("<key>"+key+"</key>")) != browser {
				t.Errorf("unexpected %s declaration with -browser=%t", key, browser)
			}
		}
		if !browser {
			continue
		}
		if len(doc.Lists) != 2 {
			t.Fatalf("expected two browser declarations, got %+v", doc.Lists)
		}
		for i, want := range [][]string{{"http", "https"}, {"public.html", "public.xhtml"}} {
			d := doc.Lists[i].Dicts
			if len(d) != 1 || !slices.Equal(d[0].Types, want) || !slices.Contains(d[0].Values, "Viewer") ||
				!slices.Contains(d[0].Keys, []string{"CFBundleURLSchemes", "LSItemContentTypes"}[i]) {
				t.Errorf("browser declaration %+v, want viewer for %q", d, want)
			}
		}
	}
}
