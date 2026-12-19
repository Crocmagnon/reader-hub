package readeck

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/lib/articlebook"
)

// maxImageBytes caps the raw size of one image: Build reencodes before applying its own caps.
const maxImageBytes = 16 << 20

// fetchImage downloads an image of an article from this Readeck, with its token.
// Only /bm/ paths are fetched, whatever the host of rawURL: Readeck writes its own
// public URL there, which may not be the one reader-hub reaches it at.
func (c *Client) fetchImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", err
	}
	// A path with percent-encoding or dot segments could be resolved outside /bm/ downstream.
	if !strings.HasPrefix(u.Path, "/bm/") || u.EscapedPath() != u.Path || path.Clean(u.Path) != u.Path {
		return nil, "", fmt.Errorf("image %s: only clean /bm/ paths are fetched", u.Redacted())
	}
	target := u.Path
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	resp, err := c.do(ctx, http.MethodGet, target, "image/*", nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, "", fmt.Errorf("image %s: %w", u.Redacted(), err)
	}
	if _, ok := articlebook.ImageExt[mt]; !ok {
		return nil, "", fmt.Errorf("image %s: media type %q not allowed", u.Redacted(), mt)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxImageBytes {
		return nil, "", fmt.Errorf("image %s: larger than %d bytes", u.Redacted(), maxImageBytes)
	}
	return data, mt, nil
}
