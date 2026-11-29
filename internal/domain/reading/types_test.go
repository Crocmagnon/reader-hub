package reading

import "testing"

func TestNewPosition_Validation(t *testing.T) {
	tests := []struct {
		name     string
		format   int
		spine    int
		fraction float64
		wantErr  bool
	}{
		{"format 2", 2, 0, 0.5, true},
		{"negative spine", 1, -1, 0.5, true},
		{"fraction above 1", 1, 0, 1.01, true},
		{"negative fraction", 1, 0, -0.1, true},
		{"fraction 0", 1, 0, 0, false},
		{"fraction 1", 1, 3, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewPosition(tt.format, "f", tt.spine, tt.fraction, false)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func mustPos(t *testing.T, spine int, fraction float64) Position {
	t.Helper()
	p, err := NewPosition(1, "f", spine, fraction, false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFurther(t *testing.T) {
	a, b := mustPos(t, 1, 0.9), mustPos(t, 2, 0.1)
	if got := Further(a, b); got != b {
		t.Errorf("Further(a,b) = %v, want %v", got, b)
	}
	if got := Further(b, a); got != b {
		t.Errorf("Further(b,a) = %v, want %v", got, b)
	}
	c, d := mustPos(t, 1, 0.5), mustPos(t, 1, 0.5)
	d.approximate = true
	if got := Further(c, d); got != c {
		t.Errorf("tie must return first, got %v", got)
	}
}

func TestDocumentIDFor_Deterministic(t *testing.T) {
	a := DocumentIDFor("u1", "readeck", "42")
	if a != DocumentIDFor("u1", "readeck", "42") {
		t.Error("same inputs gave different IDs")
	}
	if a == DocumentIDFor("u2", "readeck", "42") {
		t.Error("different user gave same ID")
	}
	if len(a) != 32 {
		t.Errorf("len = %d, want 32", len(a))
	}
}

func TestNewState(t *testing.T) {
	s := NewState("f")
	if s.Cycle() != 1 || s.Status() != Unread || !s.Position().IsStart() || s.PositionRev() != 0 {
		t.Errorf("unexpected initial state: %+v", s)
	}
}

func TestRestoreState_Validation(t *testing.T) {
	p := mustPos(t, 0, 0)
	if _, err := RestoreState(0, Unread, p, 0, "", Writer{}); err == nil {
		t.Error("cycle 0 accepted")
	}
	if _, err := RestoreState(1, Unread, p, -1, "", Writer{}); err == nil {
		t.Error("negative rev accepted")
	}
	s, err := RestoreState(2, Read, p, 5, "u", Writer{Kind: Device, ID: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Cycle() != 2 || s.Status() != Read || s.PositionRev() != 5 || s.PositionWriteID() != "u" || s.PositionWriter().ID != "d" {
		t.Errorf("round trip failed: %+v", s)
	}
}
