// Package readeck talks to Readeck and translates its vocabulary for the domain.
package readeck

import (
	"fmt"
	"math"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// EncodeRaw encodes what Readeck stores: is_archived and read_progress (0-100).
func EncodeRaw(archived bool, progress int) upstream.Raw {
	a := 0
	if archived {
		a = 1
	}
	return upstream.Raw(fmt.Sprintf("a=%d;p=%d", a, progress))
}

func decodeRaw(r upstream.Raw) (archived bool, progress int, ok bool) {
	var a int
	if _, err := fmt.Sscanf(string(r), "a=%d;p=%d", &a, &progress); err != nil || EncodeRaw(a == 1, progress) != r {
		return false, 0, false
	}
	return a == 1, progress, true
}

// Translator implements upstream.Translator with Readeck's rules: only archiving
// means read; unarchiving or read_progress 100→0 means unread; 1–99→0 is ignored;
// progress only moves forward.
type Translator struct{}

func (Translator) Gesture(prev, cur upstream.Raw) (upstream.Gesture, bool) {
	archived, progress, ok := decodeRaw(cur)
	if !ok {
		return upstream.Gesture{}, false
	}
	var cArchived bool
	var cProgress int
	if prev != "" {
		if cArchived, cProgress, ok = decodeRaw(prev); !ok {
			return upstream.Gesture{}, false
		}
	}
	switch {
	case !cArchived && archived:
		return upstream.Gesture{Kind: upstream.Read}, true
	case cArchived && !archived,
		!archived && cProgress == 100 && progress == 0:
		return upstream.Gesture{Kind: upstream.Unread}, true
	case progress > cProgress:
		return upstream.Gesture{Kind: upstream.Progress, Fraction: float64(progress) / 100}, true
	}
	return upstream.Gesture{}, false
}

func (Translator) Target(status reading.Status, fraction float64) upstream.Raw {
	switch status {
	case reading.Read:
		return EncodeRaw(true, 100)
	case reading.Reading:
		p := int(math.Round(fraction * 100))
		return EncodeRaw(false, min(max(p, 1), 99))
	}
	return EncodeRaw(false, 0)
}

// PatchFields holds the fields to send in a PATCH; nil fields are left out.
type PatchFields struct {
	Progress   *int
	Archived   *bool
	ReadAnchor *string
}

// Patch returns the fields of target that differ from confirmed, plus an empty
// read_anchor. An unknown confirmed value sends every field.
func Patch(confirmed, target upstream.Raw) PatchFields {
	tArchived, tProgress, _ := decodeRaw(target)
	cArchived, cProgress, ok := decodeRaw(confirmed)
	anchor := ""
	p := PatchFields{ReadAnchor: &anchor}
	if !ok || tProgress != cProgress {
		p.Progress = &tProgress
	}
	if !ok || tArchived != cArchived {
		p.Archived = &tArchived
	}
	return p
}
