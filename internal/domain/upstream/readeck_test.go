package upstream

import (
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const f = reading.FileVersion("f")

func apply(t *testing.T, s reading.State, us []reading.Update) reading.State {
	t.Helper()
	for _, u := range us {
		var o reading.Outcome
		s, _, o = reading.Apply(s, nil, u)
		if o != reading.Applied {
			t.Fatalf("update %v: outcome %v", u.Kind, o)
		}
	}
	return s
}

func inbound(e Echo, raw ReadeckRaw, s reading.State) (Echo, []reading.Update) {
	return Inbound(e, raw, s, f)
}

func TestFirstSight(t *testing.T) {
	s, e := FirstSight(ReadeckRaw{Archived: true}, f)
	if s.Status() != reading.Read || e.Confirmed != (ReadeckRaw{Archived: true}) || e.Pending != nil {
		t.Fatalf("archived: %v %+v", s.Status(), e)
	}
	s, _ = FirstSight(ReadeckRaw{Progress: 45}, f)
	if s.Status() != reading.Reading || s.Position().Fraction() != 0.45 || !s.Position().Approximate() || s.Position().Spine() != 0 {
		t.Fatalf("reading: %v %+v", s.Status(), s.Position())
	}
	s, _ = FirstSight(ReadeckRaw{}, f)
	if s.Status() != reading.Unread || s.Cycle() != 1 {
		t.Fatalf("unread: %v", s.Status())
	}
}

func TestInbound_ArchiveMeansRead(t *testing.T) {
	s, e := FirstSight(ReadeckRaw{Progress: 30}, f)
	e2, us := inbound(e, ReadeckRaw{Archived: true, Progress: 100}, s)
	if len(us) != 1 || us[0].Kind != reading.MarkRead || us[0].Writer != (reading.Writer{Kind: reading.Source, ID: "readeck"}) {
		t.Fatalf("%+v", us)
	}
	if us[0].Cycle.Number != 1 || us[0].BaseRev != s.PositionRev() || us[0].ID != "" {
		t.Fatalf("%+v", us[0])
	}
	if e2.Confirmed != (ReadeckRaw{Archived: true, Progress: 100}) {
		t.Fatalf("%+v", e2)
	}
	if apply(t, s, us).Status() != reading.Read {
		t.Fatal("not read")
	}
}

func TestInbound_UnarchiveMeansUnread(t *testing.T) {
	s, e := FirstSight(ReadeckRaw{Archived: true, Progress: 100}, f)
	_, us := inbound(e, ReadeckRaw{Progress: 100}, s)
	if len(us) != 1 || us[0].Kind != reading.MarkUnread {
		t.Fatalf("%+v", us)
	}
	s2 := apply(t, s, us)
	if s2.Status() != reading.Unread || s2.Cycle() != 2 {
		t.Fatalf("%v %d", s2.Status(), s2.Cycle())
	}
}

func TestInbound_MarkAsUnreadButton(t *testing.T) {
	s, e := FirstSight(ReadeckRaw{Progress: 100}, f)
	_, us := inbound(e, ReadeckRaw{}, s)
	if len(us) != 1 || us[0].Kind != reading.MarkUnread {
		t.Fatalf("%+v", us)
	}
}

func TestInbound_UnarchiveAndResetGivesOneUnread(t *testing.T) {
	s, e := FirstSight(ReadeckRaw{Archived: true, Progress: 100}, f)
	_, us := inbound(e, ReadeckRaw{}, s)
	if len(us) != 1 || us[0].Kind != reading.MarkUnread {
		t.Fatalf("%+v", us)
	}
}

func TestInbound_ScrollBackToTopIgnored(t *testing.T) {
	s, e := FirstSight(ReadeckRaw{Progress: 45}, f)
	e2, us := inbound(e, ReadeckRaw{}, s)
	if len(us) != 0 || e2.Confirmed != (ReadeckRaw{}) {
		t.Fatalf("%+v %+v", us, e2)
	}
}

func TestInbound_Reaching100IsOnlyProgress(t *testing.T) {
	s, e := FirstSight(ReadeckRaw{Progress: 60}, f)
	_, us := inbound(e, ReadeckRaw{Progress: 100}, s)
	if len(us) != 1 || us[0].Kind != reading.SetPosition || us[0].Position.Fraction() != 1 || !us[0].Position.Approximate() {
		t.Fatalf("%+v", us)
	}
	if s2 := apply(t, s, us); s2.Status() != reading.Reading {
		t.Fatalf("%v", s2.Status())
	}
}

func TestInbound_EchoOfPendingPromoted(t *testing.T) {
	s := reading.NewState(f)
	r := ReadeckRaw{Archived: true, Progress: 100}
	e2, us := inbound(Echo{Confirmed: ReadeckRaw{Progress: 10}, Pending: &r}, r, s)
	if len(us) != 0 || e2.Confirmed != r || e2.Pending != nil {
		t.Fatalf("%+v %+v", us, e2)
	}
}

func TestReadeckRules_FailedPushKeepsState(t *testing.T) {
	s, _ := FirstSight(ReadeckRaw{Archived: true, Progress: 100}, f)
	p := ReadeckRaw{}
	c := ReadeckRaw{Archived: true, Progress: 100}
	e2, us := inbound(Echo{Confirmed: c, Pending: &p}, c, s)
	if len(us) != 0 || e2.Pending == nil || *e2.Pending != p {
		t.Fatalf("%+v %+v", us, e2)
	}
}

func readingAt(t *testing.T, fr float64) reading.State {
	t.Helper()
	p, err := reading.NewPosition(1, f, 0, fr, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _, _ := reading.Apply(reading.NewState(f), nil, reading.Update{
		Writer: reading.Writer{Kind: reading.Source, ID: "x"}, Cycle: reading.CycleRef{Number: 1},
		Kind: reading.SetPosition, Position: p,
	})
	return s
}

func TestOutbound_Clamp(t *testing.T) {
	for fr, want := range map[float64]int{0.996: 99, 0.001: 1} {
		patch, e2, needed := Outbound(Echo{}, readingAt(t, fr))
		if !needed || patch.Progress == nil || *patch.Progress != want || e2.Pending == nil || e2.Pending.Progress != want {
			t.Fatalf("%v: %+v %+v", fr, patch, e2)
		}
	}
}

func TestOutbound_OnlyChangedFields(t *testing.T) {
	patch, _, needed := Outbound(Echo{Confirmed: ReadeckRaw{Progress: 40}}, readingAt(t, 0.5))
	if !needed || patch.Progress == nil || *patch.Progress != 50 || patch.Archived != nil ||
		patch.ReadAnchor == nil || *patch.ReadAnchor != "" {
		t.Fatalf("%+v", patch)
	}
}

func TestOutbound_NoopWhenConfirmedMatches(t *testing.T) {
	e := Echo{Confirmed: ReadeckRaw{Progress: 50}}
	_, e2, needed := Outbound(e, readingAt(t, 0.5))
	if needed || e2.Pending != nil {
		t.Fatalf("%+v", e2)
	}
}

func TestOutbound_ReadAndUnread(t *testing.T) {
	s, _ := FirstSight(ReadeckRaw{Archived: true}, f)
	_, e2, needed := Outbound(Echo{}, s)
	if !needed || *e2.Pending != (ReadeckRaw{Archived: true, Progress: 100}) {
		t.Fatalf("%+v", e2)
	}
	_, e3, needed := Outbound(Echo{Confirmed: ReadeckRaw{Progress: 30}}, reading.NewState(f))
	if !needed || *e3.Pending != (ReadeckRaw{}) {
		t.Fatalf("%+v", e3)
	}
	if a := Acknowledge(e3); a.Pending != nil || a.Confirmed != (ReadeckRaw{}) {
		t.Fatalf("%+v", a)
	}
}

func TestOutbound_NoopClearsStalePending(t *testing.T) {
	read, _ := FirstSight(ReadeckRaw{Archived: true, Progress: 100}, f)
	e := Echo{Confirmed: ReadeckRaw{Archived: true, Progress: 100}}
	// device marks unread, push fails: Pending stays
	_, e, needed := Outbound(e, reading.NewState(f))
	if !needed || e.Pending == nil {
		t.Fatalf("%+v", e)
	}
	// marked read again before the retry: no push, Pending cleared
	_, e, needed = Outbound(e, read)
	if needed || e.Pending != nil {
		t.Fatalf("%+v", e)
	}
	// user unarchives and resets in Readeck: a real gesture
	_, us := inbound(e, ReadeckRaw{}, read)
	if len(us) != 1 || us[0].Kind != reading.MarkUnread {
		t.Fatalf("%+v", us)
	}
}

func TestInbound_DifferentRawClearsPending(t *testing.T) {
	p := ReadeckRaw{Archived: true, Progress: 100}
	e := Echo{Confirmed: ReadeckRaw{Progress: 10}, Pending: &p}
	e2, _ := inbound(e, ReadeckRaw{Progress: 20}, reading.NewState(f))
	if e2.Pending != nil || e2.Confirmed != (ReadeckRaw{Progress: 20}) {
		t.Fatalf("%+v", e2)
	}
}
