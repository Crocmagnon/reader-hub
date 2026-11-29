package reading

import "testing"

var (
	kobo    = Writer{Kind: Device, ID: "kobo"}
	x4      = Writer{Kind: Device, ID: "x4"}
	readeck = Writer{Kind: Source, ID: "readeck"}
)

// stateAt builds a state in the given cycle and status, at fraction f of spine 0,
// with position revision rev last written by writeID/writer.
func stateAt(t *testing.T, cycle int, status Status, f float64, rev int64, writeID UpdateID, writer Writer) State {
	t.Helper()
	s, err := RestoreState(cycle, status, mustPos(t, 0, f), rev, writeID, writer)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func setPos(t *testing.T, id UpdateID, w Writer, cycle CycleRef, f float64, base int64, prev UpdateID) Update {
	t.Helper()
	return Update{ID: id, Writer: w, Cycle: cycle, Kind: SetPosition, Position: mustPos(t, 0, f), BaseRev: base, PrevWriteID: prev}
}

func cycleN(n int) CycleRef { return CycleRef{Number: n} }

func wantOutcome(t *testing.T, got, want Outcome) {
	t.Helper()
	if got != want {
		t.Fatalf("outcome = %v, want %v", got, want)
	}
}

func wantPosition(t *testing.T, s State, f float64, rev int64, writeID UpdateID, writer Writer) {
	t.Helper()
	if s.Position().Fraction() != f || s.PositionRev() != rev || s.PositionWriteID() != writeID || s.PositionWriter() != writer {
		t.Fatalf("position = %v rev %d write %q by %v, want %v rev %d write %q by %v",
			s.Position().Fraction(), s.PositionRev(), s.PositionWriteID(), s.PositionWriter(), f, rev, writeID, writer)
	}
}

func TestApply_CurrentPositionMovesBackward(t *testing.T) {
	s := stateAt(t, 1, Reading, 0.8, 5, "w5", x4)
	got, _, out := Apply(s, nil, setPos(t, "u1", kobo, cycleN(1), 0.3, 5, ""))
	wantOutcome(t, out, Applied)
	wantPosition(t, got, 0.3, 6, "u1", kobo)
}

func TestApply_ConcurrentFurthestWins(t *testing.T) {
	s := stateAt(t, 1, Reading, 0.8, 5, "w5", x4)

	got, _, out := Apply(s, nil, setPos(t, "u1", kobo, cycleN(1), 0.3, 3, "w3"))
	wantOutcome(t, out, IgnoredNotFurther)
	wantPosition(t, got, 0.8, 5, "w5", x4)

	got, _, out = Apply(s, nil, setPos(t, "u2", kobo, cycleN(1), 0.9, 3, "w3"))
	wantOutcome(t, out, Applied)
	wantPosition(t, got, 0.9, 6, "u2", kobo)
}

func TestApply_ContinuationNotConcurrent(t *testing.T) {
	s := stateAt(t, 1, Reading, 0.8, 5, "w5", kobo)
	got, _, out := Apply(s, nil, setPos(t, "u1", kobo, cycleN(1), 0.3, 4, "w5"))
	wantOutcome(t, out, Applied)
	wantPosition(t, got, 0.3, 6, "u1", kobo)
}

func TestApply_RestoredDeviceCitesOldWrite(t *testing.T) {
	s := stateAt(t, 1, Reading, 0.8, 5, "w5", kobo)
	got, _, out := Apply(s, nil, setPos(t, "u1", kobo, cycleN(1), 0.3, 2, "w2"))
	wantOutcome(t, out, IgnoredNotFurther)
	wantPosition(t, got, 0.8, 5, "w5", kobo)
}

func TestApply_UnreadOpensCycle(t *testing.T) {
	s := stateAt(t, 1, Read, 0.9, 5, "w5", kobo)
	got, tokens, out := Apply(s, nil, Update{ID: "u1", Writer: x4, Cycle: cycleN(1), Kind: MarkUnread, NewCycleToken: "T"})
	wantOutcome(t, out, Applied)
	if got.Cycle() != 2 || got.Status() != Unread || !got.Position().IsStart() {
		t.Fatalf("got cycle %d status %v start %v, want cycle 2 unread at start", got.Cycle(), got.Status(), got.Position().IsStart())
	}
	wantPosition(t, got, 0, 6, "u1", x4)
	if tokens["T"] != 2 {
		t.Fatalf("tokens = %v, want T -> 2", tokens)
	}
}

func TestApply_StaleCycleIgnored(t *testing.T) {
	s := stateAt(t, 2, Unread, 0, 6, "u1", x4)
	for _, u := range []Update{
		setPos(t, "u2", kobo, cycleN(1), 0.6, 6, ""),
		{ID: "u3", Writer: kobo, Cycle: cycleN(1), Kind: MarkRead},
		setPos(t, "u4", kobo, CycleRef{Token: "unknown"}, 0.6, 6, ""),
	} {
		got, _, out := Apply(s, Tokens{"T": 2}, u)
		wantOutcome(t, out, IgnoredStaleCycle)
		if got != s {
			t.Fatalf("%s: state changed: %+v", u.ID, got)
		}
	}
}

func TestApply_TokenResolvesAfterLostAnswer(t *testing.T) {
	s := stateAt(t, 1, Read, 0.9, 5, "w5", kobo)
	s, tokens, out := Apply(s, nil, Update{ID: "u1", Writer: kobo, Cycle: cycleN(1), Kind: MarkUnread, NewCycleToken: "T"})
	wantOutcome(t, out, Applied)
	// The device never learned cycle 2: it cites its token.
	got, _, out := Apply(s, tokens, setPos(t, "u2", kobo, CycleRef{Token: "T"}, 0.2, 5, "u1"))
	wantOutcome(t, out, Applied)
	if got.Cycle() != 2 || got.Status() != Reading {
		t.Fatalf("cycle %d status %v, want 2 reading", got.Cycle(), got.Status())
	}
	wantPosition(t, got, 0.2, 7, "u2", kobo)
}

func TestApply_ConcurrentUnreadsAbsorbed(t *testing.T) {
	s := stateAt(t, 1, Read, 0.9, 5, "w5", kobo)
	s, tokens, out := Apply(s, nil, Update{ID: "a", Writer: kobo, Cycle: cycleN(1), Kind: MarkUnread, NewCycleToken: "A"})
	wantOutcome(t, out, Applied)
	before := s
	s, tokens, out = Apply(s, tokens, Update{ID: "b", Writer: x4, Cycle: cycleN(1), Kind: MarkUnread, NewCycleToken: "B"})
	wantOutcome(t, out, Absorbed)
	if s != before {
		t.Fatalf("absorbed unread changed state: %+v", s)
	}
	if s.Cycle() != 2 || tokens["A"] != 2 || tokens["B"] != 2 {
		t.Fatalf("cycle %d tokens %v, want cycle 2, A and B -> 2", s.Cycle(), tokens)
	}
	// Both devices' new reading counts.
	s, _, out = Apply(s, tokens, setPos(t, "b2", x4, CycleRef{Token: "B"}, 0.4, 0, ""))
	wantOutcome(t, out, Applied)
	wantPosition(t, s, 0.4, 7, "b2", x4)
}

func TestApply_FirstPositionSetsReading(t *testing.T) {
	s := NewState("f")
	got, _, out := Apply(s, nil, setPos(t, "u1", kobo, cycleN(1), 0.1, 0, ""))
	wantOutcome(t, out, Applied)
	if got.Status() != Reading {
		t.Fatalf("status %v, want reading", got.Status())
	}
	wantPosition(t, got, 0.1, 1, "u1", kobo)

	// A position at the start does not make it reading.
	got, _, out = Apply(s, nil, setPos(t, "u2", kobo, cycleN(1), 0, 0, ""))
	wantOutcome(t, out, Applied)
	if got.Status() != Unread {
		t.Fatalf("status %v, want unread", got.Status())
	}

	// A read document stays read when its position moves.
	r := stateAt(t, 1, Read, 0.5, 3, "w3", kobo)
	got, _, _ = Apply(r, nil, setPos(t, "u3", kobo, cycleN(1), 0.2, 3, ""))
	if got.Status() != Read {
		t.Fatalf("status %v, want read", got.Status())
	}
}

func TestApply_SourceProgressFurthestOnly(t *testing.T) {
	s := stateAt(t, 1, Reading, 0.45, 5, "w5", kobo)
	got, _, out := Apply(s, nil, setPos(t, "r1", readeck, cycleN(1), 0.03, 5, "w5"))
	wantOutcome(t, out, IgnoredNotFurther)
	wantPosition(t, got, 0.45, 5, "w5", kobo)

	got, _, out = Apply(s, nil, setPos(t, "r2", readeck, cycleN(1), 0.6, 0, ""))
	wantOutcome(t, out, Applied)
	wantPosition(t, got, 0.6, 6, "r2", readeck)
}

func TestApply_UnreadThenReadSameQueue(t *testing.T) {
	s := stateAt(t, 1, Read, 0.9, 5, "w5", kobo)
	s, tokens, out := Apply(s, nil, Update{ID: "u1", Writer: kobo, Cycle: cycleN(1), Kind: MarkUnread, NewCycleToken: "T"})
	wantOutcome(t, out, Applied)
	s, _, out = Apply(s, tokens, Update{ID: "u2", Writer: kobo, Cycle: CycleRef{Token: "T"}, Kind: MarkRead})
	wantOutcome(t, out, Applied)
	if s.Cycle() != 2 || s.Status() != Read {
		t.Fatalf("cycle %d status %v, want 2 read", s.Cycle(), s.Status())
	}
}

func TestApply_SourceUnreadMapsNoToken(t *testing.T) {
	s := stateAt(t, 1, Read, 0.9, 5, "w5", kobo)
	in := Tokens{"X": 1}
	got, tokens, out := Apply(s, in, Update{ID: "r1", Writer: readeck, Cycle: cycleN(1), Kind: MarkUnread})
	wantOutcome(t, out, Applied)
	if got.Cycle() != 2 || got.Status() != Unread || !got.Position().IsStart() {
		t.Fatalf("cycle %d status %v, want 2 unread at start", got.Cycle(), got.Status())
	}
	if len(tokens) != 1 || tokens["X"] != 1 {
		t.Fatalf("tokens = %v, want unchanged", tokens)
	}
}

func TestApply_TokensNotMutated(t *testing.T) {
	s := stateAt(t, 1, Read, 0.9, 5, "w5", kobo)
	in := Tokens{"X": 1}
	_, tokens, _ := Apply(s, in, Update{ID: "u1", Writer: kobo, Cycle: cycleN(1), Kind: MarkUnread, NewCycleToken: "T"})
	if len(in) != 1 {
		t.Fatalf("caller's tokens mutated: %v", in)
	}
	if tokens["T"] != 2 || tokens["X"] != 1 {
		t.Fatalf("tokens = %v, want X -> 1, T -> 2", tokens)
	}
}

func TestApply_ReplayedAbsorbedUnreadKeepsMapping(t *testing.T) {
	// T already maps to cycle 2; a cycle 3 was opened since. A replay of T's unread
	// must not move T to cycle 3, or updates made in cycle 2 would leak into cycle 3.
	s := stateAt(t, 3, Unread, 0, 8, "z", x4)
	_, tokens, out := Apply(s, Tokens{"T": 2}, Update{ID: "u1", Writer: kobo, Cycle: cycleN(1), Kind: MarkUnread, NewCycleToken: "T"})
	wantOutcome(t, out, Absorbed)
	if tokens["T"] != 2 {
		t.Fatalf("tokens = %v, want T -> 2", tokens)
	}
}

func TestApply_InvalidUpdates(t *testing.T) {
	s := stateAt(t, 2, Reading, 0.5, 5, "w5", kobo)
	tokens := Tokens{"T": 2, "Bad": 7}
	tests := []struct {
		name string
		u    Update
	}{
		{"no cycle", Update{ID: "u", Writer: kobo, Kind: MarkRead}},
		{"both number and token", Update{ID: "u", Writer: kobo, Cycle: CycleRef{Number: 2, Token: "T"}, Kind: MarkRead}},
		{"future cycle number", Update{ID: "u", Writer: kobo, Cycle: cycleN(3), Kind: MarkRead}},
		{"token maps to future cycle", Update{ID: "u", Writer: kobo, Cycle: CycleRef{Token: "Bad"}, Kind: MarkRead}},
		{"no kind", Update{ID: "u", Writer: kobo, Cycle: cycleN(2)}},
		{"device unread without token", Update{ID: "u", Writer: kobo, Cycle: cycleN(2), Kind: MarkUnread}},
		{"source unread with token", Update{ID: "u", Writer: readeck, Cycle: cycleN(2), Kind: MarkUnread, NewCycleToken: "N"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotTokens, out := Apply(s, tokens, tt.u)
			wantOutcome(t, out, IgnoredInvalid)
			if got != s || len(gotTokens) != 2 {
				t.Fatalf("invalid update changed something: %+v %v", got, gotTokens)
			}
		})
	}
}

func TestApply_EmptyPrevWriteIDIsNotContinuation(t *testing.T) {
	// A stored position with no write ID (e.g. restored from an import) is not
	// continued by a device that has no previous write.
	s := stateAt(t, 1, Reading, 0.8, 2, "", readeck)
	got, _, out := Apply(s, nil, setPos(t, "u1", kobo, cycleN(1), 0.3, 0, ""))
	wantOutcome(t, out, IgnoredNotFurther)
	wantPosition(t, got, 0.8, 2, "", readeck)
}
