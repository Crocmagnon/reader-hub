// Package config reads reader-hub's JSON configuration file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const (
	defaultListen    = "127.0.0.1:8020"
	defaultGitHubAPI = "https://api.github.com"
)

type Config struct {
	Listen   string
	StateDir string
	Users    []User
	Web      *Web      // nil: no web UI configured
	Firmware *Firmware // nil: no firmware updates offered
	Adobe    *Adobe    // nil: no Adobe import
}

// Firmware is the firmware updates' section: the GitHub repository ("owner/name")
// whose releases are offered, where their images are cached, and the API's URL.
type Firmware struct {
	Repo, CacheDir, APIURL string
}

// Adobe is the Adobe activation used to import protected books. Each file resolves
// like token_file and is never read by Load.
type Adobe struct {
	DeviceFile, ActivationFile, DeviceKeyFile string
}

// Web is the web UI's section. URL and DeviceURL are https origins, Issuer an
// https URL; ClientSecretFile resolves like token_file and is never read by Load.
type Web struct {
	URL, DeviceURL, Issuer, ClientID, ClientSecretFile string
}

type User struct {
	ID        reading.UserID
	Login     string    // the Authelia login; empty: no web access
	Readeck   *Conn     // nil: the user has no Readeck
	Miniflux  *Miniflux // nil: the user has no Miniflux
	BookOrbit *Conn     // nil: the user has no BookOrbit; URL is the instance root, without /api/v1
	Libraries []hub.Library
}

// Sources returns the names of the user's configured sources.
func (u User) Sources() []string {
	var s []string
	if u.Readeck != nil {
		s = append(s, "readeck")
	}
	if u.Miniflux != nil {
		s = append(s, "miniflux")
	}
	if u.BookOrbit != nil {
		s = append(s, "bookorbit")
	}
	return s
}

// Conn is a connection to a source.
type Conn struct {
	URL string
	// TokenFile is absolute when $CREDENTIALS_DIRECTORY is set; Load never reads it.
	TokenFile string
}

type Miniflux struct {
	URL string
	// TokenFile is absolute when $CREDENTIALS_DIRECTORY is set; Load never reads it.
	TokenFile string
	// PublicURL is Miniflux's own BASE_URL when it differs from URL; empty otherwise.
	PublicURL string
}

type source struct {
	URL       string `json:"url"`
	TokenFile string `json:"token_file"`
}

type file struct {
	Listen   string `json:"listen"`
	StateDir string `json:"state_dir"`
	Web      *struct {
		URL       string `json:"url"`
		DeviceURL string `json:"device_url"`
		OIDC      struct {
			Issuer           string `json:"issuer"`
			ClientID         string `json:"client_id"`
			ClientSecretFile string `json:"client_secret_file"`
		} `json:"oidc"`
	} `json:"web"`
	Firmware *struct {
		Repo     string `json:"repo"`
		CacheDir string `json:"cache_dir"`
		APIURL   string `json:"api_url"`
	} `json:"firmware"`
	Adobe *struct {
		DeviceFile     string `json:"device_file"`
		ActivationFile string `json:"activation_file"`
		DeviceKeyFile  string `json:"device_key_file"`
	} `json:"adobe"`
	Users []struct {
		ID       string  `json:"id"`
		Login    string  `json:"login"`
		Readeck  *source `json:"readeck"`
		Miniflux *struct {
			source
			PublicURL string `json:"public_url"`
		} `json:"miniflux"`
		BookOrbit *source `json:"bookorbit"`
		Libraries []struct {
			ID       string   `json:"id"`
			Name     string   `json:"name"`
			Sources  []string `json:"sources"`
			Labels   []string `json:"labels"`
			Status   string   `json:"status"`
			MaxCount int      `json:"max_count"`
			Sort     []struct {
				Field string `json:"field"`
				Desc  bool   `json:"desc"`
			} `json:"sort"`
		} `json:"libraries"`
	} `json:"users"`
}

var statuses = map[string]hub.StatusFilter{"": hub.AllStatuses, "any": hub.AllStatuses, "not_read": hub.NotRead}

// unknownStatus is what an unrecognised status decodes to; hub.ValidateLibraries rejects it.
const unknownStatus = hub.StatusFilter(-1)

// Load reads and validates the configuration (libraries excepted: see hub.ValidateLibraries) at path. A relative token_file
// resolves against $CREDENTIALS_DIRECTORY (systemd LoadCredential).
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if f.StateDir == "" {
		return Config{}, errors.New("state_dir is required")
	}
	cfg := Config{Listen: f.Listen, StateDir: f.StateDir}
	if cfg.Listen == "" {
		cfg.Listen = defaultListen
	}
	if w := f.Web; w != nil {
		web, err := parseWeb(w.URL, w.DeviceURL, w.OIDC.Issuer, w.OIDC.ClientID, w.OIDC.ClientSecretFile)
		if err != nil {
			return Config{}, err
		}
		cfg.Web = &web
	}
	if fw := f.Firmware; fw != nil {
		if owner, name, ok := strings.Cut(fw.Repo, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return Config{}, fmt.Errorf("firmware.repo %q is not owner/name", fw.Repo)
		}
		c := Firmware{Repo: fw.Repo, CacheDir: fw.CacheDir, APIURL: fw.APIURL}
		if c.CacheDir == "" {
			c.CacheDir = filepath.Join(f.StateDir, "firmware")
		}
		if c.APIURL == "" {
			c.APIURL = defaultGitHubAPI
		}
		if u, err := url.Parse(c.APIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, fmt.Errorf("firmware.api_url %q is not an absolute http(s) URL", c.APIURL)
		}
		cfg.Firmware = &c
	}
	if a := f.Adobe; a != nil {
		if a.DeviceFile == "" || a.ActivationFile == "" || a.DeviceKeyFile == "" {
			return Config{}, errors.New("adobe: device_file, activation_file and device_key_file are required")
		}
		cfg.Adobe = &Adobe{DeviceFile: credentialFile(a.DeviceFile), ActivationFile: credentialFile(a.ActivationFile),
			DeviceKeyFile: credentialFile(a.DeviceKeyFile)}
	}
	users := map[string]bool{}
	logins := map[string]string{}
	for _, fu := range f.Users {
		if fu.ID == "" || users[fu.ID] {
			return Config{}, fmt.Errorf("user ID %q: empty or duplicate", fu.ID)
		}
		users[fu.ID] = true
		if fu.Login != "" {
			if other, ok := logins[fu.Login]; ok {
				return Config{}, fmt.Errorf("login %q used by users %s and %s", fu.Login, other, fu.ID)
			}
			logins[fu.Login] = fu.ID
		}
		u := User{ID: reading.UserID(fu.ID), Login: fu.Login}
		if r := fu.Readeck; r != nil {
			tf, err := r.tokenFile(fu.ID, "readeck")
			if err != nil {
				return Config{}, err
			}
			u.Readeck = &Conn{URL: r.URL, TokenFile: tf}
		}
		if b := fu.BookOrbit; b != nil {
			tf, err := b.tokenFile(fu.ID, "bookorbit")
			if err != nil {
				return Config{}, err
			}
			u.BookOrbit = &Conn{URL: b.URL, TokenFile: tf}
		}
		if m := fu.Miniflux; m != nil {
			tf, err := m.tokenFile(fu.ID, "miniflux")
			if err != nil {
				return Config{}, err
			}
			if m.PublicURL != "" {
				if pu, err := url.Parse(m.PublicURL); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
					return Config{}, fmt.Errorf("user %s: miniflux public_url %q is not an absolute http(s) URL", fu.ID, m.PublicURL)
				}
			}
			u.Miniflux = &Miniflux{URL: m.URL, TokenFile: tf, PublicURL: m.PublicURL}
		}
		for _, fl := range fu.Libraries {
			status, ok := statuses[fl.Status]
			if !ok {
				status = unknownStatus
			}
			lib := hub.Library{ID: hub.LibraryID(fl.ID), Name: fl.Name, Sources: fl.Sources, Labels: fl.Labels,
				Status: status, Max: fl.MaxCount}
			for _, s := range fl.Sort {
				lib.Sort = append(lib.Sort, hub.SortKey{Field: hub.SortField(s.Field), Desc: s.Desc})
			}
			u.Libraries = append(u.Libraries, lib)
		}
		cfg.Users = append(cfg.Users, u)
	}
	return cfg, nil
}

// tokenFile checks that both fields are set and resolves token_file.
func (s source) tokenFile(user, name string) (string, error) {
	if s.URL == "" || s.TokenFile == "" {
		return "", fmt.Errorf("user %s: %s needs url and token_file", user, name)
	}
	return credentialFile(s.TokenFile), nil
}

// credentialFile resolves a relative path against $CREDENTIALS_DIRECTORY.
func credentialFile(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(os.Getenv("CREDENTIALS_DIRECTORY"), path)
}

func parseWeb(rawURL, deviceURL, issuer, clientID, secretFile string) (Web, error) {
	if clientID == "" || secretFile == "" {
		return Web{}, errors.New("web: oidc.client_id and oidc.client_secret_file are required")
	}
	if !isOrigin(rawURL) {
		return Web{}, fmt.Errorf("web.url %q is not an https origin", rawURL)
	}
	if !isOrigin(deviceURL) {
		return Web{}, fmt.Errorf("web.device_url %q is not an https origin", deviceURL)
	}
	if u, err := url.Parse(issuer); err != nil || u.Scheme != "https" || u.Host == "" {
		return Web{}, fmt.Errorf("web.oidc.issuer %q is not an https URL", issuer)
	}
	return Web{URL: rawURL, DeviceURL: deviceURL, Issuer: issuer, ClientID: clientID,
		ClientSecretFile: credentialFile(secretFile)}, nil
}

// isOrigin reports whether s is an https scheme://host[:port] with nothing else.
func isOrigin(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.Path == "" && u.RawQuery == "" &&
		u.Fragment == "" && u.Opaque == "" && u.User == nil && !strings.Contains(s, "?") && !strings.Contains(s, "#")
}
