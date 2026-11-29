package miniflux

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func testEntry(content string) entry {
	return entry{
		ID:        42,
		Title:     "A <great> post",
		URL:       "https://blog.example/post?id=1",
		Author:    "Jane Doe",
		Content:   content,
		Language:  "fr",
		CreatedAt: time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC),
		Feed:      feed{Title: "The Blog", SiteURL: "https://blog.example/"},
	}
}

func noImages(context.Context, string) ([]byte, string, error) {
	return nil, "", errors.New("no images in this test")
}

// unzip returns the archive's files by name, and the archive.
func unzip(t *testing.T, b []byte) (map[string]string, *zip.Reader) {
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
	return files, r
}

func build(t *testing.T, e entry, fetch fetchImage) map[string]string {
	t.Helper()
	b, err := buildEPUB(context.Background(), e, fetch)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := unzip(t, b)
	return files
}

func TestBuildEPUB_Structure(t *testing.T) {
	b, err := buildEPUB(context.Background(), testEntry("<p>Body text"), noImages)
	if err != nil {
		t.Fatal(err)
	}
	files, r := unzip(t, b)

	first := r.File[0]
	if first.Name != "mimetype" || first.Method != zip.Store || files["mimetype"] != "application/epub+zip" {
		t.Errorf("first entry: %q method %d content %q", first.Name, first.Method, files["mimetype"])
	}

	opf := files["OEBPS/content.opf"]
	for _, want := range []string{
		"<dc:title>A &lt;great&gt; post</dc:title>",
		"<dc:creator>The Blog</dc:creator>",
		"<dc:language>fr</dc:language>",
		// sha256("https://blog.example/\x0042"), first 32 hex digits.
		">urn:reader-hub:miniflux:" + entryUID("https://blog.example/", 42) + "</dc:identifier>",
	} {
		if !strings.Contains(opf, want) {
			t.Errorf("content.opf lacks %q:\n%s", want, opf)
		}
	}
	if n := strings.Count(opf, "<itemref"); n != 1 {
		t.Errorf("%d itemrefs, want 1", n)
	}

	chapter, ok := files["OEBPS/Text/entry.xhtml"]
	if !ok {
		t.Fatalf("no chapter; files: %v", files)
	}
	if !strings.HasPrefix(chapter, "<?xml ") {
		t.Errorf("chapter does not start with the XML declaration:\n%s", chapter)
	}
	text := parseStrict(t, chapter)
	for _, want := range []string{
		`<h1 class="title">A &lt;great&gt; post</h1>`,
		"The Blog",
		"2026-11-30",
		"Jane Doe",
		`href="https://blog.example/post?id=1"`,
	} {
		if !strings.Contains(chapter, want) {
			t.Errorf("chapter lacks %q:\n%s", want, chapter)
		}
	}
	if !strings.Contains(text, "Body text") {
		t.Errorf("chapter text lacks the content:\n%s", chapter)
	}

	if got := files["OEBPS/Styles/stylesheet.css"]; got != stylesheet {
		t.Errorf("stylesheet differs from the embedded file (%d vs %d bytes)", len(got), len(stylesheet))
	}

	e := testEntry("x")
	e.Language = ""
	if opf := build(t, e, noImages)["OEBPS/content.opf"]; !strings.Contains(opf, "<dc:language>und</dc:language>") {
		t.Errorf("empty language: %s", opf)
	}
}

func TestEntryUID(t *testing.T) {
	// printf 'https://blog.example/\x0042' | sha256sum | cut -c1-32
	if got, want := entryUID("https://blog.example/", 42), "22bbfc07596e635ed1434fd3e545a0ce"; got != want {
		t.Errorf("entryUID = %s, want %s", got, want)
	}
}

var pngHeader = []byte("\x89PNG\r\n\x1a\n")

func TestBuildEPUB_Images(t *testing.T) {
	calls := map[string]int{}
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		calls[url]++
		if url == "bad" {
			return nil, "", errors.New("dead image")
		}
		return append(pngHeader, url...), "image/png", nil
	}
	files := build(t, testEntry(`<p><img src="u1" alt="one"><img src="bad" alt="two"><img src="u1" alt="one"><img src="u2"></p>`), fetch)

	if calls["u1"] != 1 {
		t.Errorf("u1 fetched %d times", calls["u1"])
	}
	if files["OEBPS/Images/img-1.png"] != string(pngHeader)+"u1" || files["OEBPS/Images/img-2.png"] != string(pngHeader)+"u2" {
		t.Errorf("images: %v", keys(files))
	}
	if _, ok := files["OEBPS/Images/img-3.png"]; ok {
		t.Errorf("extra image: %v", keys(files))
	}
	opf := files["OEBPS/content.opf"]
	for _, n := range []string{"1", "2"} {
		if !strings.Contains(opf, `href="Images/img-`+n+`.png" media-type="image/png"`) {
			t.Errorf("manifest lacks img-%s:\n%s", n, opf)
		}
	}
	chapter := files["OEBPS/Text/entry.xhtml"]
	text := parseStrict(t, chapter)
	if strings.Count(chapter, `src="../Images/img-1.png"`) != 2 || !strings.Contains(text, "two") {
		t.Errorf("chapter:\n%s", chapter)
	}
}

func TestBuildEPUB_ImageBudget(t *testing.T) {
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		return append(append([]byte{}, pngHeader...), make([]byte, 2<<20-len(pngHeader))...), "image/png", nil
	}
	files := build(t, testEntry(`<img src="a" alt="A"><img src="b" alt="B"><img src="c" alt="third-alt">`), fetch)
	if _, ok := files["OEBPS/Images/img-2.png"]; !ok {
		t.Errorf("images: %v", keys(files))
	}
	if _, ok := files["OEBPS/Images/img-3.png"]; ok {
		t.Errorf("over-budget image embedded")
	}
	chapter := files["OEBPS/Text/entry.xhtml"]
	if strings.Count(chapter, "<img") != 2 || !strings.Contains(parseStrict(t, chapter), "third-alt") {
		t.Errorf("chapter:\n%s", chapter)
	}
}

func keys(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

func TestBuildEPUB_NoFetchOnceBudgetSpent(t *testing.T) {
	var fetched []string
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		fetched = append(fetched, url)
		return append(append([]byte{}, pngHeader...), make([]byte, maxImageBytesTotal-len(pngHeader))...), "image/png", nil
	}
	build(t, testEntry(`<img src="a"><img src="b">`), fetch)
	if len(fetched) != 1 {
		t.Errorf("fetched %v, want only a", fetched)
	}
}

func TestBuildEPUB_ControlCharsInMetadata(t *testing.T) {
	e := testEntry("x")
	e.Title, e.Feed.Title, e.Author = "Ti\x01tle", "Fe\x02ed", "Au\x1bthor"
	files := build(t, e, noImages)
	text := parseStrict(t, files["OEBPS/Text/entry.xhtml"])
	for _, want := range []string{"Title", "Feed", "Author"} {
		if !strings.Contains(text, want) {
			t.Errorf("chapter text lacks %q:\n%s", want, text)
		}
	}
}
