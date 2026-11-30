package web

import "testing"

func TestPercent(t *testing.T) {
	for f, want := range map[float64]string{0: "0", 0.29: "29", 0.57: "57", 0.75: "75", 0.996: "99", 1: "100"} {
		if got := percent(f); got != want+" %" {
			t.Errorf("percent(%v) = %q; want %s %%", f, got, want)
		}
	}
}
