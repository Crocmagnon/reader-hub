// Package config reads reader-hub's JSON configuration file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Crocmagnon/reader-hub/internal/domain/firmware"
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

// Firmware is the firmware updates' section: where the packages of every
// source are cached, the GitHub API's URL, and the sources, by board.
type Firmware struct {
	CacheDir, APIURL string
	Sources          []FirmwareSource
}

// FirmwareSource is where a board's firmware is released: a GitHub repository
// ("owner/name"), and the largest asset downloaded from it, in bytes.
type FirmwareSource struct {
	Board   firmware.Board
	Source  firmware.Source
	Repo    string
	MaxSize int64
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
	Firmware json.RawMessage `json:"firmware"`
	Adobe    *struct {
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
	if len(f.Firmware) > 0 && string(f.Firmware) != "null" {
		fw, err := parseFirmware(f.Firmware, f.StateDir)
		if err != nil {
			return Config{}, err
		}
		cfg.Firmware = &fw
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

// defaultMaxAsset caps the asset of a firmware source without max_size.
const defaultMaxAsset = 8 << 20

// parseFirmware reads the firmware section: cache_dir and api_url, and one
// source per board, keyed by the board. The first format, {repo, cache_dir,
// api_url}, is the X4 Pro's source alone.
func parseFirmware(raw json.RawMessage, stateDir string) (Firmware, error) {
	type source struct {
		Repo      string `json:"repo"`
		TagPrefix string `json:"tag_prefix"`
		Asset     string `json:"asset"`
		MaxSize   string `json:"max_size"`
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Firmware{}, fmt.Errorf("firmware: %w", err)
	}
	var cacheDir, apiURL string
	sources := map[string]source{}
	if _, legacy := fields["repo"]; legacy {
		var old struct {
			Repo     string `json:"repo"`
			CacheDir string `json:"cache_dir"`
			APIURL   string `json:"api_url"`
		}
		if err := decodeStrict(raw, &old); err != nil {
			return Firmware{}, fmt.Errorf("firmware: %w", err)
		}
		cacheDir, apiURL = old.CacheDir, old.APIURL
		sources["x4pro"] = source{Repo: old.Repo, TagPrefix: "xteink-", Asset: "reader-xteink-{version}-{board}.bin"}
	} else {
		for key, v := range fields {
			var err error
			switch key {
			case "cache_dir":
				err = json.Unmarshal(v, &cacheDir)
			case "api_url":
				err = json.Unmarshal(v, &apiURL)
			default:
				var s source
				if err = decodeStrict(v, &s); err != nil {
					err = fmt.Errorf("not cache_dir or api_url, so a board's source: %w", err)
				}
				sources[key] = s
			}
			if err != nil {
				return Firmware{}, fmt.Errorf("firmware.%s: %w", key, err)
			}
		}
	}
	if len(sources) == 0 {
		return Firmware{}, errors.New("firmware: no source")
	}
	c := Firmware{CacheDir: cacheDir, APIURL: apiURL}
	if c.CacheDir == "" {
		c.CacheDir = filepath.Join(stateDir, "firmware")
	}
	if c.APIURL == "" {
		c.APIURL = defaultGitHubAPI
	}
	if u, err := url.Parse(c.APIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Firmware{}, fmt.Errorf("firmware.api_url %q is not an absolute http(s) URL", c.APIURL)
	}
	for _, key := range slices.Sorted(maps.Keys(sources)) {
		s := sources[key]
		board, err := firmware.ParseBoard(key)
		if err != nil {
			return Firmware{}, fmt.Errorf("firmware: %w", err)
		}
		if owner, name, ok := strings.Cut(s.Repo, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return Firmware{}, fmt.Errorf("firmware.%s.repo %q is not owner/name", key, s.Repo)
		}
		src, err := firmware.NewSource(s.TagPrefix, s.Asset)
		if err != nil {
			return Firmware{}, fmt.Errorf("firmware.%s: %w", key, err)
		}
		maxSize := int64(defaultMaxAsset)
		if s.MaxSize != "" {
			if maxSize, err = parseSize(s.MaxSize); err != nil {
				return Firmware{}, fmt.Errorf("firmware.%s.max_size: %w", key, err)
			}
		}
		c.Sources = append(c.Sources, FirmwareSource{Board: board, Source: src, Repo: s.Repo, MaxSize: maxSize})
	}
	return c, nil
}

func decodeStrict(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

var sizeRE = regexp.MustCompile(`^([0-9]+)(KiB|MiB|GiB)?$`)

// parseSize reads a positive size in bytes, with an optional KiB, MiB or GiB unit.
func parseSize(s string) (int64, error) {
	m := sizeRE.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("%q is not a size such as 64MiB", s)
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q: %w", s, err)
	}
	unit := map[string]int64{"": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30}[m[2]]
	if n <= 0 || n > (1<<40)/unit {
		return 0, fmt.Errorf("%q: out of range", s)
	}
	return n * unit, nil
}
