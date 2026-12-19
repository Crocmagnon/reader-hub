package web

import (
	"io/fs"
	"testing"
)

func TestPercent(t *testing.T) {
	sub, err := fs.Sub(localeFS, "locales")
	if err != nil {
		t.Fatal(err)
	}
	ls, err := loadLocales(sub)
	if err != nil {
		t.Fatal(err)
	}
	for accept, suffix := range map[string]string{"fr": "\u202f%", "en": "%"} {
		l := ls.match(accept)
		for f, want := range map[float64]string{0: "0", 0.29: "29", 0.57: "57", 0.75: "75", 0.996: "99", 1: "100"} {
			if got := l.percent(f); got != want+suffix {
				t.Errorf("%s: percent(%v) = %q; want %q", accept, f, got, want+suffix)
			}
		}
	}
}
