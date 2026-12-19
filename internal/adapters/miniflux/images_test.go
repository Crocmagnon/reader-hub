package miniflux

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)

func imageServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func servePNG(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(pngBytes) }

func TestFetchImage_AllowsMinifluxHost(t *testing.T) {
	srv, _ := imageServer(t, servePNG)
	fetch := newImageFetcher(5*time.Second, srv.URL, "")
	data, mt, err := fetch(context.Background(), srv.URL+"/proxy/a")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, pngBytes) || mt != "image/png" {
		t.Errorf("got %d bytes, %q", len(data), mt)
	}
}

func TestFetchImage_PublicURLRewritten(t *testing.T) {
	var got string
	srv, hits := imageServer(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RequestURI()
		servePNG(w, r)
	})
	fetch := newImageFetcher(5*time.Second, srv.URL, "https://reader.example/")
	if _, _, err := fetch(context.Background(), "https://reader.example/proxy/abc?s=1"); err != nil {
		t.Fatal(err)
	}
	if got != "/proxy/abc?s=1" {
		t.Errorf("requested %q", got)
	}
	if _, _, err := fetch(context.Background(), "https://reader.examplex/a"); err == nil {
		t.Error("reader.examplex fetched")
	}
	if hits.Load() != 1 {
		t.Errorf("server hit %d times", hits.Load())
	}
}

func TestRewriteImageURL(t *testing.T) {
	for _, c := range []struct{ api, pub, in, want string }{
		{"http://localhost:8001", "https://reader.augendre.info/", "https://reader.augendre.info/proxy/x?y", "http://localhost:8001/proxy/x?y"},
		{"http://localhost:8001/", "https://reader.augendre.info", "https://reader.augendre.info/proxy/x", "http://localhost:8001/proxy/x"},
		{"http://localhost:8001/mf/", "https://r.example/mf/", "https://r.example/mf", "http://localhost:8001/mf"},
		{"http://localhost:8001", "https://r.example/", "https://r.examplex/a", "https://r.examplex/a"},
		{"http://localhost:8001", "", "https://r.example/a", "https://r.example/a"},
	} {
		if got := rewriteImageURL(c.in, c.api, c.pub); got != c.want {
			t.Errorf("rewrite(%q, %q, %q) = %q, want %q", c.in, c.api, c.pub, got, c.want)
		}
	}
}

func TestAllowedHostPort(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost": "localhost:80",
		"https://h":        "h:443",
		"http://h:8001/":   "h:8001",
	} {
		if got := allowedHostPort(in); got != want {
			t.Errorf("allowedHostPort(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFetchImage_RefusesLocalAddresses(t *testing.T) {
	srv, hits := imageServer(t, servePNG)
	fetch := newImageFetcher(5*time.Second, "http://127.0.0.1:2", "")
	for _, u := range []string{srv.URL + "/a", "http://127.0.0.1:1/x", "http://[::1]:1/x", "http://10.0.0.1/x", "http://100.100.1.1/x"} {
		if _, _, err := fetch(context.Background(), u); !errors.Is(err, errLocalAddress) {
			t.Errorf("%s: err %v, want errLocalAddress", u, err)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("server hit %d times", hits.Load())
	}
}

func TestFetchImage_RefusesRedirectToLocal(t *testing.T) {
	other, otherHits := imageServer(t, servePNG)
	srv, _ := imageServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/img", http.StatusFound)
	})
	fetch := newImageFetcher(5*time.Second, srv.URL, "")
	if _, _, err := fetch(context.Background(), srv.URL+"/a"); !errors.Is(err, errLocalAddress) {
		t.Errorf("err %v, want errLocalAddress", err)
	}
	if otherHits.Load() != 0 {
		t.Error("redirect target reached")
	}
}

func TestFetchImage_SizeAndType(t *testing.T) {
	srv, _ := imageServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			_, _ = w.Write(append(pngBytes, make([]byte, maxFetchBytes)...))
		case "/medium":
			_, _ = w.Write(append(pngBytes, make([]byte, 3<<20)...))
		case "/html":
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>hi</body></html>"))
		case "/404":
			http.NotFound(w, r)
		}
	})
	fetch := newImageFetcher(5*time.Second, srv.URL, "")
	if data, mt, err := fetch(context.Background(), srv.URL+"/medium"); err != nil || mt != "image/png" || len(data) < 3<<20 {
		t.Errorf("3 MB image: %d bytes, %q, err %v", len(data), mt, err)
	}
	for _, u := range []string{srv.URL + "/big", srv.URL + "/html", srv.URL + "/404", "ftp://" + srv.Listener.Addr().String() + "/a.png"} {
		if data, mt, err := fetch(context.Background(), u); err == nil {
			t.Errorf("%s: got %d bytes, %q, want an error", u, len(data), mt)
		}
	}
}

func TestRefuseLocal(t *testing.T) {
	for _, ip := range []string{
		"::ffff:127.0.0.1", "fe80::1%lo", "fd7a:115c:a1e0::1", "169.254.169.254", "0.0.0.0", "0.1.2.3", "::",
		"224.0.0.1", "100.64.0.1", "64:ff9b::7f00:1", "2002:7f00:1::1",
		"198.18.0.1", "240.0.0.1", "192.0.0.1", "2001::1", "fec0::1",
	} {
		if err := refuseLocal("tcp", net.JoinHostPort(ip, "80"), nil); !errors.Is(err, errLocalAddress) {
			t.Errorf("%s: err %v, want errLocalAddress", ip, err)
		}
	}
	for _, ip := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if err := refuseLocal("tcp", net.JoinHostPort(ip, "80"), nil); err != nil {
			t.Errorf("%s: %v", ip, err)
		}
	}
}

// The host's own public addresses and their on-link neighbours reach
// services bound to 0.0.0.0/::.
func TestRefuseLocal_InterfaceAddresses(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, _ := netip.AddrFromSlice(n.IP)
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || slices.ContainsFunc(refusedPrefixes, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			continue
		}
		for _, target := range []netip.Addr{ip, ip.Next()} {
			if !n.Contains(target.AsSlice()) {
				continue
			}
			if err := refuseLocal("tcp", netip.AddrPortFrom(target, 80).String(), nil); !errors.Is(err, errLocalAddress) {
				t.Errorf("%s: err %v, want errLocalAddress", target, err)
			}
		}
		return
	}
	t.Skip("no global non-private interface address")
}
