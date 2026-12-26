package shell

import (
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

// Exercise the same COM slots as a real WebView2. Deliberately return a
// failing HRESULT without changing GetLastError.
type testSettings struct {
	comObject
	disabled []int
	enabled  []int
	fail     int
	released int
}

func recordSetting(slot int) uintptr {
	return windows.NewCallback(func(s *testSettings, value uintptr) uintptr {
		if value > 1 || s.fail == slot {
			return 0x80004005
		}
		if value == 0 {
			s.disabled = append(s.disabled, slot)
		} else {
			s.enabled = append(s.enabled, slot)
		}
		return 0
	})
}

var testSettingsVtbl = [128]uintptr{
	2: windows.NewCallback(func(s *testSettings) uintptr { s.released++; return 0 }),
	3: windows.NewCallback(func(s *testSettings, out **testSettings) uintptr {
		if s.fail == 3 {
			return 0x80004005
		}
		*out = s
		return 0
	}),
	6:  recordSetting(6),
	12: recordSetting(12),
	14: recordSetting(14),
	16: recordSetting(16),
	18: recordSetting(18),
}

func TestWebSettings(t *testing.T) {
	for _, tc := range []struct {
		name              string
		external          bool
		opts              Options
		fail              int
		disabled, enabled []int
	}{
		{"default", false, Options{}, 0, []int{12, 14}, nil},
		{"debug", false, Options{Debug: true}, 0, nil, []int{12, 14}},
		{"app handles zoom", false, Options{ZoomCommands: true}, 0, []int{12, 14, 18}, nil},
		{"external disables messages and host objects", true, Options{ZoomCommands: true}, 0, []int{12, 14, 6, 16}, nil},
		{"external debug preserves isolation", true, Options{Debug: true}, 0, []int{6, 16}, []int{12, 14}},
		{"missing settings", true, Options{}, 3, nil, nil},
		{"cannot disable developer tools", false, Options{}, 12, nil, nil},
		{"cannot disable context menus", false, Options{}, 14, []int{12}, nil},
		{"cannot disable web messages", true, Options{}, 6, []int{12, 14}, nil},
		{"cannot disable host objects", true, Options{}, 16, []int{12, 14, 6}, nil},
		{"cannot disable zoom", false, Options{ZoomCommands: true}, 18, []int{12, 14}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &testSettings{comObject: comObject{vtbl: &testSettingsVtbl}, fail: tc.fail}
			err := configureWebSettings(&s.comObject, tc.external, tc.opts)
			if (err != nil) != (tc.fail != 0) || !slices.Equal(s.disabled, tc.disabled) || !slices.Equal(s.enabled, tc.enabled) {
				t.Fatalf("disabled %v, enabled %v, error %v", s.disabled, s.enabled, err)
			}
			if tc.fail != 3 && s.released != 1 {
				t.Fatalf("settings released %d times", s.released)
			}
		})
	}
}
