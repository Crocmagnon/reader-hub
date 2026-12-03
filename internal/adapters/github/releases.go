// Package github reads a repository's releases from the GitHub REST API; it
// implements firmware.Releases.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
)

const (
	maxReleaseSize = 1 << 20
	// latestTimeout bounds the release query, body included; the asset download
	// is bounded by the domain.
	latestTimeout = 30 * time.Second
)

// Releases reads one repository's releases.
type Releases struct {
	api, repo string
	maxAsset  int64
	hc        *http.Client
}

var _ firmware.Releases = (*Releases)(nil)

// New returns the releases of repo ("owner/name") from the API at apiURL
// (https://api.github.com in production), whose assets are cut past maxAsset
// bytes. hc follows redirects, as its default policy does.
func New(apiURL, repo string, maxAsset int64, hc *http.Client) *Releases {
	return &Releases{api: strings.TrimSuffix(apiURL, "/"), repo: repo, maxAsset: maxAsset, hc: hc}
}

// Latest returns the newest published release; a repository without one is
// firmware.ErrNoFirmware.
func (r *Releases) Latest(ctx context.Context) (firmware.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, latestTimeout)
	defer cancel()
	resp, err := r.get(ctx, r.api+"/repos/"+r.repo+"/releases/latest", "application/vnd.github+json")
	if err != nil {
		return firmware.Release{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseSize)).Decode(&rel); err != nil {
		return firmware.Release{}, fmt.Errorf("%w: github latest release of %s: %w", firmware.ErrUpstream, r.repo, err)
	}
	out := firmware.Release{Tag: rel.TagName}
	for _, a := range rel.Assets {
		out.Assets = append(out.Assets, firmware.Asset{Name: a.Name, URL: a.URL})
	}
	return out, nil
}

// Download returns the asset's content, cut with an error past maxAsset.
func (r *Releases) Download(ctx context.Context, a firmware.Asset) (io.ReadCloser, error) {
	resp, err := r.get(ctx, a.URL, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > r.maxAsset {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: %s: %d bytes, over %d", firmware.ErrUpstream, a.Name, resp.ContentLength, r.maxAsset)
	}
	return http.MaxBytesReader(nil, resp.Body, r.maxAsset), nil
}

// get returns the response of a 2xx status; the caller closes its body.
func (r *Releases) get(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	resp, err := r.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", firmware.ErrUpstream, err)
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	_ = resp.Body.Close()
	kind := firmware.ErrUpstream
	if resp.StatusCode == http.StatusNotFound {
		kind = firmware.ErrNoFirmware
	}
	return nil, fmt.Errorf("%w: GET %s: status %d", kind, url, resp.StatusCode)
}
