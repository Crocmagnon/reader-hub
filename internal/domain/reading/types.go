// Package reading holds the reading-state domain of reader-hub.
package reading

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

type (
	UserID      string
	DocumentID  string
	DeviceID    string
	UpdateID    string
	FileVersion string // hex sha256 of the file
	CycleToken  string
)

// Status is the reading status of a document. The zero value is Unread.
type Status int

const (
	Unread Status = iota
	Reading
	Read
)

func (s Status) String() string {
	switch s {
	case Unread:
		return "unread"
	case Reading:
		return "reading"
	case Read:
		return "read"
	}
	return fmt.Sprintf("Status(%d)", int(s))
}

const positionFormat = 1

// Position is a reading position in a file; build it with NewPosition.
type Position struct {
	file        FileVersion
	spine       int
	fraction    float64
	approximate bool
}

// NewPosition validates and builds a Position.
func NewPosition(format int, file FileVersion, spine int, fraction float64, approximate bool) (Position, error) {
	if format != positionFormat {
		return Position{}, fmt.Errorf("unsupported position format %d", format)
	}
	if spine < 0 {
		return Position{}, fmt.Errorf("negative spine index %d", spine)
	}
	if !(fraction >= 0 && fraction <= 1) { // also rejects NaN
		return Position{}, fmt.Errorf("fraction %v outside [0,1]", fraction)
	}
	return Position{file: file, spine: spine, fraction: fraction, approximate: approximate}, nil
}

func (p Position) Spine() int        { return p.spine }
func (p Position) Fraction() float64 { return p.fraction }
func (p Position) File() FileVersion { return p.file }
func (p Position) Approximate() bool { return p.approximate }
func (p Position) IsStart() bool     { return p.spine == 0 && p.fraction == 0 }

// Further returns the position that is further in the document; ties go to a.
func Further(a, b Position) Position {
	if b.spine > a.spine || (b.spine == a.spine && b.fraction > a.fraction) {
		return b
	}
	return a
}

// DocumentIDFor derives a stable document ID from its user, source and upstream ID.
func DocumentIDFor(user UserID, source string, upstreamID string) DocumentID {
	sum := sha256.Sum256([]byte(string(user) + "\x00" + source + "\x00" + upstreamID))
	return DocumentID(hex.EncodeToString(sum[:16]))
}

type WriterKind int

const (
	Device WriterKind = iota
	Source
)

// Writer identifies who wrote a state change.
type Writer struct {
	Kind WriterKind
	ID   string
}

// State is the reading state of a document; build it with NewState or RestoreState.
type State struct {
	cycle    int
	status   Status
	position Position
	rev      int64
	writeID  UpdateID
	writer   Writer
}

// NewState returns the initial state: cycle 1, unread, at the start of file.
func NewState(file FileVersion) State {
	p, _ := NewPosition(positionFormat, file, 0, 0, false)
	return State{cycle: 1, position: p}
}

// RestoreState rebuilds a State from stored values.
func RestoreState(cycle int, status Status, pos Position, rev int64, writeID UpdateID, writer Writer) (State, error) {
	if cycle < 1 {
		return State{}, errors.New("cycle must be >= 1")
	}
	if rev < 0 {
		return State{}, errors.New("position revision must be >= 0")
	}
	return State{cycle: cycle, status: status, position: pos, rev: rev, writeID: writeID, writer: writer}, nil
}

func (s State) Cycle() int                { return s.cycle }
func (s State) Status() Status            { return s.status }
func (s State) Position() Position        { return s.position }
func (s State) PositionRev() int64        { return s.rev }
func (s State) PositionWriteID() UpdateID { return s.writeID }
func (s State) PositionWriter() Writer    { return s.writer }

// MovedTo returns the state with its position replaced and nothing else changed: moving to
// another file version is not a write.
func (s State) MovedTo(p Position) State {
	s.position = p
	return s
}
