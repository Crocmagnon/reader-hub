package files

import (
	"io"
	"os"
	"strings"
	"testing"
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
