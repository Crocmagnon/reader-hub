package miniflux

import (
	"archive/zip"
	"bytes"
	"io"
	"reflect"
	"testing"
	"time"
)

func testEntry(content string) entry {
	return entry{
		ID:          42,
		Title:       "A <great> post",
		URL:         "https://blog.example/post?id=1",
		Author:      "Jane Doe",
		Content:     content,
		Language:    "fr",
		CreatedAt:   time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC),
		ReadingTime: 7,
		Feed:        feed{Title: "The Blog", SiteURL: "https://blog.example/"},
	}
}

func TestEntryUID(t *testing.T) {
	// printf 'https://blog.example/\x0042' | sha256sum | cut -c1-32
	if got, want := entryUID("https://blog.example/", 42), "22bbfc07596e635ed1434fd3e545a0ce"; got != want {
		t.Errorf("entryUID = %s, want %s", got, want)
	}
}

func TestEntry_Article(t *testing.T) {
	e := testEntry("<p>x")
	a := e.article()
	if want := "urn:reader-hub:miniflux:22bbfc07596e635ed1434fd3e545a0ce"; a.ID != want {
		t.Errorf("ID = %s, want %s", a.ID, want)
	}
	if a.Title != e.Title || a.Site != "The Blog" || a.URL != e.URL || a.Lang != "fr" || a.ReadingTime != 7 || a.HTML != "<p>x" || !a.Date.Equal(e.CreatedAt) {
		t.Errorf("article = %+v", a)
	}
	if want := []string{"Jane Doe"}; !reflect.DeepEqual(a.Authors, want) {
		t.Errorf("Authors = %v, want %v", a.Authors, want)
	}
	e.Author = ""
	if got := e.article().Authors; got != nil {
		t.Errorf("Authors = %v, want none", got)
	}
}

// unzip returns the archive's files by name.
func unzip(t *testing.T, b []byte) map[string]string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		_ = rc.Close()
		files[f.Name] = string(data)
	}
	return files
}

func keys(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}
