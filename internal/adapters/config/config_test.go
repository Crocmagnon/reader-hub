package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
)

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConfig_Load(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "/run/credentials/reader-hub.service")
	cfg, err := Load(write(t, `{"listen":"127.0.0.1:8020","state_dir":"/var/lib/reader-hub","users":[{"id":"gaugendre",
		"readeck":{"url":"http://localhost:8006","token_file":"readeck-gaugendre"},
		"libraries":[{"id":"readeck","name":"Readeck","sources":["readeck"],"status":"not_read","sort":[{"field":"added","desc":true}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "127.0.0.1:8020" || cfg.StateDir != "/var/lib/reader-hub" || len(cfg.Users) != 1 {
		t.Fatalf("cfg = %+v", cfg)
	}
	u := cfg.Users[0]
	if u.ID != "gaugendre" || u.Readeck == nil || u.Readeck.URL != "http://localhost:8006" ||
		u.Readeck.TokenFile != "/run/credentials/reader-hub.service/readeck-gaugendre" {
		t.Errorf("user = %+v, readeck = %+v", u, u.Readeck)
	}
	want := hub.Library{ID: "readeck", Name: "Readeck", Sources: []string{"readeck"}, Status: hub.NotRead,
		Sort: []hub.SortKey{{Field: hub.SortAdded, Desc: true}}}
	if len(u.Libraries) != 1 || u.Libraries[0].ID != want.ID || u.Libraries[0].Status != want.Status ||
		len(u.Libraries[0].Sort) != 1 || u.Libraries[0].Sort[0] != want.Sort[0] {
		t.Errorf("libraries = %+v", u.Libraries)
	}
}

func TestConfig_DuplicateLibraryID(t *testing.T) {
	_, err := Load(write(t, `{"state_dir":"/s","users":[{"id":"a","libraries":[
		{"id":"readeck","name":"One","sources":["readeck"]},
		{"id":"readeck","name":"Two","sources":["readeck"]}]}]}`))
	if err == nil || !strings.Contains(err.Error(), "readeck") {
		t.Errorf("err = %v, want a duplicate library error", err)
	}
}

func TestConfig_Invalid(t *testing.T) {
	for name, content := range map[string]string{
		"duplicate user": `{"state_dir":"/s","users":[{"id":"a"},{"id":"a"}]}`,
		"no state_dir":   `{"users":[{"id":"a"}]}`,
		"bad status":     `{"state_dir":"/s","users":[{"id":"a","libraries":[{"id":"l","status":"done"}]}]}`,
		"bad sort":       `{"state_dir":"/s","users":[{"id":"a","libraries":[{"id":"l","sort":[{"field":"size"}]}]}]}`,
		"unknown field":  `{"state_dir":"/s","user":[]}`,
	} {
		if _, err := Load(write(t, content)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
