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
	Target(status reading.Status, fraction float64) Raw
}

// FirstSight derives the state of a record seen for the first time, with no push:
// it applies the source's update to a fresh state.
func FirstSight(raw Raw, file reading.FileVersion, tr Translator, source string) (reading.State, Echo) {
	s := reading.NewState(file)
	e, u, ok := Inbound(Echo{}, raw, s, file, tr, source)
	if ok {
		s, _, _ = reading.Apply(s, nil, u)
	}
	return s, e
}

// Inbound turns a source record into the new echo and, if it holds a gesture,
// an update for s. source is the ID of the source writer.
func Inbound(e Echo, raw Raw, s reading.State, file reading.FileVersion, tr Translator, source string) (Echo, reading.Update, bool) {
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
		p, err := reading.NewPosition(1, file, 0, g.Fraction, true)
		if err != nil {
			return e, reading.Update{}, false
		}
		u.Kind, u.Position = reading.SetPosition, p
	default:
		return e, reading.Update{}, false
	}
	return e, u, true
}

// Outbound computes the raw value to push for s. needed is false when the source
// already holds it.
func Outbound(e Echo, s reading.State, tr Translator) (target Raw, e2 Echo, needed bool) {
	t := tr.Target(s.Status(), s.Position().Fraction())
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
