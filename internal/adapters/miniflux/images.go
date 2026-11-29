package miniflux

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// maxImageBytes caps one image; the per-entry budget is the EPUB builder's.
const maxImageBytes = 2 << 20

var errLocalAddress = errors.New("refusing to dial a local address")

// cgnat is 100.64.0.0/10 (carrier-grade NAT, Tailscale).
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// newImageFetcher fetches entry images from the Internet and from Miniflux at
// apiURL, never from any other local address. Image URLs under publicURL
// (Miniflux's BASE_URL, empty when none) are fetched from apiURL instead.
func newImageFetcher(timeout time.Duration, apiURL, publicURL string) func(ctx context.Context, url string) ([]byte, string, error) {
	allowed := allowedHostPort(apiURL)
	plain := &net.Dialer{}
	guarded := &net.Dialer{Control: refuseLocal}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy: nil,
			// Checking the dialled IP covers redirects and DNS rebinding.
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr == allowed {
					return plain.DialContext(ctx, network, addr)
				}
				return guarded.DialContext(ctx, network, addr)
			},
		},
	}
	return func(ctx context.Context, rawURL string) ([]byte, string, error) {
		rawURL = rewriteImageURL(rawURL, apiURL, publicURL)
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, "", err
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, "", fmt.Errorf("image %s: scheme %q not allowed", rawURL, u.Scheme)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("image %s: status %d", rawURL, resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
		if err != nil {
			return nil, "", err
		}
		if len(data) > maxImageBytes {
			return nil, "", fmt.Errorf("image %s: larger than %d bytes", rawURL, maxImageBytes)
		}
		switch mt := http.DetectContentType(data); mt {
		case "image/jpeg", "image/png", "image/gif", "image/webp":
			return data, mt, nil
		default:
			return nil, "", fmt.Errorf("image %s: media type %q not allowed", rawURL, mt)
		}
	}
}

// rewriteImageURL maps a URL under publicURL to the same path and query under apiURL.
func rewriteImageURL(u, apiURL, publicURL string) string {
	pub := strings.TrimSuffix(publicURL, "/")
	if pub == "" || (u != pub && !strings.HasPrefix(u, pub+"/")) {
		return u
	}
	return strings.TrimSuffix(apiURL, "/") + strings.TrimPrefix(u, pub)
}

// allowedHostPort is apiURL's host:port as the transport dials it, with the
// scheme's default port when apiURL has none.
func allowedHostPort(apiURL string) string {
	u, err := url.Parse(apiURL)
	if err != nil {
		return ""
	}
	if u.Port() != "" {
		return u.Host
	}
	port := "80"
	if u.Scheme == "https" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

func refuseLocal(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || cgnat.Contains(ip) || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("%w: %s", errLocalAddress, ip)
	}
	return nil
}
