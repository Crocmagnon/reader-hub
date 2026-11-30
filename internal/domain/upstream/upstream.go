// Package upstream holds the source-neutral mechanics that keep a source's
// records and reading state in step: echoes of our own pushes, first sight
// without push, and turning a source's gestures into updates. A Translator,
// provided by the source adapter, speaks the source's own vocabulary.
package upstream

import "github.com/Crocmagnon/reader-hub/internal/domain/reading"

// Raw is the canonical encoding of a source record's reading-relevant values,
// produced by the source adapter and compared by equality only. "" means never seen.
type Raw string

// Echo tracks the last raw value known to be in the source and the one we pushed
// but have not seen come back, so our own pushes are not read as source gestures.
type Echo struct {
	Confirmed Raw
	Pending   *Raw
}

// Equal compares every field; a field added to Echo must be compared here.
func (e Echo) Equal(o Echo) bool {
	if e.Pending == nil || o.Pending == nil {
		return e.Confirmed == o.Confirmed && e.Pending == o.Pending
	}
	return e.Confirmed == o.Confirmed && *e.Pending == *o.Pending
}

// GestureKind is what a change in a source record means; the zero value is invalid.
type GestureKind int

const (
	Read GestureKind = iota + 1
	Unread
	Progress
)

// Gesture is a reader action seen in the source. Fraction is set for Progress.
type Gesture struct {
	Kind     GestureKind
	Fraction float64
}

// Translator maps a source's raw values to gestures and back.
type Translator interface {
	// Gesture returns what a change from prev to cur means, if anything;
	// prev == "" is first sight.
	Gesture(prev, cur Raw) (Gesture, bool)
	// Target returns the raw value the source should hold for a reading state.
	// fraction is the overall percentage (0 to 1), as is a Progress gesture's.
	Target(status reading.Status, fraction float64) Raw
}

// FirstSight derives the state of a record seen for the first time, with no push:
// it applies the source's update to a fresh state of sp's file.
func FirstSight(raw Raw, sp reading.Spine, tr Translator, source string) (reading.State, Echo) {
	s := reading.NewState(sp.File)
	e, u, ok := Inbound(Echo{}, raw, s, sp, tr, source)
	if ok {
		s, _, _ = reading.Apply(s, nil, u)
	}
	return s, e
}

// Inbound turns a source record into the new echo and, if it holds a gesture,
// an update for s. source is the ID of the source writer; sp is the spine of
// the document's file, through which a progress percentage becomes a position.
func Inbound(e Echo, raw Raw, s reading.State, sp reading.Spine, tr Translator, source string) (Echo, reading.Update, bool) {
	if e.Pending != nil && raw == *e.Pending {
		return Echo{Confirmed: raw}, reading.Update{}, false
	}
	prev := e.Confirmed
	if raw == prev {
		return e, reading.Update{}, false
	}
	// The source holds neither Confirmed nor Pending: a Pending still around did not land.
	e = Echo{Confirmed: raw}
	g, ok := tr.Gesture(prev, raw)
	if !ok {
		return e, reading.Update{}, false
	}
	u := reading.Update{
		Writer:  reading.Writer{Kind: reading.Source, ID: source},
		Cycle:   reading.CycleRef{Number: s.Cycle()},
		BaseRev: s.PositionRev(),
	}
	switch g.Kind {
	case Read:
		u.Kind = reading.MarkRead
	case Unread:
		u.Kind = reading.MarkUnread
	case Progress:
		// Validated first: At would clamp an out-of-range or NaN fraction.
		if _, err := reading.NewPosition(1, sp.File, 0, g.Fraction, true); err != nil {
			return e, reading.Update{}, false
		}
		u.Kind, u.Position = reading.SetPosition, sp.At(g.Fraction)
	default:
		return e, reading.Update{}, false
	}
	return e, u, true
}

// Outbound computes the raw value to push for s. needed is false when the source
// already holds it. sp is the spine of the document's file.
func Outbound(e Echo, s reading.State, sp reading.Spine, tr Translator) (target Raw, e2 Echo, needed bool) {
	t := tr.Target(s.Status(), sp.Percent(s.Position()))
	if t == e.Confirmed {
		return "", Echo{Confirmed: e.Confirmed}, false // a stale Pending would swallow a real gesture
	}
	return t, Echo{Confirmed: e.Confirmed, Pending: &t}, true
}

// Acknowledge records a successful push.
func Acknowledge(e Echo) Echo {
	if e.Pending != nil {
		e.Confirmed = *e.Pending
	}
	e.Pending = nil
	return e
}
