package miniflux

import (
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// Translator implements upstream.Translator with Miniflux's rules. Raw is the
// entry status; read and unread are both explicit gestures, first sight included.
type Translator struct{}

func (Translator) Gesture(prev, cur upstream.Raw) (upstream.Gesture, bool) {
	switch {
	case cur == "read" && prev != "read":
		return upstream.Gesture{Kind: upstream.Read}, true
	case cur == "unread" && prev == "read":
		return upstream.Gesture{Kind: upstream.Unread}, true
	}
	return upstream.Gesture{}, false
}

// Target maps read to "read"; Miniflux has no progress, so reading is "unread".
func (Translator) Target(status reading.Status, _ float64) upstream.Raw {
	if status == reading.Read {
		return "read"
	}
	return "unread"
}
