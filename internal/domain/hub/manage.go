package hub

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// SessionLifetime is how long a web session lasts.
const SessionLifetime = 30 * 24 * time.Hour

var (
	ErrUnknownLogin = errors.New("unknown login")
	ErrEmptyName    = errors.New("empty device name")
)

// ManageTx runs fn in a transaction: if fn fails, nothing it wrote is kept.
type ManageTx func(ctx context.Context, fn func(ManageStore) error) error

// LibraryInfo is a library and the number of manifest documents in it.
type LibraryInfo struct {
	Library
	Count int
}

// ManageService is what the web UI does: sessions, devices and libraries.
// Every method but Login takes the session's user.
type ManageService struct {
	tx      ManageTx
	sources map[reading.UserID][]string
	logins  map[string]reading.UserID
	users   map[reading.UserID]bool // the users that have a login
	now     func() time.Time
}

func NewManageService(tx ManageTx, sources map[reading.UserID][]string, logins map[string]reading.UserID) *ManageService {
	users := map[reading.UserID]bool{}
	for _, u := range logins {
		users[u] = true
	}
	return &ManageService{tx: tx, sources: sources, logins: logins, users: users, now: time.Now}
}

// newToken returns 32 random bytes, base64url: a device or session token.
func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// newID returns 8 random bytes, hex: a device or library ID.
func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Login creates a session for the user mapped to login, replacing
// previousToken's session if any.
func (s *ManageService) Login(ctx context.Context, login, previousToken string) (string, reading.UserID, error) {
	user, ok := s.logins[login]
	if !ok {
		return "", "", ErrUnknownLogin
	}
	token, now := newToken(), s.now()
	err := s.tx(ctx, func(tx ManageStore) error {
		if previousToken != "" {
			if err := tx.DeleteSession(ctx, TokenHash(previousToken)); err != nil {
				return err
			}
		}
		if err := tx.DeleteExpiredSessions(ctx, now); err != nil {
			return err
		}
		return tx.PutSession(ctx, TokenHash(token), user, now.Add(SessionLifetime))
	})
	if err != nil {
		return "", "", err
	}
	return token, user, nil
}

// SessionUser returns the session's user, or ErrNotFound if the session is
// missing, expired, or its user no longer has a login (then it is deleted).
func (s *ManageService) SessionUser(ctx context.Context, token string) (reading.UserID, error) {
	var user reading.UserID
	removed := false
	err := s.tx(ctx, func(tx ManageStore) error {
		var err error
		user, err = tx.SessionUser(ctx, TokenHash(token), s.now())
		if err != nil {
			return err
		}
		if !s.users[user] {
			removed = true // returning nil keeps the deletion
			return tx.DeleteSession(ctx, TokenHash(token))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if removed {
		return "", fmt.Errorf("session of user %s without login: %w", user, ErrNotFound)
	}
	return user, nil
}

// Logout deletes the session; an unknown token is not an error.
func (s *ManageService) Logout(ctx context.Context, token string) error {
	return s.tx(ctx, func(tx ManageStore) error { return tx.DeleteSession(ctx, TokenHash(token)) })
}

func (s *ManageService) Devices(ctx context.Context, user reading.UserID) (devs []DeviceInfo, err error) {
	err = s.tx(ctx, func(tx ManageStore) error {
		devs, err = tx.UserDevices(ctx, user)
		return err
	})
	return devs, err
}

// AddDevice creates a device and returns its token, to show once.
func (s *ManageService) AddDevice(ctx context.Context, user reading.UserID, name string, client ClientType) (string, reading.DeviceID, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", ErrEmptyName
	}
	token, id := newToken(), reading.DeviceID(newID())
	err := s.tx(ctx, func(tx ManageStore) error {
		return tx.PutDevice(ctx, user, id, name, client, TokenHash(token), s.now())
	})
	if err != nil {
		return "", "", err
	}
	return token, id, nil
}

// RevokeDevice deletes the device; ErrNotFound for a missing or foreign one.
func (s *ManageService) RevokeDevice(ctx context.Context, user reading.UserID, id reading.DeviceID) error {
	return s.tx(ctx, func(tx ManageStore) error { return tx.DeleteDevice(ctx, user, id) })
}

// Sources returns the user's configured sources.
func (s *ManageService) Sources(user reading.UserID) []string {
	return slices.Clone(s.sources[user])
}

// SourceStatuses returns the poll status of each of the user's configured
// sources, in their configured order; a source never polled has a zero status.
func (s *ManageService) SourceStatuses(ctx context.Context, user reading.UserID) ([]PollStatus, error) {
	var known []PollStatus
	err := s.tx(ctx, func(tx ManageStore) (err error) {
		known, err = tx.PollStatuses(ctx, user)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]PollStatus, len(s.sources[user]))
	for i, src := range s.sources[user] {
		out[i] = PollStatus{Source: src}
		if j := slices.IndexFunc(known, func(st PollStatus) bool { return st.Source == src }); j >= 0 {
			out[i] = known[j]
		}
	}
	return out, nil
}

// Libraries lists the user's libraries, with the number of documents the
// manifest puts in each.
func (s *ManageService) Libraries(ctx context.Context, user reading.UserID) ([]LibraryInfo, error) {
	var m Manifest
	err := s.tx(ctx, func(tx ManageStore) (err error) {
		m, err = buildManifest(ctx, tx, user)
		return err
	})
	if err != nil {
		return nil, err
	}
	counts := map[LibraryID]int{}
	for _, d := range m.Documents {
		for id := range d.Ranks {
			counts[id]++
		}
	}
	infos := make([]LibraryInfo, len(m.Libraries))
	for i, l := range m.Libraries {
		infos[i] = LibraryInfo{Library: l, Count: counts[l.ID]}
	}
	return infos, nil
}

// Library returns one of the user's libraries; ErrNotFound for a missing or foreign one.
func (s *ManageService) Library(ctx context.Context, user reading.UserID, id LibraryID) (Library, error) {
	var lib Library
	err := s.tx(ctx, func(tx ManageStore) error {
		libs, err := tx.Libraries(ctx, user)
		if err != nil {
			return err
		}
		i, err := libraryIndex(libs, user, id)
		if err != nil {
			return err
		}
		lib = libs[i]
		return nil
	})
	return lib, err
}

// CreateLibrary appends lib with a new ID.
func (s *ManageService) CreateLibrary(ctx context.Context, user reading.UserID, lib Library) (LibraryID, error) {
	lib.ID = LibraryID(newID())
	if err := s.changeLibraries(ctx, user, appendLibrary(lib)); err != nil {
		return "", err
	}
	return lib.ID, nil
}

// UpdateLibrary replaces the library of ID lib.ID, in place.
func (s *ManageService) UpdateLibrary(ctx context.Context, user reading.UserID, lib Library) error {
	return s.changeLibraries(ctx, user, replaceLibrary(user, lib))
}

// CheckLibrary returns the error saving lib would: UpdateLibrary's, or
// CreateLibrary's when lib.ID is empty. It writes nothing.
func (s *ManageService) CheckLibrary(ctx context.Context, user reading.UserID, lib Library) error {
	change := replaceLibrary(user, lib)
	if lib.ID == "" {
		lib.ID = LibraryID(newID())
		change = appendLibrary(lib)
	}
	return s.tx(ctx, func(tx ManageStore) error {
		_, _, err := s.changed(ctx, tx, user, change)
		return err
	})
}

func appendLibrary(lib Library) func([]Library) ([]Library, error) {
	lib.Position = last
	return func(libs []Library) ([]Library, error) { return append(libs, lib), nil }
}

func replaceLibrary(user reading.UserID, lib Library) func([]Library) ([]Library, error) {
	return func(libs []Library) ([]Library, error) {
		i, err := libraryIndex(libs, user, lib.ID)
		if err != nil {
			return nil, err
		}
		lib.Position = libs[i].Position
		if lib.Group != libs[i].Group {
			lib.Position = last
		}
		libs[i] = lib
		return libs, nil
	}
}

func (s *ManageService) DeleteLibrary(ctx context.Context, user reading.UserID, id LibraryID) error {
	return s.changeLibraries(ctx, user, func(libs []Library) ([]Library, error) {
		i, err := libraryIndex(libs, user, id)
		if err != nil {
			return nil, err
		}
		return slices.Delete(libs, i, i+1), nil
	})
}

// changeLibraries reads the user's list, changes it, validates the result and
// writes it, in one transaction.
func (s *ManageService) changeLibraries(ctx context.Context, user reading.UserID, change func([]Library) ([]Library, error)) error {
	return s.tx(ctx, func(tx ManageStore) error {
		groups, libs, err := s.changed(ctx, tx, user, change)
		if err != nil {
			return err
		}
		// Both: the top-level numbering is shared by collections and groups.
		return write(ctx, tx, user, groups, libs)
	})
}

// write arranges groups and libs, then stores them.
func write(ctx context.Context, tx ManageStore, user reading.UserID, groups []Group, libs []Library) error {
	arrange(groups, libs)
	if err := tx.PutGroups(ctx, user, groups); err != nil {
		return err
	}
	return tx.PutLibraries(ctx, user, libs)
}

// changed returns the user's groups and collections, the collections changed
// by change and validated against the groups.
func (s *ManageService) changed(ctx context.Context, tx ManageStore, user reading.UserID, change func([]Library) ([]Library, error)) ([]Group, []Library, error) {
	groups, libs, err := groupsAndLibraries(ctx, tx, user)
	if err != nil {
		return nil, nil, err
	}
	if libs, err = change(libs); err != nil {
		return nil, nil, err
	}
	return groups, libs, ValidateLibraries(libs, groups, s.sources[user])
}

// Groups lists the user's groups, in position order.
func (s *ManageService) Groups(ctx context.Context, user reading.UserID) (groups []Group, err error) {
	err = s.tx(ctx, func(tx ManageStore) error {
		groups, err = tx.Groups(ctx, user)
		return err
	})
	return groups, err
}

// Group returns one of the user's groups; ErrNotFound for a missing or foreign one.
func (s *ManageService) Group(ctx context.Context, user reading.UserID, id GroupID) (Group, error) {
	groups, err := s.Groups(ctx, user)
	if err != nil {
		return Group{}, err
	}
	i, err := groupIndex(groups, user, id)
	if err != nil {
		return Group{}, err
	}
	return groups[i], nil
}

// CreateGroup appends g with a new ID.
func (s *ManageService) CreateGroup(ctx context.Context, user reading.UserID, g Group) (GroupID, error) {
	g.ID = GroupID(newID())
	if err := s.changeGroups(ctx, user, appendGroup(g)); err != nil {
		return "", ownError(err, g.ID)
	}
	return g.ID, nil
}

// ownError blanks the ID of err when it is a *GroupError about the new group
// of ID id, which the caller never saw: an error about the group it submitted
// then always carries that group's ID.
func ownError(err error, id GroupID) error {
	var e *GroupError
	if errors.As(err, &e) && e.ID == id {
		e.ID = ""
	}
	return err
}

// UpdateGroup replaces the group of ID g.ID, in place.
func (s *ManageService) UpdateGroup(ctx context.Context, user reading.UserID, g Group) error {
	return s.changeGroups(ctx, user, replaceGroup(user, g))
}

// CheckGroup returns the error saving g would: UpdateGroup's, or
// CreateGroup's when g.ID is empty. It writes nothing.
func (s *ManageService) CheckGroup(ctx context.Context, user reading.UserID, g Group) error {
	change := replaceGroup(user, g)
	var fresh GroupID
	if g.ID == "" {
		fresh = GroupID(newID())
		g.ID = fresh
		change = appendGroup(g)
	}
	return ownError(s.tx(ctx, func(tx ManageStore) error {
		_, _, err := s.changedGroups(ctx, tx, user, change)
		return err
	}), fresh)
}

func appendGroup(g Group) func([]Group, []Library) ([]Group, []Library, error) {
	g.Position = last
	return func(groups []Group, libs []Library) ([]Group, []Library, error) { return append(groups, g), libs, nil }
}

func replaceGroup(user reading.UserID, g Group) func([]Group, []Library) ([]Group, []Library, error) {
	return func(groups []Group, libs []Library) ([]Group, []Library, error) {
		i, err := groupIndex(groups, user, g.ID)
		if err != nil {
			return nil, nil, err
		}
		g.Position = groups[i].Position
		groups[i] = g
		return groups, libs, nil
	}
}

// DeleteGroup deletes the group; its collections stay, without a group.
func (s *ManageService) DeleteGroup(ctx context.Context, user reading.UserID, id GroupID) error {
	return s.changeGroups(ctx, user, func(groups []Group, libs []Library) ([]Group, []Library, error) {
		i, err := groupIndex(groups, user, id)
		if err != nil {
			return nil, nil, err
		}
		for j := range libs {
			if libs[j].Group == id {
				libs[j].Group, libs[j].Position = "", last
			}
		}
		return slices.Delete(groups, i, i+1), libs, nil
	})
}

// changeGroups reads the user's groups and collections, changes them,
// validates the result and writes it, in one transaction.
func (s *ManageService) changeGroups(ctx context.Context, user reading.UserID, change func([]Group, []Library) ([]Group, []Library, error)) error {
	return s.tx(ctx, func(tx ManageStore) error {
		groups, libs, err := s.changedGroups(ctx, tx, user, change)
		if err != nil {
			return err
		}
		return write(ctx, tx, user, groups, libs)
	})
}

// changedGroups returns the user's groups and collections changed by change,
// once validated.
func (s *ManageService) changedGroups(ctx context.Context, tx ManageStore, user reading.UserID, change func([]Group, []Library) ([]Group, []Library, error)) ([]Group, []Library, error) {
	groups, libs, err := groupsAndLibraries(ctx, tx, user)
	if err != nil {
		return nil, nil, err
	}
	if groups, libs, err = change(groups, libs); err != nil {
		return nil, nil, err
	}
	if err := ValidateGroups(groups, s.sources[user]); err != nil {
		return nil, nil, err
	}
	return groups, libs, ValidateLibraries(libs, groups, s.sources[user])
}

// groupsAndLibraries reads the user's groups and collections.
func groupsAndLibraries(ctx context.Context, tx ManageStore, user reading.UserID) ([]Group, []Library, error) {
	groups, err := tx.Groups(ctx, user)
	if err != nil {
		return nil, nil, err
	}
	libs, err := tx.Libraries(ctx, user)
	return groups, libs, err
}

// Direction is where Move shifts an item: towards the first place, or the last.
type Direction int

const (
	Up   Direction = -1
	Down Direction = 1
)

// MoveLibrary swaps the collection with its sibling in direction d: in its
// group, or at the top level among collections without a group and groups.
// At the edge nothing changes.
func (s *ManageService) MoveLibrary(ctx context.Context, user reading.UserID, id LibraryID, d Direction) error {
	return s.move(ctx, user, d, func(groups []Group, libs []Library) (*int, []*int, error) {
		i, err := libraryIndex(libs, user, id)
		if err != nil {
			return nil, nil, err
		}
		inGroup := hasGroup(groups, libs[i].Group)
		if !inGroup {
			return &libs[i].Position, topLevel(groups, libs), nil
		}
		var siblings []*int
		for j := range libs {
			if libs[j].Group == libs[i].Group {
				siblings = append(siblings, &libs[j].Position)
			}
		}
		return &libs[i].Position, siblings, nil
	})
}

// MoveGroup swaps the group with its top-level sibling in direction d.
// At the edge nothing changes.
func (s *ManageService) MoveGroup(ctx context.Context, user reading.UserID, id GroupID, d Direction) error {
	return s.move(ctx, user, d, func(groups []Group, libs []Library) (*int, []*int, error) {
		i, err := groupIndex(groups, user, id)
		if err != nil {
			return nil, nil, err
		}
		return &groups[i].Position, topLevel(groups, libs), nil
	})
}

// topLevel returns the positions of the groups and of the collections without a group.
func topLevel(groups []Group, libs []Library) []*int {
	var ps []*int
	for j := range groups {
		ps = append(ps, &groups[j].Position)
	}
	for j := range libs {
		if !hasGroup(groups, libs[j].Group) {
			ps = append(ps, &libs[j].Position)
		}
	}
	return ps
}

func hasGroup(groups []Group, id GroupID) bool {
	return slices.ContainsFunc(groups, func(g Group) bool { return g.ID == id })
}

// move arranges the user's groups and collections, then swaps the position of
// the item pick returns with its sibling's at position+d, if any. It does not
// validate: a stored state that is invalid can still be reordered.
func (s *ManageService) move(ctx context.Context, user reading.UserID, d Direction, pick func([]Group, []Library) (*int, []*int, error)) error {
	return s.tx(ctx, func(tx ManageStore) error {
		groups, libs, err := groupsAndLibraries(ctx, tx, user)
		if err != nil {
			return err
		}
		arrange(groups, libs) // reorders the slices: pick after it
		self, siblings, err := pick(groups, libs)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(siblings, func(p *int) bool { return *p == *self+int(d) }); i >= 0 {
			*siblings[i], *self = *self, *siblings[i]
		}
		return write(ctx, tx, user, groups, libs)
	})
}

// Order returns the user's top-level items in display order.
func (s *ManageService) Order(ctx context.Context, user reading.UserID) (items []OrderItem, err error) {
	err = s.tx(ctx, func(tx ManageStore) error {
		groups, libs, err := groupsAndLibraries(ctx, tx, user)
		if err != nil {
			return err
		}
		docs, states, err := liveDocuments(ctx, tx, user)
		if err != nil {
			return err
		}
		items = displayTree(libs, groups, docs, states)
		return nil
	})
	return items, err
}

func groupIndex(groups []Group, user reading.UserID, id GroupID) (int, error) {
	i := slices.IndexFunc(groups, func(g Group) bool { return g.ID == id })
	if i < 0 {
		return 0, fmt.Errorf("group %s of user %s: %w", id, user, ErrNotFound)
	}
	return i, nil
}

func libraryIndex(libs []Library, user reading.UserID, id LibraryID) (int, error) {
	i := slices.IndexFunc(libs, func(l Library) bool { return l.ID == id })
	if i < 0 {
		return 0, fmt.Errorf("library %s of user %s: %w", id, user, ErrNotFound)
	}
	return i, nil
}

// PreviewDoc is a document of a library preview.
type PreviewDoc struct {
	Doc   Document
	State reading.State
	// Progress is how far a document being read is, from 0 to 1; HasProgress
	// is false when its file's spine is unknown.
	Progress    float64
	HasProgress bool
}

// LibraryPreview is what the devices get of a library: its members, in rank order.
type LibraryPreview struct {
	Documents []PreviewDoc
	Matching  int // the documents that pass the filters, before the maximum
}

// Preview returns lib's members, computed as for the manifest.
func (s *ManageService) Preview(ctx context.Context, user reading.UserID, lib Library) (p LibraryPreview, err error) {
	err = s.tx(ctx, func(tx ManageStore) error {
		docs, states, err := liveDocuments(ctx, tx, user)
		if err != nil {
			return err
		}
		p, err = preview(ctx, tx, lib, docs, states)
		return err
	})
	return p, err
}

func preview(ctx context.Context, tx SyncStore, lib Library, docs []Document, states map[reading.DocumentID]reading.State) (LibraryPreview, error) {
	var p LibraryPreview
	unlimited := lib
	unlimited.Max = 0
	p.Matching = len(Members(unlimited, docs, states))
	byID := map[reading.DocumentID]Document{}
	for _, d := range docs {
		byID[d.ID] = d
	}
	for _, id := range Members(lib, docs, states) {
		pd := PreviewDoc{Doc: byID[id], State: states[id]}
		if pos := pd.State.Position(); pd.State.Status() == reading.Reading {
			sp, err := tx.Spine(ctx, pos.File())
			if err != nil {
				return LibraryPreview{}, err
			}
			if len(sp.Docs) > 0 {
				pd.Progress, pd.HasProgress = sp.Percent(pos), true
			}
		}
		p.Documents = append(p.Documents, pd)
	}
	return p, nil
}

// CollectionPreview is a collection of a group's preview, and its members.
type CollectionPreview struct {
	Library Library
	LibraryPreview
}

// PreviewGroup returns the collections of g, saved or not, as the devices would get them.
func (s *ManageService) PreviewGroup(ctx context.Context, user reading.UserID, g Group) (cs []CollectionPreview, err error) {
	if g.ID == "" {
		g.ID = GroupID(newID()) // else the collections without a group would be its own
	}
	err = s.tx(ctx, func(tx ManageStore) error {
		libs, err := tx.Libraries(ctx, user)
		if err != nil {
			return err
		}
		libs = slices.DeleteFunc(libs, func(l Library) bool { return l.Group != g.ID })
		docs, states, err := liveDocuments(ctx, tx, user)
		if err != nil {
			return err
		}
		// Expanded as the manifest does, previewed in manifest order.
		for _, lib := range Expand(libs, []Group{g}, docs, states) {
			p, err := preview(ctx, tx, lib, docs, states)
			if err != nil {
				return err
			}
			cs = append(cs, CollectionPreview{lib, p})
		}
		return nil
	})
	return cs, err
}

// Suggestions are the distinct labels, authors and series of a user's live
// documents, sorted ignoring case and accents: what the forms' filters complete.
// Values differing only by case or accents stay apart, as the filters match exactly.
type Suggestions struct {
	Labels, Authors, Series []Suggestion
}

// Suggestion is a value and the sources whose documents carry it, sorted.
type Suggestion struct {
	Value   string
	Sources []string
}

func (s *ManageService) Suggestions(ctx context.Context, user reading.UserID) (sg Suggestions, err error) {
	err = s.tx(ctx, func(tx ManageStore) error {
		docs, _, err := liveDocuments(ctx, tx, user)
		if err != nil {
			return err
		}
		var labels, authors, series []Suggestion
		for _, d := range docs {
			for _, v := range d.Labels {
				labels = append(labels, Suggestion{v, []string{d.Source}})
			}
			for _, v := range d.Authors {
				authors = append(authors, Suggestion{v, []string{d.Source}})
			}
			series = append(series, Suggestion{d.Series, []string{d.Source}})
		}
		sg = Suggestions{Labels: distinct(labels), Authors: distinct(authors), Series: distinct(series)}
		return nil
	})
	return sg, err
}

// distinct sorts vs by Fold, then exactly, and merges equal values, their
// sources joined; empty values are dropped.
func distinct(vs []Suggestion) []Suggestion {
	slices.SortStableFunc(vs, func(a, b Suggestion) int {
		return cmp.Or(cmp.Compare(Fold(a.Value), Fold(b.Value)), cmp.Compare(a.Value, b.Value))
	})
	var out []Suggestion
	for _, v := range vs {
		switch {
		case v.Value == "":
		case len(out) > 0 && out[len(out)-1].Value == v.Value:
			last := &out[len(out)-1]
			if !slices.Contains(last.Sources, v.Sources[0]) {
				last.Sources = append(last.Sources, v.Sources[0])
				slices.Sort(last.Sources)
			}
		default:
			out = append(out, v)
		}
	}
	return out
}
