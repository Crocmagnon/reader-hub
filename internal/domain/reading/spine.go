package reading

// SpineDoc is one spine document of a file: the hash of its bytes and the length of its text
// in code points.
type SpineDoc struct {
	Hash    string
	TextLen int
}

// Spine describes the spine documents of one file version. No Docs means unknown.
type Spine struct {
	File FileVersion
	Docs []SpineDoc
}

func (sp Spine) total() int {
	n := 0
	for _, d := range sp.Docs {
		n += d.TextLen
	}
	return n
}

// Percent is the overall percentage (0 to 1) of a position. An unknown spine, or one without
// any text, gives the position's own fraction.
func (sp Spine) Percent(p Position) float64 {
	total := sp.total()
	if total == 0 {
		return p.fraction
	}
	idx := min(p.spine, len(sp.Docs)-1)
	before := 0
	for _, d := range sp.Docs[:idx] {
		before += d.TextLen
	}
	return (float64(before) + p.fraction*float64(sp.Docs[idx].TextLen)) / float64(total)
}

// At is the approximate position at an overall percentage, clamped to [0,1].
func (sp Spine) At(percent float64) Position {
	percent = min(max(percent, 0), 1)
	total := sp.total()
	if total == 0 {
		return Position{file: sp.File, fraction: percent, approximate: true}
	}
	target := percent * float64(total)
	start := 0
	last := 0
	for i, d := range sp.Docs {
		if d.TextLen == 0 {
			continue
		}
		last = i
		if end := start + d.TextLen; float64(end) >= target {
			// Not (target-start)/len: this form is exact for a single document.
			frac := (percent - float64(start)/float64(total)) * (float64(total) / float64(d.TextLen))
			frac = min(max(frac, 0), 1)
			return Position{file: sp.File, spine: i, fraction: frac, approximate: true}
		}
		start += d.TextLen
	}
	return Position{file: sp.File, spine: last, fraction: 1, approximate: true} // float rounding
}

// SameContent reports whether both spines are known and hold the same hashes in the same order.
func (sp Spine) SameContent(o Spine) bool {
	if len(sp.Docs) == 0 || len(sp.Docs) != len(o.Docs) {
		return false
	}
	for i, d := range sp.Docs {
		if d.Hash != o.Docs[i].Hash {
			return false
		}
	}
	return true
}

// Translate moves a position from one file version to another: the same spine document by
// hash, else the same index when both spines have the same length, else by overall percentage
// (approximate). The start stays the start.
func Translate(p Position, from, to Spine) Position {
	if p.file == to.File {
		return p
	}
	if p.IsStart() {
		return Position{file: to.File}
	}
	if p.spine < len(from.Docs) {
		h := from.Docs[p.spine].Hash
		idx := -1
		if p.spine < len(to.Docs) && to.Docs[p.spine].Hash == h {
			idx = p.spine
		} else {
			for i, d := range to.Docs {
				if d.Hash == h {
					idx = i
					break
				}
			}
		}
		if idx < 0 && len(from.Docs) == len(to.Docs) {
			idx = p.spine
		}
		if idx >= 0 {
			return Position{file: to.File, spine: idx, fraction: p.fraction, approximate: p.approximate}
		}
	}
	return to.At(from.Percent(p))
}
