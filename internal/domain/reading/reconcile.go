package reading

import "maps"

// CycleRef names the cycle an update was made in: Number when the writer knew the
// server's cycle number, Token when a device made it after its own "unread" whose
// cycle number it has not learned yet. Exactly one is set.
type CycleRef struct {
	Number int
	Token  CycleToken
}

// UpdateKind is what an update changes. The zero value is invalid.
type UpdateKind int

const (
	SetPosition UpdateKind = iota + 1
	MarkRead
	MarkUnread
)

// Update is one change to a document's reading state, from a device or a source.
type Update struct {
	ID       UpdateID
	Writer   Writer
	Cycle    CycleRef
	Kind     UpdateKind
	Position Position // SetPosition
	// NewCycleToken is the token a device's MarkUnread names its new cycle with;
	// required from a device, absent from a source.
	NewCycleToken CycleToken
	BaseRev       int64    // SetPosition: the position revision the device last adopted
	PrevWriteID   UpdateID // SetPosition: the device's own previous position write, if any
}

// Tokens maps the cycle tokens devices generated to the server's cycle numbers.
type Tokens map[CycleToken]int

// Outcome tells what Apply did with an update.
type Outcome int

const (
	Applied Outcome = iota
	// Absorbed: a MarkUnread made in an older cycle; its token now names the
	// current cycle and the state is unchanged.
	Absorbed
	IgnoredStaleCycle
	IgnoredNotFurther
	// IgnoredInvalid: a malformed update (no or two cycle references, a cycle
	// newer than the server's, an unknown kind, a token where none belongs).
	IgnoredInvalid
)

// Apply reconciles update u with state s. It never mutates tokens: when the
// mapping changes, it returns a new map; otherwise it returns tokens itself.
func Apply(s State, tokens Tokens, u Update) (State, Tokens, Outcome) {
	if (u.Cycle.Number != 0) == (u.Cycle.Token != "") || u.Kind < SetPosition || u.Kind > MarkUnread {
		return s, tokens, IgnoredInvalid
	}
	if u.Kind == MarkUnread && (u.Writer.Kind == Device) != (u.NewCycleToken != "") {
		return s, tokens, IgnoredInvalid
	}

	cycle := u.Cycle.Number
	if u.Cycle.Token != "" {
		cycle = tokens[u.Cycle.Token] // unknown token: 0, a stale cycle
	}
	switch {
	case cycle > s.cycle:
		return s, tokens, IgnoredInvalid
	case cycle < s.cycle && u.Kind == MarkUnread:
		// Another writer already opened a newer cycle: join it. A token that is
		// already mapped (a replay) keeps its cycle.
		if _, known := tokens[u.NewCycleToken]; known {
			return s, tokens, Absorbed
		}
		return s, withToken(tokens, u.NewCycleToken, s.cycle), Absorbed
	case cycle < s.cycle:
		return s, tokens, IgnoredStaleCycle
	}

	switch u.Kind {
	case MarkRead:
		s.status = Read
	case MarkUnread:
		s.cycle++
		s.status = Unread
		s.position = Position{file: s.position.file}
		s.setWriter(u)
		if u.NewCycleToken != "" {
			tokens = withToken(tokens, u.NewCycleToken, s.cycle)
		}
	case SetPosition:
		current := u.Writer.Kind == Device &&
			(u.BaseRev == s.rev || (u.PrevWriteID != "" && u.PrevWriteID == s.writeID))
		if !current && Further(s.position, u.Position) == s.position {
			return s, tokens, IgnoredNotFurther
		}
		s.position = u.Position
		s.setWriter(u)
		if s.status == Unread && !u.Position.IsStart() {
			s.status = Reading
		}
	}
	return s, tokens, Applied
}

func (s *State) setWriter(u Update) {
	s.rev++
	s.writeID = u.ID
	s.writer = u.Writer
}

func withToken(tokens Tokens, t CycleToken, cycle int) Tokens {
	out := make(Tokens, len(tokens)+1)
	maps.Copy(out, tokens)
	out[t] = cycle
	return out
}
