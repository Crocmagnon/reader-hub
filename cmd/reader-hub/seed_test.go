package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/adapters/config"
)

func TestOpen_InvalidLibrariesFail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{"state_dir":"` + filepath.Join(dir, "state") + `","users":[{"id":"a","readeck":{"url":"http://r","token_file":"t"},
		"libraries":[{"id":"flux","name":"Flux","sources":["miniflux"]}]}]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := newApp(t.Context(), cfg); err == nil {
		_ = a.Close()
		t.Fatal("newApp accepted a library with an unconfigured source")
	}
}
