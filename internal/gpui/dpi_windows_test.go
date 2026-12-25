//go:build windows

package gpui

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestScaleFollowsMonitorDPI(t *testing.T) {
	for _, tc := range []struct{ size, dpi, want int32 }{
		{1440, 96, 1440},
		{1440, 144, 2160},
		{900, 120, 1125},
	} {
		if got := scale(tc.size, tc.dpi); got != tc.want {
			t.Errorf("scale(%d, %d) = %d, want %d", tc.size, tc.dpi, got, tc.want)
		}
	}
}

func TestCenteredStaysInsideTheWorkArea(t *testing.T) {
	// A 2560x1440 panel whose taskbar is docked on the left.
	area := windows.Rect{Left: 140, Top: 0, Right: 2560, Bottom: 1440}

	fits := centered(area, 2000, 1200)
	if want := (windows.Rect{Left: 350, Top: 120, Right: 2350, Bottom: 1320}); fits != want {
		t.Errorf("centered = %+v, want %+v", fits, want)
	}
	if got := centered(area, 3000, 2000); got != area {
		t.Errorf("an oversized window = %+v, want the work area %+v", got, area)
	}
}
