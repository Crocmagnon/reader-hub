package readeck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
	"github.com/Crocmagnon/reader-hub/internal/lib/articlebook"
)

// Client talks to a Readeck instance; it implements hub.Source.
type Client struct {
	Translator
	base, token string
	hc          *http.Client
}

// New returns a client for the Readeck at baseURL; hc nil means http.DefaultClient.
func New(baseURL, token string, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{base: strings.TrimSuffix(baseURL, "/"), token: token, hc: hc}
}

// Name is the source name of the documents a Client returns.
const Name = "readeck"

func (c *Client) Name() string { return Name }

// do sends a request and returns the response of a 2xx status; the caller closes its body.
func (c *Client) do(ctx context.Context, method, path, accept string, body any) (*http.Response, error) {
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
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_ = resp.Body.Close()
		return nil, statusError{method, path, resp.StatusCode}
	}
	return resp, nil
}

type statusError struct {
	method, path string
	code         int
}

func (e statusError) Error() string {
	return fmt.Sprintf("readeck %s %s: status %d", e.method, e.path, e.code)
}

func (c *Client) getJSON(ctx context.Context, path string, v any) error {
	resp, err := c.do(ctx, http.MethodGet, path, "application/json", nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("readeck GET %s: %w", path, err)
	}
	return nil
}

func bookmarkPath(id string) string { return "/api/bookmarks/" + url.PathEscape(id) }

func (c *Client) Changes(ctx context.Context, since time.Time) ([]hub.Change, error) {
	path := "/api/bookmarks/sync"
	if !since.IsZero() {
		path += "?" + url.Values{"since": {since.UTC().Format(time.RFC3339Nano)}}.Encode()
	}
	var raw []struct {
		ID   string    `json:"id"`
		Time time.Time `json:"time"` // RFC 3339, strictly
		Type string    `json:"type"`
	}
	if err := c.getJSON(ctx, path, &raw); err != nil {
		return nil, err
	}
	out := make([]hub.Change, 0, len(raw))
	for _, r := range raw {
		if r.Type != "update" && r.Type != "delete" {
			// A newer Readeck must not block polling until reader-hub is upgraded.
			slog.Warn("readeck sync: skipping entry of unknown type", "bookmark", r.ID, "type", r.Type)
			continue
		}
		out = append(out, hub.Change{ID: r.ID, Time: r.Time, Deleted: r.Type == "delete"})
	}
	return out, nil
}

func (c *Client) Item(ctx context.Context, id string) (hub.Item, error) {
	var b struct {
		ID           string    `json:"id"`
		Loaded       bool      `json:"loaded"`
		HasArticle   bool      `json:"has_article"`
		IsArchived   bool      `json:"is_archived"`
		ReadProgress int       `json:"read_progress"`
		Title        string    `json:"title"`
		SiteName     string    `json:"site_name"`
		Authors      []string  `json:"authors"`
		Lang         string    `json:"lang"`
		Description  string    `json:"description"`
		Labels       []string  `json:"labels"`
		Created      time.Time `json:"created"`
	}
	if err := c.getJSON(ctx, bookmarkPath(id), &b); err != nil {
		var se statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			err = fmt.Errorf("%w: %w", hub.ErrNotFound, err)
		}
		return hub.Item{}, err
	}
	return hub.Item{
		ID: b.ID, Title: b.Title, Site: b.SiteName, Lang: b.Lang, Description: b.Description,
		Authors: b.Authors, Labels: b.Labels, Created: b.Created,
		Readable: b.Loaded && b.HasArticle,
		Raw:      EncodeRaw(b.IsArchived, b.ReadProgress),
	}, nil
}

// File renders the bookmark's article as an EPUB, with its images; the caller closes it.
func (c *Client) File(ctx context.Context, id string) (io.ReadCloser, error) {
	var b struct {
		Title       string     `json:"title"`
		SiteName    string     `json:"site_name"`
		Authors     []string   `json:"authors"`
		Lang        string     `json:"lang"`
		Description string     `json:"description"`
		URL         string     `json:"url"`
		ReadingTime int        `json:"reading_time"`
		Published   *time.Time `json:"published"`
	}
	if err := c.getJSON(ctx, bookmarkPath(id), &b); err != nil {
		return nil, err
	}
	resp, err := c.do(ctx, http.MethodGet, bookmarkPath(id)+"/article", "text/html", nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	html, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("readeck GET %s/article: %w", bookmarkPath(id), err)
	}
	a := articlebook.Article{
		ID: "urn:reader-hub:readeck:" + id, Title: b.Title, Site: b.SiteName, URL: b.URL, Lang: b.Lang,
		Description: b.Description, Authors: b.Authors, ReadingTime: b.ReadingTime, HTML: string(html),
	}
	if b.Published != nil {
		a.Date = *b.Published
	}
	book, err := articlebook.Build(ctx, a, c.fetchImage, articlebook.Limits{})
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(book)), nil
}

// Push sends the fields of target that differ from confirmed.
func (c *Client) Push(ctx context.Context, id string, confirmed, target upstream.Raw) error {
	p := Patch(confirmed, target)
	body := struct {
		Progress   *int    `json:"read_progress,omitempty"`
		Archived   *bool   `json:"is_archived,omitempty"`
		ReadAnchor *string `json:"read_anchor,omitempty"`
	}{p.Progress, p.Archived, p.ReadAnchor}
	resp, err := c.do(ctx, http.MethodPatch, bookmarkPath(id), "application/json", body)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

// SaveURL creates a bookmark of u, without labels. A 400 or 422, a fault of
// the link, is wrapped in hub.ErrRejected: sending u again would fail. Any
// other error, a bad token included, may pass later.
func (c *Client) SaveURL(ctx context.Context, u string) error {
	resp, err := c.do(ctx, http.MethodPost, "/api/bookmarks", "application/json", struct {
		URL string `json:"url"`
	}{u})
	var se statusError
	if errors.As(err, &se) && (se.code == http.StatusBadRequest || se.code == http.StatusUnprocessableEntity) {
		return fmt.Errorf("%w: %w", hub.ErrRejected, err)
	}
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}
