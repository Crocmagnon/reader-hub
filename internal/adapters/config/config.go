// Package config reads reader-hub's JSON configuration file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

const defaultListen = "127.0.0.1:8020"

type Config struct {
	Listen   string
	StateDir string
	Users    []User
}

type User struct {
	ID        reading.UserID
	Readeck   *Readeck // nil: the user has no Readeck
	Libraries []hub.Library
}

type Readeck struct {
	URL string
	// TokenFile is absolute when $CREDENTIALS_DIRECTORY is set; Load never reads it.
	TokenFile string
}

type file struct {
	Listen   string `json:"listen"`
	StateDir string `json:"state_dir"`
	Users    []struct {
		ID      string `json:"id"`
		Readeck *struct {
			URL       string `json:"url"`
			TokenFile string `json:"token_file"`
		} `json:"readeck"`
		Libraries []struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Sources []string `json:"sources"`
			Labels  []string `json:"labels"`
			Status  string   `json:"status"`
			Sort    []struct {
				Field string `json:"field"`
				Desc  bool   `json:"desc"`
			} `json:"sort"`
		} `json:"libraries"`
	} `json:"users"`
}

var statuses = map[string]hub.StatusFilter{"": hub.Any, "any": hub.Any, "not_read": hub.NotRead}

// Load reads and validates the configuration at path. A relative token_file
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
	users := map[string]bool{}
	for _, fu := range f.Users {
		if fu.ID == "" || users[fu.ID] {
			return Config{}, fmt.Errorf("user ID %q: empty or duplicate", fu.ID)
		}
		users[fu.ID] = true
		u := User{ID: reading.UserID(fu.ID)}
		if r := fu.Readeck; r != nil {
			if r.URL == "" || r.TokenFile == "" {
				return Config{}, fmt.Errorf("user %s: readeck needs url and token_file", fu.ID)
			}
			tf := r.TokenFile
			if !filepath.IsAbs(tf) {
				tf = filepath.Join(os.Getenv("CREDENTIALS_DIRECTORY"), tf)
			}
			u.Readeck = &Readeck{URL: r.URL, TokenFile: tf}
		}
		libs := map[string]bool{}
		for _, fl := range fu.Libraries {
			if fl.ID == "" || libs[fl.ID] {
				return Config{}, fmt.Errorf("user %s: library ID %q: empty or duplicate", fu.ID, fl.ID)
			}
			libs[fl.ID] = true
			status, ok := statuses[fl.Status]
			if !ok {
				return Config{}, fmt.Errorf("library %s: unknown status %q", fl.ID, fl.Status)
			}
			lib := hub.Library{ID: hub.LibraryID(fl.ID), Name: fl.Name, Sources: fl.Sources, Labels: fl.Labels, Status: status}
			for _, s := range fl.Sort {
				field := hub.SortField(s.Field)
				if field != hub.SortAdded && field != hub.SortTitle {
					return Config{}, fmt.Errorf("library %s: unknown sort field %q", fl.ID, s.Field)
				}
				lib.Sort = append(lib.Sort, hub.SortKey{Field: field, Desc: s.Desc})
			}
			u.Libraries = append(u.Libraries, lib)
		}
		cfg.Users = append(cfg.Users, u)
	}
	return cfg, nil
}
