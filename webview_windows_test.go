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
	fail     int
	released int
}

func disableSetting(slot int) uintptr {
	return windows.NewCallback(func(s *testSettings, value uintptr) uintptr {
		if value != 0 || s.fail == slot {
			return 0x80004005
		}
		s.disabled = append(s.disabled, slot)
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
	6:  disableSetting(6),
	16: disableSetting(16),
	18: disableSetting(18),
}

func TestWebSettings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		external bool
		fail     int
		disabled []int
	}{
		{"app handles zoom", false, 0, []int{18}},
		{"external disables messages and host objects", true, 0, []int{6, 16}},
		{"missing settings", true, 3, nil},
		{"cannot disable web messages", true, 6, nil},
		{"cannot disable host objects", true, 16, []int{6}},
		{"cannot disable zoom", false, 18, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &testSettings{comObject: comObject{vtbl: &testSettingsVtbl}, fail: tc.fail}
			err := configureWebSettings(&s.comObject, tc.external)
			if (err != nil) != (tc.fail != 0) || !slices.Equal(s.disabled, tc.disabled) {
				t.Fatalf("disabled %v, error %v", s.disabled, err)
			}
			if tc.fail != 3 && s.released != 1 {
				t.Fatalf("settings released %d times", s.released)
			}
		})
	}
}
