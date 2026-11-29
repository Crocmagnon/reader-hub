// Package upstream holds the rules that map a source's own vocabulary to reading
// state and back.
package upstream

import (
	"math"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// ReadeckRaw is what Readeck stores: is_archived and read_progress (0-100).
type ReadeckRaw struct {
	Archived bool
	Progress int
}

// Echo tracks the last raw value known to be in Readeck and the one we pushed
// but have not seen come back, so our own pushes are not read as Readeck gestures.
type Echo struct {
	Confirmed ReadeckRaw
	Pending   *ReadeckRaw
}

// ReadeckPatch holds the fields to send in a PATCH; nil fields are left out.
type ReadeckPatch struct {
	Progress   *int
	Archived   *bool
	ReadAnchor *string
}

var readeckWriter = reading.Writer{Kind: reading.Source, ID: "readeck"}

func sourceUpdate(kind reading.UpdateKind, s reading.State) reading.Update {
	return reading.Update{
		Writer:  readeckWriter,
		Cycle:   reading.CycleRef{Number: s.Cycle()},
		Kind:    kind,
		BaseRev: s.PositionRev(),
	}
}

func approxPosition(file reading.FileVersion, progress int) (reading.Position, error) {
	return reading.NewPosition(1, file, 0, float64(progress)/100, true)
}

// FirstSight derives the state of a bookmark seen for the first time, with no push:
// it applies source updates to a fresh state.
func FirstSight(raw ReadeckRaw, file reading.FileVersion) (reading.State, Echo) {
	s := reading.NewState(file)
	e := Echo{Confirmed: raw}
	switch {
	case raw.Archived:
		s, _, _ = reading.Apply(s, nil, sourceUpdate(reading.MarkRead, s))
	case raw.Progress > 0:
		if p, err := approxPosition(file, raw.Progress); err == nil {
			u := sourceUpdate(reading.SetPosition, s)
			u.Position = p
			s, _, _ = reading.Apply(s, nil, u)
		}
	}
	return s, e
}

// Inbound turns a Readeck record into updates for s (at most one) and the new echo.
func Inbound(e Echo, raw ReadeckRaw, s reading.State, file reading.FileVersion) (Echo, []reading.Update) {
	if e.Pending != nil && raw == *e.Pending {
		return Echo{Confirmed: raw}, nil
	}
	c := e.Confirmed
	if raw == c {
		return e, nil
	}
	// Readeck holds neither Confirmed nor Pending: a Pending still around did not land.
	e = Echo{Confirmed: raw}
	switch {
	case !c.Archived && raw.Archived:
		return e, []reading.Update{sourceUpdate(reading.MarkRead, s)}
	case c.Archived && !raw.Archived,
		!raw.Archived && c.Progress == 100 && raw.Progress == 0:
		return e, []reading.Update{sourceUpdate(reading.MarkUnread, s)}
	case raw.Progress > c.Progress:
		if p, err := approxPosition(file, raw.Progress); err == nil {
			u := sourceUpdate(reading.SetPosition, s)
			u.Position = p
			return e, []reading.Update{u}
		}
	}
	return e, nil
}

func target(s reading.State) ReadeckRaw {
	switch s.Status() {
	case reading.Read:
		return ReadeckRaw{Archived: true, Progress: 100}
	case reading.Reading:
		p := int(math.Round(s.Position().Fraction() * 100))
		return ReadeckRaw{Progress: min(max(p, 1), 99)}
	}
	return ReadeckRaw{}
}

// Outbound computes what to push to Readeck for s. needed is false when Readeck
// already holds the target.
func Outbound(e Echo, s reading.State) (patch ReadeckPatch, e2 Echo, needed bool) {
	t := target(s)
	if t == e.Confirmed {
		return patch, Echo{Confirmed: e.Confirmed}, false // a stale Pending would swallow a real gesture
	}
	if t.Progress != e.Confirmed.Progress {
		patch.Progress = &t.Progress
	}
	if t.Archived != e.Confirmed.Archived {
		patch.Archived = &t.Archived
	}
	anchor := ""
	patch.ReadAnchor = &anchor
	e.Pending = &t
	return patch, e, true
}

// Acknowledge records a successful push.
func Acknowledge(e Echo) Echo {
	if e.Pending != nil {
		e.Confirmed = *e.Pending
	}
	e.Pending = nil
	return e
}
