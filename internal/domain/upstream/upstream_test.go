package upstream

import (
	"math"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const f = reading.FileVersion("f")

// fakeTranslator returns a fixed gesture (none if its Kind is zero) and target,
// and records the raws it was asked about.
type fakeTranslator struct {
	gesture   Gesture
	target    Raw
	prev, cur Raw
	calls     int
	fraction  float64 // last asked of Target
}

func (t *fakeTranslator) Gesture(prev, cur Raw) (Gesture, bool) {
	t.prev, t.cur = prev, cur
	t.calls++
	return t.gesture, t.gesture.Kind != 0
}

func (t *fakeTranslator) Target(_ reading.Status, fraction float64) Raw {
	t.fraction = fraction
	return t.target
}

// spine has two documents of 100 and 300 code points.
var spine = reading.Spine{File: f, Docs: []reading.SpineDoc{{Hash: "a", TextLen: 100}, {Hash: "b", TextLen: 300}}}

func TestFirstSight(t *testing.T) {
	tr := &fakeTranslator{gesture: Gesture{Kind: Read}}
	s, e := FirstSight("r", reading.Spine{File: f}, tr, "src")
	if s.Status() != reading.Read || e.Confirmed != "r" || e.Pending != nil {
		t.Fatalf("read: %v %+v", s.Status(), e)
	}
	if tr.prev != "" || tr.cur != "r" {
		t.Fatalf("first sight must ask with an empty prev: %q %q", tr.prev, tr.cur)
	}
	s, _ = FirstSight("r", reading.Spine{File: f}, &fakeTranslator{gesture: Gesture{Kind: Progress, Fraction: 0.45}}, "src")
	if s.Status() != reading.Reading || s.Position().Fraction() != 0.45 || !s.Position().Approximate() ||
		s.Position().Spine() != 0 || s.PositionWriter() != (reading.Writer{Kind: reading.Source, ID: "src"}) {
		t.Fatalf("reading: %v %+v", s.Status(), s.Position())
	}
	s, _ = FirstSight("r", reading.Spine{File: f}, &fakeTranslator{}, "src")
	if s.Status() != reading.Unread || s.Cycle() != 1 {
		t.Fatalf("unread: %v", s.Status())
	}
}

func TestFirstSight_PushesNothing(t *testing.T) {
	s, e := FirstSight("r", reading.Spine{File: f}, &fakeTranslator{gesture: Gesture{Kind: Read}}, "src")
	if _, e2, needed := Outbound(e, s, reading.Spine{File: f}, &fakeTranslator{target: "r"}); needed || e2.Pending != nil {
		t.Fatalf("%+v", e2)
	}
}

func TestInbound_SourceUpdateShape(t *testing.T) {
	s, e := FirstSight("old", reading.Spine{File: f}, &fakeTranslator{gesture: Gesture{Kind: Progress, Fraction: 0.3}}, "src")
	tr := &fakeTranslator{gesture: Gesture{Kind: Read}}
	e2, u, ok := Inbound(e, "new", s, reading.Spine{File: f}, tr, "src")
	if tr.prev != "old" || tr.cur != "new" {
		t.Fatalf("asked %q %q", tr.prev, tr.cur)
	}
	if !ok || u.Kind != reading.MarkRead || u.Writer != (reading.Writer{Kind: reading.Source, ID: "src"}) {
		t.Fatalf("%+v", u)
	}
	if u.Cycle.Number != 1 || u.BaseRev != s.PositionRev() || u.ID != "" || u.NewCycleToken != "" {
		t.Fatalf("%+v", u)
	}
	if e2.Confirmed != "new" || e2.Pending != nil {
		t.Fatalf("%+v", e2)
	}
}

func TestInbound_ProgressGesture(t *testing.T) {
	_, u, ok := Inbound(Echo{Confirmed: "a"}, "b", reading.NewState(f), reading.Spine{File: f},
		&fakeTranslator{gesture: Gesture{Kind: Progress, Fraction: 1}}, "src")
	if !ok || u.Kind != reading.SetPosition || u.Position.Fraction() != 1 ||
		!u.Position.Approximate() || u.Position.File() != f {
		t.Fatalf("%+v", u)
	}
}

func TestInbound_SameAsConfirmedDoesNothing(t *testing.T) {
	tr := &fakeTranslator{gesture: Gesture{Kind: Read}}
	e := Echo{Confirmed: "a"}
	e2, u, ok := Inbound(e, "a", reading.NewState(f), reading.Spine{File: f}, tr, "src")
	if ok || e2 != e || tr.calls != 0 {
		t.Fatalf("%+v %+v %d", u, e2, tr.calls)
	}
}

func TestInbound_InvalidFractionIgnored(t *testing.T) {
	for _, fr := range []float64{1.5, -0.1, math.NaN()} {
		_, u, ok := Inbound(Echo{Confirmed: "a"}, "b", reading.NewState(f), spine,
			&fakeTranslator{gesture: Gesture{Kind: Progress, Fraction: fr}}, "src")
		if ok {
			t.Fatalf("%v: %+v", fr, u)
		}
	}
}

func TestInbound_ProgressThroughSpine(t *testing.T) {
	_, u, ok := Inbound(Echo{Confirmed: "a"}, "b", reading.NewState(f), spine,
		&fakeTranslator{gesture: Gesture{Kind: Progress, Fraction: 0.625}}, "src")
	p := u.Position
	if !ok || p.Spine() != 1 || p.Fraction() != 0.5 || !p.Approximate() || p.File() != f {
		t.Fatalf("%+v", p)
	}
}

func TestOutbound_TargetThroughSpine(t *testing.T) {
	p, err := reading.NewPosition(1, f, 1, 0.5, false)
	if err != nil {
		t.Fatal(err)
	}
	s, _, o := reading.Apply(reading.NewState(f), nil, reading.Update{
		ID: "u1", Writer: reading.Writer{Kind: reading.Device, ID: "d"}, Kind: reading.SetPosition, Position: p,
		Cycle: reading.CycleRef{Number: 1},
	})
	if o != reading.Applied {
		t.Fatalf("outcome %v", o)
	}
	tr := &fakeTranslator{target: "t"}
	Outbound(Echo{}, s, spine, tr)
	if tr.fraction != 0.625 {
		t.Fatalf("Target got %v", tr.fraction)
	}
}

func TestInbound_EchoOfPendingPromoted(t *testing.T) {
	r := Raw("pushed")
	tr := &fakeTranslator{gesture: Gesture{Kind: Read}}
	e2, u, ok := Inbound(Echo{Confirmed: "old", Pending: &r}, r, reading.NewState(f), reading.Spine{File: f}, tr, "src")
	if ok || e2.Confirmed != r || e2.Pending != nil || tr.calls != 0 {
		t.Fatalf("%+v %+v", u, e2)
	}
}

func TestInbound_FailedPushKeepsState(t *testing.T) {
	p := Raw("pushed")
	e2, u, ok := Inbound(Echo{Confirmed: "c", Pending: &p}, "c", reading.NewState(f), reading.Spine{File: f},
		&fakeTranslator{gesture: Gesture{Kind: Read}}, "src")
	if ok || e2.Confirmed != "c" || e2.Pending == nil || *e2.Pending != p {
		t.Fatalf("%+v %+v", u, e2)
	}
}

func TestInbound_DifferentRawClearsPending(t *testing.T) {
	p := Raw("pushed")
	tr := &fakeTranslator{}
	e2, _, _ := Inbound(Echo{Confirmed: "c", Pending: &p}, "other", reading.NewState(f), reading.Spine{File: f}, tr, "src")
	if e2.Pending != nil || e2.Confirmed != "other" || tr.prev != "c" {
		t.Fatalf("%+v %q", e2, tr.prev)
	}
}

func TestOutbound(t *testing.T) {
	target, e2, needed := Outbound(Echo{Confirmed: "c"}, reading.NewState(f), reading.Spine{File: f}, &fakeTranslator{target: "t"})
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
	_, e2, needed := Outbound(Echo{Confirmed: "t"}, reading.NewState(f), reading.Spine{File: f}, &fakeTranslator{target: "t"})
	if needed || e2.Pending != nil {
		t.Fatalf("%+v", e2)
	}
}

func TestOutbound_NoopClearsStalePending(t *testing.T) {
	e := Echo{Confirmed: "read"}
	// device marks unread, push fails: Pending stays
	_, e, needed := Outbound(e, reading.NewState(f), reading.Spine{File: f}, &fakeTranslator{target: "unread"})
	if !needed || e.Pending == nil {
		t.Fatalf("%+v", e)
	}
	// marked read again before the retry: no push, Pending cleared
	_, e, needed = Outbound(e, reading.NewState(f), reading.Spine{File: f}, &fakeTranslator{target: "read"})
	if needed || e.Pending != nil {
		t.Fatalf("%+v", e)
	}
	// the user then sets the source to what we had pushed: a real gesture, not an echo
	tr := &fakeTranslator{gesture: Gesture{Kind: Unread}}
	_, u, ok := Inbound(e, "unread", reading.NewState(f), reading.Spine{File: f}, tr, "src")
	if !ok || u.Kind != reading.MarkUnread {
		t.Fatalf("%+v", u)
	}
}

func TestEcho_Equal(t *testing.T) {
	r := func(s Raw) *Raw { return &s }
	for _, c := range []struct {
		a, b Echo
		want bool
	}{
		{Echo{}, Echo{}, true},
		{Echo{}, Echo{Pending: r("")}, false},
		{Echo{Pending: r("a")}, Echo{Pending: r("a")}, true},
		{Echo{Pending: r("a")}, Echo{Pending: r("b")}, false},
		{Echo{Confirmed: "a"}, Echo{Confirmed: "b"}, false},
	} {
		if got := c.a.Equal(c.b); got != c.want {
			t.Errorf("%+v.Equal(%+v) = %v", c.a, c.b, got)
		}
	}
}
