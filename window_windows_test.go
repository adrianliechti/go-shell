package shell

import "testing"

func TestCascadeRect(t *testing.T) {
	work := rect{0, 0, 1920, 1032}

	tests := []struct {
		name  string
		front rect
		want  rect
	}{
		{"offset", rect{100, 100, 1100, 800}, rect{140, 140, 1140, 840}},
		{"wraps at the bottom", rect{100, 300, 1100, 1020}, rect{0, 0, 1000, 720}},
		{"wraps at the right", rect{900, 100, 1900, 800}, rect{0, 0, 1000, 700}},
		{"larger than the work area", rect{-8, -8, 2000, 1100}, rect{0, 0, 1920, 1032}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cascadeRect(tt.front, work, 40); got != tt.want {
				t.Fatalf("cascadeRect = %+v, want %+v", got, tt.want)
			}
		})
	}
}
