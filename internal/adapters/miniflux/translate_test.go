package miniflux

import (
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

func TestTranslator_Gestures(t *testing.T) {
	for _, tc := range []struct {
		prev, cur upstream.Raw
		want      upstream.GestureKind // 0: none
	}{
		{"", "unread", 0},
		{"", "read", upstream.Read},
		{"unread", "read", upstream.Read},
		{"read", "unread", upstream.Unread},
		{"read", "read", 0},
		{"unread", "removed", 0},
	} {
		g, ok := Translator{}.Gesture(tc.prev, tc.cur)
		if ok != (tc.want != 0) || g.Kind != tc.want {
			t.Errorf("%q→%q: %+v, %v", tc.prev, tc.cur, g, ok)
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
		{reading.Reading, 0.5, "unread"},
		{reading.Unread, 0, "unread"},
	} {
		if got := (Translator{}).Target(tc.status, tc.fraction); got != tc.want {
			t.Errorf("%v: %q", tc.status, got)
		}
	}
}
