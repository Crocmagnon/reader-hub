package readeck

import (
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

const f = reading.FileVersion("f")

var tr = Translator{}

func apply(t *testing.T, s reading.State, u reading.Update) reading.State {
	t.Helper()
	s, _, o := reading.Apply(s, nil, u)
	if o != reading.Applied {
		t.Fatalf("update %v: outcome %v", u.Kind, o)
	}
	return s
}

func firstSight(archived bool, progress int) (reading.State, upstream.Echo) {
	return upstream.FirstSight(EncodeRaw(archived, progress), reading.Spine{File: f}, tr, "readeck")
}

func inbound(e upstream.Echo, archived bool, progress int, s reading.State) (upstream.Echo, reading.Update, bool) {
	return upstream.Inbound(e, EncodeRaw(archived, progress), s, reading.Spine{File: f}, tr, "readeck")
}

func TestRaw_RoundTrip(t *testing.T) {
	for _, c := range []struct {
		a bool
		p int
	}{{false, 0}, {true, 100}, {false, 45}} {
		r := EncodeRaw(c.a, c.p)
		a, p, ok := decodeRaw(r)
		if !ok || a != c.a || p != c.p {
			t.Fatalf("%q: %v %d %v", r, a, p, ok)
		}
	}
	if EncodeRaw(true, 100) != "a=1;p=100" {
		t.Fatal(EncodeRaw(true, 100))
	}
	for _, r := range []upstream.Raw{"", "x", "a=2;p=1", "a=1;p=100;", "a=1;p=x"} {
		if _, _, ok := decodeRaw(r); ok {
			t.Fatalf("%q decoded", r)
		}
	}
}

func TestGestures_UndecodableGivesNone(t *testing.T) {
	for _, c := range [][2]upstream.Raw{{"x", "a=1;p=100"}, {"a=0;p=0", "x"}, {"", "x"}} {
		if g, ok := tr.Gesture(c[0], c[1]); ok {
			t.Fatalf("%q: %+v", c, g)
		}
	}
}

func TestFirstSight(t *testing.T) {
	s, e := firstSight(true, 0)
	if s.Status() != reading.Read || e.Confirmed != EncodeRaw(true, 0) || e.Pending != nil {
		t.Fatalf("archived: %v %+v", s.Status(), e)
	}
	s, _ = firstSight(false, 45)
	if s.Status() != reading.Reading || s.Position().Fraction() != 0.45 || !s.Position().Approximate() || s.Position().Spine() != 0 {
		t.Fatalf("reading: %v %+v", s.Status(), s.Position())
	}
	s, _ = firstSight(false, 0)
	if s.Status() != reading.Unread || s.Cycle() != 1 {
		t.Fatalf("unread: %v", s.Status())
	}
}

func TestInbound_ArchiveMeansRead(t *testing.T) {
	s, e := firstSight(false, 30)
	e2, u, ok := inbound(e, true, 100, s)
	if !ok || u.Kind != reading.MarkRead || u.Writer != (reading.Writer{Kind: reading.Source, ID: "readeck"}) {
		t.Fatalf("%+v", u)
	}
	if u.Cycle.Number != 1 || u.BaseRev != s.PositionRev() || u.ID != "" {
		t.Fatalf("%+v", u)
	}
	if e2.Confirmed != EncodeRaw(true, 100) {
		t.Fatalf("%+v", e2)
	}
	if apply(t, s, u).Status() != reading.Read {
		t.Fatal("not read")
	}
}

func TestInbound_UnarchiveMeansUnread(t *testing.T) {
	s, e := firstSight(true, 100)
	_, u, ok := inbound(e, false, 100, s)
	if !ok || u.Kind != reading.MarkUnread {
		t.Fatalf("%+v", u)
	}
	s2 := apply(t, s, u)
	if s2.Status() != reading.Unread || s2.Cycle() != 2 {
		t.Fatalf("%v %d", s2.Status(), s2.Cycle())
	}
}

func TestInbound_MarkAsUnreadButton(t *testing.T) {
	s, e := firstSight(false, 100)
	_, u, ok := inbound(e, false, 0, s)
	if !ok || u.Kind != reading.MarkUnread {
		t.Fatalf("%+v", u)
	}
}

func TestInbound_UnarchiveAndResetGivesOneUnread(t *testing.T) {
	s, e := firstSight(true, 100)
	_, u, ok := inbound(e, false, 0, s)
	if !ok || u.Kind != reading.MarkUnread {
		t.Fatalf("%+v", u)
	}
}

func TestInbound_ScrollBackToTopIgnored(t *testing.T) {
	s, e := firstSight(false, 45)
	e2, u, ok := inbound(e, false, 0, s)
	if ok || e2.Confirmed != EncodeRaw(false, 0) {
		t.Fatalf("%+v %+v", u, e2)
	}
}

func TestInbound_Reaching100IsOnlyProgress(t *testing.T) {
	s, e := firstSight(false, 60)
	_, u, ok := inbound(e, false, 100, s)
	if !ok || u.Kind != reading.SetPosition || u.Position.Fraction() != 1 || !u.Position.Approximate() {
		t.Fatalf("%+v", u)
	}
	if s2 := apply(t, s, u); s2.Status() != reading.Reading {
		t.Fatalf("%v", s2.Status())
	}
}

func TestInbound_ProgressBackwardsIgnored(t *testing.T) {
	if g, ok := tr.Gesture(EncodeRaw(false, 60), EncodeRaw(false, 40)); ok {
		t.Fatalf("%+v", g)
	}
}

func TestTarget_Clamp(t *testing.T) {
	for fr, want := range map[float64]int{0.996: 99, 0.001: 1} {
		if got := tr.Target(reading.Reading, fr); got != EncodeRaw(false, want) {
			t.Fatalf("%v: %q", fr, got)
		}
	}
}

func TestTarget_ReadAndUnread(t *testing.T) {
	if got := tr.Target(reading.Read, 0.3); got != EncodeRaw(true, 100) {
		t.Fatal(got)
	}
	if got := tr.Target(reading.Unread, 0.3); got != EncodeRaw(false, 0) {
		t.Fatal(got)
	}
}

func TestPatch_OnlyChangedFields(t *testing.T) {
	p := Patch(EncodeRaw(false, 40), tr.Target(reading.Reading, 0.5))
	if p.Progress == nil || *p.Progress != 50 || p.Archived != nil || p.ReadAnchor == nil || *p.ReadAnchor != "" {
		t.Fatalf("%+v", p)
	}
	p = Patch(EncodeRaw(false, 100), EncodeRaw(true, 100))
	if p.Progress != nil || p.Archived == nil || !*p.Archived || p.ReadAnchor == nil {
		t.Fatalf("%+v", p)
	}
}

func TestPatch_UnknownConfirmedSendsAll(t *testing.T) {
	p := Patch("", EncodeRaw(false, 0))
	if p.Progress == nil || *p.Progress != 0 || p.Archived == nil || *p.Archived || p.ReadAnchor == nil {
		t.Fatalf("%+v", p)
	}
}
