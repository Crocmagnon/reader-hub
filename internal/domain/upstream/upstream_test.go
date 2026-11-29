package upstream

import (
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const f = reading.FileVersion("f")

// fakeTranslator returns fixed gestures and target, and records the raws it was asked about.
type fakeTranslator struct {
	gestures  []Gesture
	target    Raw
	prev, cur Raw
	calls     int
}

func (t *fakeTranslator) Gestures(prev, cur Raw) []Gesture {
	t.prev, t.cur = prev, cur
	t.calls++
	return t.gestures
}

func (t *fakeTranslator) Target(reading.Status, float64) Raw { return t.target }

func TestFirstSight(t *testing.T) {
	tr := &fakeTranslator{gestures: []Gesture{{Kind: Read}}}
	s, e := FirstSight("r", f, tr, "src")
	if s.Status() != reading.Read || e.Confirmed != "r" || e.Pending != nil {
		t.Fatalf("read: %v %+v", s.Status(), e)
	}
	if tr.prev != "" || tr.cur != "r" {
		t.Fatalf("first sight must ask with an empty prev: %q %q", tr.prev, tr.cur)
	}
	s, _ = FirstSight("r", f, &fakeTranslator{gestures: []Gesture{{Kind: Progress, Fraction: 0.45}}}, "src")
	if s.Status() != reading.Reading || s.Position().Fraction() != 0.45 || !s.Position().Approximate() ||
		s.Position().Spine() != 0 || s.PositionWriter() != (reading.Writer{Kind: reading.Source, ID: "src"}) {
		t.Fatalf("reading: %v %+v", s.Status(), s.Position())
	}
	s, _ = FirstSight("r", f, &fakeTranslator{}, "src")
	if s.Status() != reading.Unread || s.Cycle() != 1 {
		t.Fatalf("unread: %v", s.Status())
	}
}

func TestFirstSight_PushesNothing(t *testing.T) {
	s, e := FirstSight("r", f, &fakeTranslator{gestures: []Gesture{{Kind: Read}}}, "src")
	if _, e2, needed := Outbound(e, s, &fakeTranslator{target: "r"}); needed || e2.Pending != nil {
		t.Fatalf("%+v", e2)
	}
}

func TestInbound_SourceUpdateShape(t *testing.T) {
	s, e := FirstSight("old", f, &fakeTranslator{gestures: []Gesture{{Kind: Progress, Fraction: 0.3}}}, "src")
	tr := &fakeTranslator{gestures: []Gesture{{Kind: Read}}}
	e2, us := Inbound(e, "new", s, f, tr, "src")
	if tr.prev != "old" || tr.cur != "new" {
		t.Fatalf("asked %q %q", tr.prev, tr.cur)
	}
	if len(us) != 1 || us[0].Kind != reading.MarkRead || us[0].Writer != (reading.Writer{Kind: reading.Source, ID: "src"}) {
		t.Fatalf("%+v", us)
	}
	if us[0].Cycle.Number != 1 || us[0].BaseRev != s.PositionRev() || us[0].ID != "" || us[0].NewCycleToken != "" {
		t.Fatalf("%+v", us[0])
	}
	if e2.Confirmed != "new" || e2.Pending != nil {
		t.Fatalf("%+v", e2)
	}
}

func TestInbound_ProgressGesture(t *testing.T) {
	_, us := Inbound(Echo{Confirmed: "a"}, "b", reading.NewState(f), f,
		&fakeTranslator{gestures: []Gesture{{Kind: Progress, Fraction: 1}}}, "src")
	if len(us) != 1 || us[0].Kind != reading.SetPosition || us[0].Position.Fraction() != 1 ||
		!us[0].Position.Approximate() || us[0].Position.File() != f {
		t.Fatalf("%+v", us)
	}
}

func TestInbound_SameAsConfirmedDoesNothing(t *testing.T) {
	tr := &fakeTranslator{gestures: []Gesture{{Kind: Read}}}
	e := Echo{Confirmed: "a"}
	e2, us := Inbound(e, "a", reading.NewState(f), f, tr, "src")
	if len(us) != 0 || e2 != e || tr.calls != 0 {
		t.Fatalf("%+v %+v %d", us, e2, tr.calls)
	}
}

func TestInbound_AtMostOneStatusUpdate(t *testing.T) {
	tr := &fakeTranslator{gestures: []Gesture{
		{Kind: Unread}, {Kind: Read}, {Kind: Progress, Fraction: 0.5}, {Kind: Progress, Fraction: 0.7}, {},
	}}
	_, us := Inbound(Echo{Confirmed: "a"}, "b", reading.NewState(f), f, tr, "src")
	if len(us) != 2 || us[0].Kind != reading.MarkUnread || us[1].Kind != reading.SetPosition || us[1].Position.Fraction() != 0.5 {
		t.Fatalf("%+v", us)
	}
}

func TestInbound_InvalidFractionIgnored(t *testing.T) {
	_, us := Inbound(Echo{Confirmed: "a"}, "b", reading.NewState(f), f,
		&fakeTranslator{gestures: []Gesture{{Kind: Progress, Fraction: 1.5}}}, "src")
	if len(us) != 0 {
		t.Fatalf("%+v", us)
	}
}

func TestInbound_EchoOfPendingPromoted(t *testing.T) {
	r := Raw("pushed")
	tr := &fakeTranslator{gestures: []Gesture{{Kind: Read}}}
	e2, us := Inbound(Echo{Confirmed: "old", Pending: &r}, r, reading.NewState(f), f, tr, "src")
	if len(us) != 0 || e2.Confirmed != r || e2.Pending != nil || tr.calls != 0 {
		t.Fatalf("%+v %+v", us, e2)
	}
}

func TestInbound_FailedPushKeepsState(t *testing.T) {
	p := Raw("pushed")
	e2, us := Inbound(Echo{Confirmed: "c", Pending: &p}, "c", reading.NewState(f), f,
		&fakeTranslator{gestures: []Gesture{{Kind: Read}}}, "src")
	if len(us) != 0 || e2.Confirmed != "c" || e2.Pending == nil || *e2.Pending != p {
		t.Fatalf("%+v %+v", us, e2)
	}
}

func TestInbound_DifferentRawClearsPending(t *testing.T) {
	p := Raw("pushed")
	tr := &fakeTranslator{}
	e2, _ := Inbound(Echo{Confirmed: "c", Pending: &p}, "other", reading.NewState(f), f, tr, "src")
	if e2.Pending != nil || e2.Confirmed != "other" || tr.prev != "c" {
		t.Fatalf("%+v %q", e2, tr.prev)
	}
}

func TestOutbound(t *testing.T) {
	target, e2, needed := Outbound(Echo{Confirmed: "c"}, reading.NewState(f), &fakeTranslator{target: "t"})
	if !needed || target != "t" || e2.Confirmed != "c" || e2.Pending == nil || *e2.Pending != "t" {
		t.Fatalf("%q %+v", target, e2)
	}
	if a := Acknowledge(e2); a.Pending != nil || a.Confirmed != "t" {
		t.Fatalf("%+v", a)
	}
	if a := Acknowledge(Echo{Confirmed: "c"}); a.Pending != nil || a.Confirmed != "c" {
		t.Fatalf("%+v", a)
	}
}

func TestOutbound_NoopWhenConfirmedMatches(t *testing.T) {
	_, e2, needed := Outbound(Echo{Confirmed: "t"}, reading.NewState(f), &fakeTranslator{target: "t"})
	if needed || e2.Pending != nil {
		t.Fatalf("%+v", e2)
	}
}

func TestOutbound_NoopClearsStalePending(t *testing.T) {
	e := Echo{Confirmed: "read"}
	// device marks unread, push fails: Pending stays
	_, e, needed := Outbound(e, reading.NewState(f), &fakeTranslator{target: "unread"})
	if !needed || e.Pending == nil {
		t.Fatalf("%+v", e)
	}
	// marked read again before the retry: no push, Pending cleared
	_, e, needed = Outbound(e, reading.NewState(f), &fakeTranslator{target: "read"})
	if needed || e.Pending != nil {
		t.Fatalf("%+v", e)
	}
	// the user then sets the source to what we had pushed: a real gesture, not an echo
	tr := &fakeTranslator{gestures: []Gesture{{Kind: Unread}}}
	_, us := Inbound(e, "unread", reading.NewState(f), f, tr, "src")
	if len(us) != 1 || us[0].Kind != reading.MarkUnread {
		t.Fatalf("%+v", us)
	}
}
