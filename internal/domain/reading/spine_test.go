package reading

import (
	"math"
	"testing"
)

func docs(pairs ...any) []SpineDoc {
	var d []SpineDoc
	for i := 0; i < len(pairs); i += 2 {
		d = append(d, SpineDoc{Hash: pairs[i].(string), TextLen: pairs[i+1].(int)})
	}
	return d
}

func posIn(t *testing.T, file FileVersion, spine int, fraction float64, approx bool) Position {
	t.Helper()
	p, err := NewPosition(1, file, spine, fraction, approx)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func wantPos(t *testing.T, got Position, file FileVersion, spine int, fraction float64, approx bool) {
	t.Helper()
	if got.File() != file || got.Spine() != spine || math.Abs(got.Fraction()-fraction) > 1e-9 || got.Approximate() != approx {
		t.Fatalf("got %s/%d/%v approx=%v, want %s/%d/%v approx=%v",
			got.File(), got.Spine(), got.Fraction(), got.Approximate(), file, spine, fraction, approx)
	}
}

var sp = Spine{File: "v1", Docs: docs("a", 100, "b", 300)}

func TestSpine_Percent(t *testing.T) {
	tests := []struct {
		name string
		sp   Spine
		p    Position
		want float64
	}{
		{"second doc", sp, posIn(t, "v1", 1, 0.5, false), 0.625},
		{"first doc", sp, posIn(t, "v1", 0, 0.5, false), 0.125},
		{"unknown", Spine{File: "v1"}, posIn(t, "v1", 3, 0.5, false), 0.5},
		{"zero lengths", Spine{File: "v1", Docs: docs("a", 0, "b", 0)}, posIn(t, "v1", 1, 0.5, false), 0.5},
		{"past the end clamps", sp, posIn(t, "v1", 9, 1, false), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.sp.Percent(tt.p); math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("Percent = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSpine_At(t *testing.T) {
	tests := []struct {
		name     string
		sp       Spine
		percent  float64
		spine    int
		fraction float64
	}{
		{"middle", sp, 0.625, 1, 0.5},
		{"zero", sp, 0, 0, 0},
		{"one", sp, 1, 1, 1},
		{"below clamps", sp, -1, 0, 0},
		{"above clamps", sp, 2, 1, 1},
		{"unknown", Spine{File: "v1"}, 0.4, 0, 0.4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantPos(t, tt.sp.At(tt.percent), "v1", tt.spine, tt.fraction, true)
		})
	}
}

// A single document round-trips a percentage exactly, as the article rule does.
func TestSpine_AtSingleDocumentExact(t *testing.T) {
	if got := (Spine{File: "v1", Docs: docs("a", 6)}).At(0.4).Fraction(); got != 0.4 {
		t.Fatal(got)
	}
}

func TestSpine_AtSkipsEmptyDocs(t *testing.T) {
	s := Spine{File: "v1", Docs: docs("c", 0, "a", 100)}
	wantPos(t, s.At(0), "v1", 1, 0, true)
}

func TestSpine_SameContent(t *testing.T) {
	tests := []struct {
		name string
		o    Spine
		want bool
	}{
		{"same hashes other file", Spine{File: "v2", Docs: docs("a", 100, "b", 300)}, true},
		{"one hash differs", Spine{File: "v2", Docs: docs("a", 100, "x", 300)}, false},
		{"other length", Spine{File: "v2", Docs: docs("a", 100)}, false},
		{"other unknown", Spine{File: "v2"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sp.SameContent(tt.o); got != tt.want {
				t.Fatalf("SameContent = %v, want %v", got, tt.want)
			}
		})
	}
	if (Spine{File: "v1"}).SameContent(Spine{File: "v2"}) {
		t.Fatal("two unknown spines must not be the same content")
	}
}

func TestTranslate_ByHash(t *testing.T) {
	from := Spine{File: "v1", Docs: docs("a", 10, "b", 10, "c", 10)}
	to := Spine{File: "v2", Docs: docs("a", 10, "x", 10, "b", 10, "c", 10)}
	wantPos(t, Translate(posIn(t, "v1", 1, 0.4, false), from, to), "v2", 2, 0.4, false)
	wantPos(t, Translate(posIn(t, "v1", 1, 0.4, true), from, to), "v2", 2, 0.4, true)
}

func TestTranslate_SameStructure(t *testing.T) {
	from := Spine{File: "v1", Docs: docs("a", 10, "b", 10)}
	to := Spine{File: "v2", Docs: docs("a", 10, "b2", 10)}
	wantPos(t, Translate(posIn(t, "v1", 1, 0.3, false), from, to), "v2", 1, 0.3, false)
}

func TestTranslate_Fallback(t *testing.T) {
	from := Spine{File: "v1", Docs: docs("a", 100, "b", 100)}
	to := Spine{File: "v2", Docs: docs("c", 100, "d", 100, "e", 200)}
	wantPos(t, Translate(posIn(t, "v1", 1, 0.5, false), from, to), "v2", 2, 0.5, true)
}

func TestTranslate_SameFile(t *testing.T) {
	p := posIn(t, "v1", 1, 0.5, false)
	if got := Translate(p, sp, sp); got != p {
		t.Fatalf("got %v, want unchanged %v", got, p)
	}
}

func TestTranslate_StartStaysStart(t *testing.T) {
	from := Spine{File: "v1", Docs: docs("a", 0, "b", 100)}
	to := Spine{File: "v2", Docs: docs("c", 0, "d", 50, "e", 50)}
	wantPos(t, Translate(posIn(t, "v1", 0, 0, false), from, to), "v2", 0, 0, false)
}

func TestState_MovedTo(t *testing.T) {
	s := stateAt(t, 1, Reading, 0.8, 5, "w5", x4)
	s, _, _ = Apply(s, nil, setPos(t, "u1", kobo, cycleN(1), 0.3, 5, ""))
	got := s.MovedTo(posIn(t, "v2", 2, 0.7, true))
	wantPos(t, got.Position(), "v2", 2, 0.7, true)
	if got.Cycle() != s.Cycle() || got.Status() != s.Status() || got.PositionRev() != s.PositionRev() ||
		got.PositionWriteID() != s.PositionWriteID() || got.PositionWriter() != s.PositionWriter() {
		t.Fatalf("MovedTo changed more than the position: %+v vs %+v", got, s)
	}
}
