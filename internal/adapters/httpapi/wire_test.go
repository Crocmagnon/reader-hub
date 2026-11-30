package httpapi

import (
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
)

func TestWire_StatusFilter(t *testing.T) {
	for st, want := range map[hub.StatusFilter]string{
		hub.AllStatuses: "any", hub.NotRead: "not_read", hub.Reading: "reading", hub.Unread | hub.Read: "unread,read",
	} {
		m := toManifest(hub.Manifest{Libraries: []hub.Library{{ID: "l", Status: st}}})
		if got := m.Libraries[0].Status; got != want {
			t.Errorf("status %d: got %q, want %q", st, got, want)
		}
	}
}
