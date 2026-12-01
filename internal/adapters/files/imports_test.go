package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

func TestImports_RoundTrip(t *testing.T) {
	s := NewImports(t.TempDir())
	id, dir, err := s.Create("a")
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 32 {
		t.Fatalf("id = %q", id)
	}
	if err := os.WriteFile(filepath.Join(dir, "book.epub"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := importing.Pending{ID: id, Name: "N", Library: 3, File: "book.epub", Err: "boom", Created: time.Unix(100, 0).UTC()}
	if err := s.Save("a", old); err != nil {
		t.Fatal(err)
	}
	id2, _, _ := s.Create("a")
	newer := importing.Pending{ID: id2, Name: "M", Created: time.Unix(200, 0).UTC()}
	if err := s.Save("a", newer); err != nil {
		t.Fatal(err)
	}
	list, err := s.List("a")
	if err != nil || len(list) != 2 || list[0].ID != id2 || list[1] != old {
		t.Fatalf("list = %+v, %v", list, err)
	}
	got, gdir, err := s.Get("a", id)
	if err != nil || got != old || gdir != dir {
		t.Fatalf("get = %+v %q %v", got, gdir, err)
	}
	if err := s.Delete("a", id); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dir still there: %v", err)
	}
	if err := s.Delete("a", id); !errors.Is(err, importing.ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	if err := s.Save("a", old); !errors.Is(err, importing.ErrNotFound) {
		t.Fatalf("save after delete = %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("save resurrected the directory")
	}
}

func TestImports_OtherUser(t *testing.T) {
	s := NewImports(t.TempDir())
	id, dir, _ := s.Create("a")
	if err := s.Save("a", importing.Pending{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("b", id); !errors.Is(err, importing.ErrNotFound) {
		t.Fatalf("get = %v", err)
	}
	if err := s.Delete("b", id); !errors.Is(err, importing.ErrNotFound) {
		t.Fatalf("delete = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pending.json")); err != nil {
		t.Fatal(err)
	}
}

func TestImports_BadID(t *testing.T) {
	s := NewImports(t.TempDir())
	for _, id := range []importing.PendingID{"../x", "", "ABCDEF0123456789ABCDEF0123456789"} {
		if _, _, err := s.Get("a", id); !errors.Is(err, importing.ErrNotFound) {
			t.Errorf("get %q = %v", id, err)
		}
		if err := s.Delete("a", id); !errors.Is(err, importing.ErrNotFound) {
			t.Errorf("delete %q = %v", id, err)
		}
	}
}

func TestImports_BadUser(t *testing.T) {
	s := NewImports(t.TempDir())
	for _, u := range []string{"", ".", "..", "a/b", "../x"} {
		if _, _, err := s.Create(reading.UserID(u)); err == nil {
			t.Errorf("create %q succeeded", u)
		}
	}
}

func TestImports_UnsavedNotListed(t *testing.T) {
	s := NewImports(t.TempDir())
	if _, _, err := s.Create("a"); err != nil {
		t.Fatal(err)
	}
	id, dir, _ := s.Create("a")
	if err := os.WriteFile(filepath.Join(dir, "pending.json"), []byte("{trunc"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = id
	list, err := s.List("a")
	if err != nil || len(list) != 0 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list, err := s.List("nobody"); err != nil || len(list) != 0 {
		t.Fatalf("list nobody = %+v, %v", list, err)
	}
}
