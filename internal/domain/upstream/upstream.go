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
	// Gestures returns at most one status gesture (Read or Unread) and at most
	// one Progress for a change from prev to cur; prev == "" is first sight.
	Gestures(prev, cur Raw) []Gesture
	// Target returns the raw value the source should hold for a reading state.
	Target(status reading.Status, fraction float64) Raw
}

// FirstSight derives the state of a record seen for the first time, with no push:
// it applies source updates to a fresh state.
func FirstSight(raw Raw, file reading.FileVersion, tr Translator, source string) (reading.State, Echo) {
	s := reading.NewState(file)
	e, us := Inbound(Echo{}, raw, s, file, tr, source)
	for _, u := range us {
		u.BaseRev = s.PositionRev()
		u.Cycle = reading.CycleRef{Number: s.Cycle()}
		s, _, _ = reading.Apply(s, nil, u)
	}
	return s, e
}

// Inbound turns a source record into updates for s and the new echo. source is
// the ID of the source writer.
func Inbound(e Echo, raw Raw, s reading.State, file reading.FileVersion, tr Translator, source string) (Echo, []reading.Update) {
	if e.Pending != nil && raw == *e.Pending {
		return Echo{Confirmed: raw}, nil
	}
	prev := e.Confirmed
	if raw == prev {
		return e, nil
	}
	// The source holds neither Confirmed nor Pending: a Pending still around did not land.
	var us []reading.Update
	var status, progress bool
	for _, g := range tr.Gestures(prev, raw) {
		u := reading.Update{
			Writer:  reading.Writer{Kind: reading.Source, ID: source},
			Cycle:   reading.CycleRef{Number: s.Cycle()},
			BaseRev: s.PositionRev(),
		}
		switch {
		case (g.Kind == Read || g.Kind == Unread) && !status:
			status = true
			u.Kind = reading.MarkRead
			if g.Kind == Unread {
				u.Kind = reading.MarkUnread
			}
		case g.Kind == Progress && !progress:
			p, err := reading.NewPosition(1, file, 0, g.Fraction, true)
			if err != nil {
				continue
			}
			progress = true
			u.Kind, u.Position = reading.SetPosition, p
		default:
			continue
		}
		us = append(us, u)
	}
	return Echo{Confirmed: raw}, us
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
