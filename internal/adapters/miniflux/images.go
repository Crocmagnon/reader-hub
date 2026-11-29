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

// imageExt maps the media types an EPUB may embed to their file extension.
var imageExt = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/gif":  "gif",
	"image/webp": "webp",
}

var errLocalAddress = errors.New("refusing to dial a local address")

// refusedPrefixes are refused outright: "this network", CGNAT (Tailscale), benchmarking,
// reserved, IETF protocol assignments, Teredo, site-local, NAT64 and 6to4 (the last
// three because they can embed a local IPv4 address).
var refusedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("fec0::/10"),
}

// newImageFetcher fetches entry images from the Internet and from Miniflux at
// apiURL, never from any other local address. Image URLs under publicURL
// (Miniflux's BASE_URL, empty when none) are fetched from apiURL instead.
func newImageFetcher(timeout time.Duration, apiURL, publicURL string) fetchImage {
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
		u, err := url.Parse(rewriteImageURL(rawURL, apiURL, publicURL))
		if err != nil {
			return nil, "", err
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, "", fmt.Errorf("image %s: scheme %q not allowed", u.Redacted(), u.Scheme)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("image %s: status %d", u.Redacted(), resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
		if err != nil {
			return nil, "", err
		}
		if len(data) > maxImageBytes {
			return nil, "", fmt.Errorf("image %s: larger than %d bytes", u.Redacted(), maxImageBytes)
		}
		mt := http.DetectContentType(data)
		if _, ok := imageExt[mt]; !ok {
			return nil, "", fmt.Errorf("image %s: media type %q not allowed", u.Redacted(), mt)
		}
		return data, mt, nil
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

// refuseLocal refuses the IP being dialled when it is local: special ranges,
// and the host's own addresses and on-link subnets, read at each dial because
// IPv6 privacy addresses rotate. Those would reach services bound to 0.0.0.0/::.
func refuseLocal(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap().WithZone("")
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("%w: %s", errLocalAddress, ip)
	}
	for _, p := range refusedPrefixes {
		if p.Contains(ip) {
			return fmt.Errorf("%w: %s", errLocalAddress, ip)
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return fmt.Errorf("%w: listing interface addresses: %w", errLocalAddress, err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.Contains(ip.AsSlice()) {
			return fmt.Errorf("%w: %s is on a local network", errLocalAddress, ip)
		}
	}
	return nil
}
