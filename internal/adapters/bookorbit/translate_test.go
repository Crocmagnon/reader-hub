package bookorbit

import (
	"math"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

func TestRawOf(t *testing.T) {
	pct := func(x float64) *float64 { return &x }
	st := func(status, source string) *readStatus { return &readStatus{Status: status, Source: source} }
	for _, tc := range []struct {
		status   *readStatus
		progress *float64
		want     upstream.Raw
	}{
		{st("read", "manual"), pct(10), "read"},
		{st("skimmed", "manual"), nil, "read"},
		{st("abandoned", "manual"), nil, "read"},
		{st("unread", "manual"), pct(50), "unread"},
		{st("want_to_read", "manual"), nil, "unread"},
		{st("reading", "manual"), pct(40), "p=40.0"},
		{st("on_hold", "manual"), pct(40), "p=40.0"},
		{st("rereading", "manual"), pct(40), "p=40.0"},
		{st("read", "auto"), pct(99), "p=99.0"},
		{nil, nil, "p=0.0"},
		{nil, pct(33.29999923706055), "p=33.3"},
	} {
		if got := rawOf(card{ReadStatus: tc.status, ReadingProgress: tc.progress}); got != tc.want {
			t.Errorf("%+v %v: %q, want %q", tc.status, tc.progress, got, tc.want)
		}
	}
}

func TestTranslator_Gestures(t *testing.T) {
	for _, tc := range []struct {
		prev, cur upstream.Raw
		kind      upstream.GestureKind // 0: none
		fraction  float64
	}{
		{"", "read", upstream.Read, 0},
		{"", "unread", 0, 0},
		{"", "p=30.0", upstream.Progress, 0.30},
		{"p=30.0", "p=40.0", upstream.Progress, 0.40},
		{"p=40.0", "p=10.0", 0, 0},
		{"p=40.0", "read", upstream.Read, 0},
		{"read", "unread", upstream.Unread, 0},
		{"p=40.0", "unread", upstream.Unread, 0},
		{"p=0.0", "unread", 0, 0},
		{"unread", "unread", 0, 0},
		{"unread", "p=0.0", 0, 0},
		{"read", "p=97.0", upstream.Progress, 0.97},
		{"x", "garbage", 0, 0},
	} {
		g, ok := Translator{}.Gesture(tc.prev, tc.cur)
		if ok != (tc.kind != 0) || g.Kind != tc.kind || math.Abs(g.Fraction-tc.fraction) > 1e-9 {
			t.Errorf("%q→%q: %+v %v, want kind %v fraction %v", tc.prev, tc.cur, g, ok, tc.kind, tc.fraction)
		}
	}
}

func TestTranslator_Target(t *testing.T) {
	for _, tc := range []struct {
		status   reading.Status
		fraction float64
		want     upstream.Raw
	}{
		{reading.Read, 1, "read"},
		{reading.Unread, 0, "unread"},
		{reading.Reading, 0.333, "p=33.3"},
		{reading.Reading, 0.99, "p=97.0"},
		{reading.Reading, 0, "p=0.0"},
	} {
		if got := (Translator{}).Target(tc.status, tc.fraction); got != tc.want {
			t.Errorf("%v %v: %q, want %q", tc.status, tc.fraction, got, tc.want)
		}
	}
}
