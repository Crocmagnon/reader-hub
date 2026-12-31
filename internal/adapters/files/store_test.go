package files

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

func TestFiles_PutIsContentAddressed(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	v1, n1, err := s.Put(strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	v2, n2, err := s.Put(strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if v1 != v2 || n1 != 5 || n2 != 5 {
		t.Fatalf("got %s/%d and %s/%d", v1, n1, v2, n2)
	}
	if v1 != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("version %s is not the sha256", v1)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("want one file, got %d", len(entries))
	}
	f, err := s.Open(v1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "hello" {
		t.Fatalf("read %q, %v", b, err)
	}
}

func TestFiles_OpenRejectsBadVersion(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Open("../etc/passwd"); err == nil {
		t.Fatal("want error for a non-hash version")
	}
}

func TestFiles_RemoveMissingIsNotError(t *testing.T) {
	s := New(t.TempDir())
	v, _, err := s.Put(strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(v); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(v); err == nil {
		t.Fatal("file still there")
	}
	if err := s.Remove(v); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if err := s.Remove("../etc/passwd"); err == nil {
		t.Fatal("want error for a non-hash version")
	}
}

func TestFiles_Prune(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	now := time.Now()
	put := func(content string, age time.Duration) reading.FileVersion {
		t.Helper()
		v, _, err := s.Put(strings.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, string(v)), now, now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		return v
	}
	offered := put("offered again after a withdrawn release", 4*time.Hour)
	oldest, older, newest := put("oldest", 3*time.Hour), put("older", 2*time.Hour), put("newest", time.Hour)
	for name, age := range map[string]time.Duration{".tmp-running": time.Hour, ".tmp-abandoned": 25 * time.Hour, "notes.txt": 1000 * time.Hour} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, now, now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	removed, err := s.Prune(offered, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []reading.FileVersion{older, oldest}; !slices.Equal(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := []string{".tmp-running", "notes.txt", "sub", string(offered), string(newest)}
	slices.Sort(want)
	if !slices.Equal(left, want) {
		t.Errorf("left %v, want %v", left, want)
	}
	if removed, err := s.Prune(newest, ""); err != nil || len(removed) != 0 {
		t.Errorf("second prune removed %v, %v", removed, err)
	}
	next := put("next", 0)
	if removed, err := s.Prune(next, offered); err != nil || !slices.Equal(removed, []reading.FileVersion{newest}) {
		t.Errorf("prune with a previous file removed %v, %v; want %v", removed, err, newest)
	}
}
