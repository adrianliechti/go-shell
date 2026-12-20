//go:build windows

package shell

import "testing"

func TestMenuLabelKeepsAmpersandsAndTabs(t *testing.T) {
	if got := menuLabel("Search for \u201cR&D\tlab\u201d"); got != "Search for \u201cR&&D lab\u201d" {
		t.Fatalf("menuLabel = %q", got)
	}
}
