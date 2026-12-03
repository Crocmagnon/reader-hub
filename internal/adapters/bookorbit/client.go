package bookorbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

var (
	_ hub.Source = (*Client)(nil)
	_ hub.Lister = (*Client)(nil)
)

// pageSize is the catalogue listing's page; 200 is BookOrbit's maximum. A var for tests.
var pageSize = 200

var errUnauthorized = errors.New("bookorbit refused the API key (expired, revoked or disabled?)")

// Client talks to a BookOrbit instance; it implements hub.Source and hub.Lister.
// Each cycle lists the whole catalogue once (Changes); Item, File, Push and IDs
// answer from that listing.
type Client struct {
	Translator
	base, token string
	hc          *http.Client
	cards       map[string]card // the last listing; nil before one succeeds
}

// New returns a client for BookOrbit at baseURL; hc nil means http.DefaultClient.
func New(baseURL, token string, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{base: strings.TrimSuffix(baseURL, "/") + "/api/v1", token: token, hc: hc}
}

// Name is the source name of the documents a Client returns.
const Name = "bookorbit"

func (c *Client) Name() string { return Name }

// send sends a request and returns a 2xx response; the caller closes its body.
func (c *Client) send(ctx context.Context, method, path string, body any) (*http.Response, error) {
	if body == nil {
		return c.sendRaw(ctx, method, path, nil, "")
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return c.sendRaw(ctx, method, path, bytes.NewReader(b), "application/json")
}

// sendRaw is send with an already encoded body of the given content type.
func (c *Client) sendRaw(ctx context.Context, method, path string, rd io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if rd != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, errUnauthorized
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 200)) // e.g. a 403 API_KEY_READ_ONLY
		return nil, fmt.Errorf("bookorbit %s %s: status %d: %s", method, path, resp.StatusCode, msg)
	}
	return resp, nil
}

// do sends a request and decodes its JSON answer into out, when not nil.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	resp, err := c.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("bookorbit %s %s: %w", method, path, err)
		}
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// Changes lists the whole catalogue and returns every book, undated: the cursor
// never moves and since is ignored. A book deleted or added while paging shifts
// BookOrbit's offsets, so the listing fails rather than miss a book.
func (c *Client) Changes(ctx context.Context, _ time.Time) ([]hub.Change, error) {
	c.cards = nil
	cards, order, pages, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	// A deletion and an addition while paging keep the total and the count, yet
	// skip a book: a second listing must give the same books.
	// ponytail: doubles the listing requests on catalogues over one page (200
	// books); a cheaper check when that costs too much.
	if pages > 1 {
		again, _, _, err := c.list(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(slices.Sorted(maps.Keys(cards)), slices.Sorted(maps.Keys(again))) {
			return nil, errors.New("bookorbit: catalogue changed while listing (a second listing gave other books)")
		}
	}
	out := make([]hub.Change, len(order))
	for i, id := range order {
		out[i] = hub.Change{ID: id}
	}
	c.cards = cards
	return out, nil
}

// list pages through the catalogue once; order is the listing order. It fails
// when any page's total differs from page 0's, or the books collected from it.
func (c *Client) list(ctx context.Context) (cards map[string]card, order []string, pages int, err error) {
	cards = map[string]card{}
	total := -1
	for {
		body := map[string]any{
			"sort":       []map[string]string{{"field": "addedAt", "dir": "asc"}},
			"pagination": map[string]int{"page": pages, "size": pageSize},
		}
		pages++
		var r struct {
			Items []card `json:"items"`
			Total int    `json:"total"`
		}
		if err := c.do(ctx, http.MethodPost, "/books/query", body, &r); err != nil {
			return nil, nil, 0, err
		}
		if total == -1 {
			total = r.Total
		} else if r.Total != total {
			return nil, nil, 0, fmt.Errorf("bookorbit: catalogue changed while listing (%d books reported, then %d)", total, r.Total)
		}
		for _, b := range r.Items {
			id := strconv.FormatInt(b.ID, 10)
			if _, seen := cards[id]; !seen {
				order = append(order, id)
			}
			cards[id] = b
		}
		// The total bounds the pages too: a server ignoring the page cannot loop
		// forever (the count check below then fails).
		if len(r.Items) < pageSize || pages*pageSize >= total {
			break
		}
	}
	if len(cards) != total {
		return nil, nil, 0, fmt.Errorf("bookorbit: catalogue changed while listing (%d books listed, %d reported)", len(cards), total)
	}
	return cards, order, pages, nil
}

func (c *Client) card(id string) (card, error) {
	if c.cards == nil {
		return card{}, errors.New("bookorbit: catalogue not listed")
	}
	b, ok := c.cards[id]
	if !ok {
		return card{}, fmt.Errorf("%w: bookorbit book %s not in the catalogue", hub.ErrNotFound, id)
	}
	return b, nil
}

func primary(b card) (bookFile, bool) {
	i := slices.IndexFunc(b.Files, func(f bookFile) bool { return f.Role == "primary" })
	if i < 0 {
		return bookFile{}, false
	}
	return b.Files[i], true
}

// readable tells whether the book's primary file is a present EPUB: card
// progress is the primary file's, so another primary would echo the wrong file.
func readable(b card) bool {
	f, ok := primary(b)
	return ok && b.Status == "present" && strings.EqualFold(f.Format, "epub")
}

func (c *Client) Item(_ context.Context, id string) (hub.Item, error) {
	b, err := c.card(id)
	if err != nil {
		return hub.Item{}, err
	}
	it := hub.Item{
		ID: id, Title: b.Title, Authors: b.Authors, Labels: b.Tags, Lang: b.Language,
		Created: b.AddedAt, Readable: readable(b), Raw: rawOf(b),
	}
	if b.SeriesName != nil {
		it.Series = *b.SeriesName
	}
	if b.SeriesIndex != nil {
		// ponytail: "2.10" and "2.1" collapse to the same float (BookOrbit orders
		// segment-wise); an unparsable label is 0, never an error. Compare segments if it matters.
		it.SeriesIndex, _ = strconv.ParseFloat(*b.SeriesIndex, 64)
	}
	// ponytail: a file replaced by one of exactly the same size keeps its old
	// version until its size changes; the book detail's contentVersion (one
	// request per book) would catch it.
	if f, ok := primary(b); ok {
		it.FileTag = strconv.FormatInt(f.ID, 10) + ":"
		if f.SizeBytes != nil {
			it.FileTag += strconv.FormatInt(*f.SizeBytes, 10)
		}
	}
	return it, nil
}

// File downloads the book's primary file; the caller closes it.
func (c *Client) File(ctx context.Context, id string) (io.ReadCloser, error) {
	b, err := c.card(id)
	if err != nil {
		return nil, err
	}
	f, ok := primary(b)
	if !ok {
		return nil, fmt.Errorf("bookorbit book %s has no primary file", id)
	}
	resp, err := c.send(ctx, http.MethodGet, fmt.Sprintf("/books/files/%d/download", f.ID), nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Push sets the book's status, or writes its progress and then, when the book
// held a manual read or unread, leaves it for "reading": BookOrbit keeps a manual
// unread set after a completed read against small progress.
func (c *Client) Push(ctx context.Context, id string, confirmed, target upstream.Raw) error {
	b, err := c.card(id)
	if err != nil {
		return err
	}
	status := func(s string) error {
		return c.do(ctx, http.MethodPatch, "/books/"+id+"/status", map[string]string{"status": s}, nil)
	}
	if target == "read" || target == "unread" {
		return status(string(target))
	}
	pct, ok := percent(target)
	if !ok {
		return fmt.Errorf("bookorbit: cannot push %q", target)
	}
	// ponytail: the percentage was computed on the EPUB and must not land on
	// another file, so the entry stays queued and the poll fails every minute
	// (healthcheck red) until the book is readable again: fix the library's
	// formatPriority or the file in BookOrbit.
	if !readable(b) {
		return fmt.Errorf("bookorbit book %s: progress not pushed, its primary file is not a present EPUB", id)
	}
	f, _ := primary(b)
	var r struct {
		Results []struct {
			Status string `json:"status"`
		} `json:"results"`
	}
	write := map[string]any{"writes": []map[string]any{{"fileId": f.ID, "percentage": pct}}}
	if err := c.do(ctx, http.MethodPut, "/reading-progress", write, &r); err != nil {
		return err
	}
	if len(r.Results) != 1 || r.Results[0].Status != "saved" {
		return fmt.Errorf("bookorbit book %s: progress not saved: %+v", id, r.Results)
	}
	if confirmed == "read" || confirmed == "unread" {
		return status("reading")
	}
	return nil
}

// IDs lists every book of the last listing, readable or not.
func (c *Client) IDs(context.Context) ([]string, error) {
	if c.cards == nil {
		return nil, errors.New("bookorbit: catalogue not listed")
	}
	return slices.Sorted(maps.Keys(c.cards)), nil
}

// Libraries lists the libraries the API key can see.
func (c *Client) Libraries(ctx context.Context) ([]importing.Library, error) {
	var raw []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := c.do(ctx, http.MethodGet, "/libraries", nil, &raw); err != nil {
		return nil, err
	}
	libs := make([]importing.Library, len(raw))
	for i, l := range raw {
		libs[i] = importing.Library{ID: importing.LibraryID(l.ID), Name: l.Name}
	}
	return libs, nil
}

// Upload streams r into the library as a book file called name.
func (c *Client) Upload(ctx context.Context, lib importing.LibraryID, name string, r io.Reader) error {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreateFormFile("file", name)
		if err == nil {
			_, err = io.Copy(part, r)
		}
		if err == nil {
			err = mw.Close()
		}
		_ = pw.CloseWithError(err) // nil closes normally
	}()
	resp, err := c.sendRaw(ctx, http.MethodPost, fmt.Sprintf("/libraries/%d/upload", lib), pr, mw.FormDataContentType())
	_ = pr.CloseWithError(err) // unblocks the writer when the request ended early
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}
