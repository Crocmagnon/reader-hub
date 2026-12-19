package miniflux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
	"github.com/Crocmagnon/reader-hub/internal/lib/articlebook"
)

var (
	_ hub.Source = (*Client)(nil)
	_ hub.Lister = (*Client)(nil)
)

// pageSize is the change listing's page; Miniflux caps limit at 1000. A var for tests.
var pageSize = 250

// maxIDs is the most entry IDs Miniflux returns in one request (MaxEntryIDsLimit).
const maxIDs = 10000

// Client talks to a Miniflux instance; it implements hub.Source and hub.Lister.
type Client struct {
	Translator
	base, token string
	hc          *http.Client
	fetch       articlebook.FetchImage
}

// New returns a client for the Miniflux API at baseURL. publicURL is Miniflux's
// BASE_URL, under which its media proxy URLs point; hc nil means http.DefaultClient.
func New(baseURL, publicURL, token string, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	timeout := hc.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	return &Client{
		base: strings.TrimSuffix(baseURL, "/"), token: token, hc: hc,
		fetch: newImageFetcher(timeout, baseURL, publicURL),
	}
}

// Name is the source name of the documents a Client returns.
const Name = "miniflux"

func (c *Client) Name() string { return Name }

type statusError struct {
	method, path string
	code         int
}

func (e statusError) Error() string {
	return fmt.Sprintf("miniflux %s %s: status %d", e.method, e.path, e.code)
}

// do sends a request, decodes a 2xx JSON answer into out (when not nil) and
// returns the response headers.
func (c *Client) do(ctx context.Context, method, path string, body, out any) (http.Header, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Auth-Token", c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, statusError{method, path, resp.StatusCode}
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return nil, fmt.Errorf("miniflux %s %s: %w", method, path, err)
		}
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Header, nil
}

// Changes pages by ID inside the changed_after window, so ties on changed_at
// cannot make it skip an entry. Every Time is the first page's Date (Miniflux's
// clock, whole seconds): the cursor moves to the moment the listing began, no further.
func (c *Client) Changes(ctx context.Context, since time.Time) ([]hub.Change, error) {
	q := url.Values{"order": {"id"}, "direction": {"asc"}, "limit": {strconv.Itoa(pageSize)}}
	if since.IsZero() {
		q.Set("status", "unread")
	} else {
		q.Set("changed_after", strconv.FormatInt(since.Unix(), 10))
	}
	var out []hub.Change
	var start time.Time
	for {
		var page struct {
			Entries []struct {
				ID int64 `json:"id"`
			} `json:"entries"`
		}
		h, err := c.do(ctx, http.MethodGet, "/v1/entries?"+q.Encode(), nil, &page)
		if err != nil {
			return nil, err
		}
		if start.IsZero() {
			if start, err = http.ParseTime(h.Get("Date")); err != nil {
				return nil, fmt.Errorf("miniflux GET /v1/entries: Date header %q: %w", h.Get("Date"), err)
			}
		}
		for _, e := range page.Entries {
			out = append(out, hub.Change{ID: strconv.FormatInt(e.ID, 10), Time: start})
		}
		if len(page.Entries) < pageSize {
			return out, nil
		}
		last := page.Entries[len(page.Entries)-1].ID
		if prev, _ := strconv.ParseInt(q.Get("after_entry_id"), 10, 64); last <= prev {
			return nil, fmt.Errorf("miniflux GET /v1/entries: page ends at entry %d, not after %d", last, prev)
		}
		q.Set("after_entry_id", strconv.FormatInt(last, 10))
	}
}

func (c *Client) entry(ctx context.Context, id string) (entry, error) {
	var e entry
	if _, err := c.do(ctx, http.MethodGet, "/v1/entries/"+url.PathEscape(id), nil, &e); err != nil {
		var se statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			err = fmt.Errorf("%w: %w", hub.ErrNotFound, err)
		}
		return entry{}, err
	}
	return e, nil
}

func (c *Client) Item(ctx context.Context, id string) (hub.Item, error) {
	e, err := c.entry(ctx, id)
	if err != nil {
		return hub.Item{}, err
	}
	it := hub.Item{
		ID: strconv.FormatInt(e.ID, 10), Title: e.Title, Site: e.Feed.Title, Lang: e.Language,
		Created: e.CreatedAt, Readable: true, Raw: upstream.Raw(e.Status),
	}
	if e.Author != "" {
		it.Authors = []string{e.Author}
	}
	if e.Feed.Category.Title != "" {
		it.Labels = []string{e.Feed.Category.Title}
	}
	return it, nil
}

// File builds the entry's EPUB; the caller closes it.
func (c *Client) File(ctx context.Context, id string) (io.ReadCloser, error) {
	e, err := c.entry(ctx, id)
	if err != nil {
		return nil, err
	}
	b, err := articlebook.Build(ctx, e.article(), c.fetch, limits)
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

// Push sets the entry's status to target. Miniflux answers 204 for unknown IDs too.
func (c *Client) Push(ctx context.Context, id string, _, target upstream.Raw) error {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return fmt.Errorf("miniflux entry ID %q: %w", id, err)
	}
	body := struct {
		EntryIDs []int64 `json:"entry_ids"`
		Status   string  `json:"status"`
	}{[]int64{n}, string(target)}
	_, err = c.do(ctx, http.MethodPut, "/v1/entries", body, nil)
	return err
}

// IDs lists every entry ID in one request. This route pages by offset only, so
// more entries than one page is an error rather than a partial list.
func (c *Client) IDs(ctx context.Context) ([]string, error) {
	var r struct {
		Total    int     `json:"total"`
		EntryIDs []int64 `json:"entry_ids"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/v1/entries/ids?limit="+strconv.Itoa(maxIDs), nil, &r); err != nil {
		return nil, err
	}
	if r.Total != len(r.EntryIDs) {
		return nil, fmt.Errorf("miniflux holds %d entries, more than one page of %d", r.Total, maxIDs)
	}
	ids := make([]string, len(r.EntryIDs))
	for i, id := range r.EntryIDs {
		ids[i] = strconv.FormatInt(id, 10)
	}
	return ids, nil
}
