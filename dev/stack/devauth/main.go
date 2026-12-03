// Command devauth fronts a local reader-hub serve with TLS and a fake OIDC
// issuer under /oidc, which logs every visitor in as -login without asking.
// For dev/stack only: it trusts anyone who reaches it.
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"flag"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"sync"
	"time"
)

var b64 = base64.RawURLEncoding

func main() {
	listen := flag.String("listen", "127.0.0.1:8443", "address to listen on")
	public := flag.String("url", "https://localhost:8443", "public origin, as the browser and reader-hub see it")
	backend := flag.String("backend", "", "reader-hub serve's URL")
	login := flag.String("login", "dev", "preferred_username handed out")
	certOut := flag.String("cert", "cert.pem", "where to write the self-signed certificate")
	flag.Parse()
	target, err := url.Parse(*backend)
	if err != nil || *backend == "" {
		log.Fatal("-backend is required")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Fatal(err)
	}
	der, err := selfSigned(key)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*certOut, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	(&issuer{url: *public + "/oidc", key: key, login: *login, nonces: map[string]string{}}).register(mux)
	mux.Handle("/", &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
	}})
	srv := &http.Server{
		Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}},
	}
	log.Printf("listening on %s: %s/web/ in front of %s, issuer %s/oidc", *listen, *public, *backend, *public)
	log.Fatal(srv.ListenAndServeTLS("", ""))
}

// selfSigned returns a certificate for localhost, 127.0.0.1 and ::1, its own issuer,
// so that it is both the server's certificate and the root clients trust.
func selfSigned(key *rsa.PrivateKey) ([]byte, error) {
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "reader-hub dev/stack"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true,
	}
	return x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
}

// issuer is the fake OIDC provider: discovery, JWKS, an authorization endpoint
// that answers at once with a code, the token and userinfo endpoints.
// Client credentials and PKCE are not checked.
type issuer struct {
	url   string
	key   *rsa.PrivateKey
	login string

	mu     sync.Mutex
	nonces map[string]string // authorization code → the nonce it was asked with
}

func (is *issuer) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /oidc/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer": is.url, "authorization_endpoint": is.url + "/authorize", "token_endpoint": is.url + "/token",
			"userinfo_endpoint": is.url + "/userinfo", "jwks_uri": is.url + "/jwks",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /oidc/jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "dev", "alg": "RS256", "use": "sig",
			"n": b64.EncodeToString(is.key.N.Bytes()), "e": b64.EncodeToString(big.NewInt(int64(is.key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("GET /oidc/authorize", is.authorize)
	mux.HandleFunc("POST /oidc/token", is.token)
	mux.HandleFunc("GET /oidc/userinfo", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"sub": is.subject(), "preferred_username": is.login})
	})
}

func (is *issuer) subject() string { return "dev-" + is.login }

func (is *issuer) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || back.Scheme == "" {
		http.Error(w, "redirect_uri missing or invalid", http.StatusBadRequest)
		return
	}
	code := rand.Text()
	is.mu.Lock()
	is.nonces[code] = q.Get("nonce")
	is.mu.Unlock()
	back.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	log.Printf("authorize: %s logged in", is.login)
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (is *issuer) token(w http.ResponseWriter, r *http.Request) {
	clientID, _, _ := r.BasicAuth()
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	code := r.PostForm.Get("code")
	is.mu.Lock()
	nonce, ok := is.nonces[code]
	delete(is.nonces, code) // single use
	is.mu.Unlock()
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		return
	}
	now := time.Now().Unix()
	idToken, err := is.sign(map[string]any{
		"iss": is.url, "sub": is.subject(), "aud": clientID, "iat": now, "exp": now + 300, "nonce": nonce,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"access_token": rand.Text(), "token_type": "Bearer", "expires_in": 300, "id_token": idToken})
}

// sign returns claims as an RS256 JWT.
func (is *issuer) sign(claims map[string]any) (string, error) {
	h, err := json.Marshal(map[string]string{"alg": "RS256", "kid": "dev", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	p, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	in := b64.EncodeToString(h) + "." + b64.EncodeToString(p)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, is.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return in + "." + b64.EncodeToString(sig), nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
