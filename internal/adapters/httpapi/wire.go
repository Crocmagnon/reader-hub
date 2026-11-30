package httpapi

import (
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// The JSON the devices send and receive, converted to and from domain types.

type syncRequest struct {
	Updates []update          `json:"updates"`
	Held    map[string]string `json:"held"` // document ID → file version
	Saves   []save            `json:"saves"`
}

// save asks to save a link to the user's Readeck.
type save struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// saveResult acknowledges a handled save; one left out is retried by the device.
type saveResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type update struct {
	ID            string    `json:"id"`
	DocumentID    string    `json:"document_id"`
	Cycle         int       `json:"cycle"`       // exactly one of cycle
	CycleToken    string    `json:"cycle_token"` // and cycle_token
	Kind          string    `json:"kind"`
	Position      *position `json:"position"` // set_position
	NewCycleToken string    `json:"new_cycle_token"`
	BaseRev       int64     `json:"base_rev"`
	PrevWriteID   string    `json:"prev_write_id"`
}

type position struct {
	Format      int     `json:"format"`
	File        string  `json:"file"`
	Spine       int     `json:"spine"`
	Fraction    float64 `json:"fraction"`
	Approximate bool    `json:"approximate"`
}

var kinds = map[string]reading.UpdateKind{
	"set_position": reading.SetPosition,
	"mark_read":    reading.MarkRead,
	"mark_unread":  reading.MarkUnread,
}

func (r syncRequest) domain() hub.SyncRequest {
	req := hub.SyncRequest{Held: map[reading.DocumentID]reading.FileVersion{}}
	for doc, v := range r.Held {
		req.Held[reading.DocumentID(doc)] = reading.FileVersion(v)
	}
	for _, u := range r.Updates {
		req.Updates = append(req.Updates, u.domain())
	}
	for _, sv := range r.Saves {
		req.Saves = append(req.Saves, hub.SaveRequest{ID: sv.ID, URL: sv.URL})
	}
	return req
}

// domain converts u. A malformed update still reaches the domain, which marks
// it applied without effect: an unknown kind, or a set_position without a valid
// position, becomes the invalid zero kind.
func (u update) domain() hub.DeviceUpdate {
	du := hub.DeviceUpdate{DocumentID: reading.DocumentID(u.DocumentID), Update: reading.Update{
		ID:            reading.UpdateID(u.ID),
		Cycle:         reading.CycleRef{Number: u.Cycle, Token: reading.CycleToken(u.CycleToken)},
		Kind:          kinds[u.Kind],
		NewCycleToken: reading.CycleToken(u.NewCycleToken),
		BaseRev:       u.BaseRev,
		PrevWriteID:   reading.UpdateID(u.PrevWriteID),
	}}
	if du.Kind == reading.SetPosition {
		var err error
		if u.Position == nil {
			du.Kind = 0
		} else if du.Position, err = reading.NewPosition(u.Position.Format, reading.FileVersion(u.Position.File),
			u.Position.Spine, u.Position.Fraction, u.Position.Approximate); err != nil {
			du.Kind = 0
		}
	}
	return du
}

// manifest's field order is the JSON key order: complete comes last, so a
// truncated reply never contains it.
type manifest struct {
	Libraries []library                  `json:"libraries"`
	Groups    []group                    `json:"groups"`
	Documents []document                 `json:"documents"`
	Tokens    map[reading.CycleToken]int `json:"tokens"`
	Saves     []saveResult               `json:"saves"`
	Count     int                        `json:"count"`
	Complete  bool                       `json:"complete"`
}

type library struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Group   string    `json:"group"` // group ID, "" for none
	Sources []string  `json:"sources"`
	Labels  []string  `json:"labels"`
	Status  string    `json:"status"`
	Sort    []sortKey `json:"sort"`
}

type group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type sortKey struct {
	Field string `json:"field"`
	Desc  bool   `json:"desc"`
}

type document struct {
	ID          string         `json:"id"`
	Source      string         `json:"source"`
	Title       string         `json:"title"`
	Site        string         `json:"site"`
	Lang        string         `json:"lang"`
	Description string         `json:"description"`
	Authors     []string       `json:"authors"`
	Labels      []string       `json:"labels"`
	Series      string         `json:"series"`
	SeriesIndex float64        `json:"series_index"` // 0 = none
	AddedAt     time.Time      `json:"added_at"`
	File        string         `json:"file"`
	FileSize    int64          `json:"file_size"`
	State       state          `json:"state"`
	Ranks       map[string]int `json:"ranks"` // library ID → rank
}

type state struct {
	Cycle           int      `json:"cycle"`
	Status          string   `json:"status"`
	Position        position `json:"position"`
	PositionRev     int64    `json:"position_rev"`
	PositionWriteID string   `json:"position_write_id"`
}

// statusFilter names the two sets of the first protocol as it did, any other
// set by its statuses, e.g. "reading" or "unread,read".
func statusFilter(f hub.StatusFilter) string {
	switch f {
	case hub.AllStatuses:
		return "any"
	case hub.NotRead:
		return "not_read"
	}
	var names []string
	for _, s := range []reading.Status{reading.Unread, reading.Reading, reading.Read} {
		if f.Has(s) {
			names = append(names, s.String())
		}
	}
	return strings.Join(names, ",")
}

// list keeps empty lists as [] rather than null.
func list[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func toManifest(m hub.Manifest) manifest {
	out := manifest{Libraries: []library{}, Groups: []group{}, Documents: []document{}, Tokens: m.Tokens, Saves: []saveResult{},
		Count: m.Count, Complete: m.Complete}
	if out.Tokens == nil {
		out.Tokens = map[reading.CycleToken]int{}
	}
	for _, l := range m.Libraries {
		lib := library{ID: string(l.ID), Name: l.Name, Group: string(l.Group), Sources: list(l.Sources), Labels: list(l.Labels),
			Status: statusFilter(l.Status), Sort: []sortKey{}}
		for _, k := range l.Sort {
			lib.Sort = append(lib.Sort, sortKey{Field: string(k.Field), Desc: k.Desc})
		}
		out.Libraries = append(out.Libraries, lib)
	}
	for _, r := range m.Saves {
		out.Saves = append(out.Saves, saveResult{ID: r.ID, OK: r.Error == "", Error: r.Error})
	}
	for _, g := range m.Groups {
		out.Groups = append(out.Groups, group{ID: string(g.ID), Name: g.Name})
	}
	for _, md := range m.Documents {
		d, s := md.Doc, md.State
		p := s.Position()
		doc := document{
			ID: string(d.ID), Source: d.Source, Title: d.Title, Site: d.Site, Lang: d.Lang,
			Description: d.Description, Authors: list(d.Authors), Labels: list(d.Labels),
			Series: d.Series, SeriesIndex: d.SeriesIndex,
			AddedAt: d.AddedAt, File: string(d.File), FileSize: d.FileSize,
			State: state{
				Cycle:  s.Cycle(),
				Status: s.Status().String(),
				Position: position{Format: 1, File: string(p.File()), Spine: p.Spine(),
					Fraction: p.Fraction(), Approximate: p.Approximate()},
				PositionRev:     s.PositionRev(),
				PositionWriteID: string(s.PositionWriteID()),
			},
			Ranks: map[string]int{},
		}
		for lib, rank := range md.Ranks {
			doc.Ranks[string(lib)] = rank
		}
		out.Documents = append(out.Documents, doc)
	}
	return out
}
