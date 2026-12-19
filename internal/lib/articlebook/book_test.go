package articlebook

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

var limits = Limits{ImageBytes: 2 << 20, TotalBytes: 5 << 20, Timeout: 60 * time.Second}

func testArticle(html string) Article {
	return Article{
		ID:      "urn:reader-hub:miniflux:abc",
		Title:   "A <great> post",
		Site:    "The Blog",
		URL:     "https://blog.example/post?id=1",
		Lang:    "fr",
		Authors: []string{"Jane Doe"},
		Date:    time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC),
		HTML:    html,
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

func build(t *testing.T, a Article, fetch FetchImage) map[string]string {
	t.Helper()
	b, err := Build(context.Background(), a, fetch, limits)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := unzip(t, b)
	return files
}

func TestBuild_Structure(t *testing.T) {
	b, err := Build(context.Background(), testArticle("<p>Body text"), noImages, limits)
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
		">urn:reader-hub:miniflux:abc</dc:identifier>",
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

	a := testArticle("x")
	a.Lang = ""
	if opf := build(t, a, noImages)["OEBPS/content.opf"]; !strings.Contains(opf, "<dc:language>und</dc:language>") {
		t.Errorf("empty language: %s", opf)
	}
}

var pngHeader = []byte("\x89PNG\r\n\x1a\n")

func TestBuild_Images(t *testing.T) {
	calls := map[string]int{}
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		calls[url]++
		if url == "bad" {
			return nil, "", errors.New("dead image")
		}
		return append(pngHeader, url...), "image/png", nil
	}
	files := build(t, testArticle(`<p><img src="u1" alt="one"><img src="bad" alt="two"><img src="u1" alt="one"><img src="u2"></p>`), fetch)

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

func TestBuild_ImageBudget(t *testing.T) {
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		return append(append([]byte{}, pngHeader...), make([]byte, 2<<20-len(pngHeader))...), "image/png", nil
	}
	files := build(t, testArticle(`<img src="a" alt="A"><img src="b" alt="B"><img src="c" alt="third-alt">`), fetch)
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

func TestBuild_NoFetchOnceBudgetSpent(t *testing.T) {
	var fetched []string
	fetch := func(_ context.Context, url string) ([]byte, string, error) {
		fetched = append(fetched, url)
		return append(append([]byte{}, pngHeader...), make([]byte, 1000-len(pngHeader))...), "image/png", nil
	}
	if _, err := Build(context.Background(), testArticle(`<img src="a"><img src="b">`), fetch, Limits{TotalBytes: 1000}); err != nil {
		t.Fatal(err)
	}
	if len(fetched) != 1 {
		t.Errorf("fetched %v, want only a", fetched)
	}
}

func TestBuild_ControlCharsInMetadata(t *testing.T) {
	a := testArticle("x")
	a.Title, a.Site, a.Authors = "Ti\x01tle", "Fe\x02ed", []string{"Au\x1bthor"}
	files := build(t, a, noImages)
	text := parseStrict(t, files["OEBPS/Text/entry.xhtml"])
	for _, want := range []string{"Title", "Feed", "Author"} {
		if !strings.Contains(text, want) {
			t.Errorf("chapter text lacks %q:\n%s", want, text)
		}
	}
}

func TestBuild_ImageCapPerImage(t *testing.T) {
	fetch := func(context.Context, string) ([]byte, string, error) {
		return append(append([]byte{}, pngHeader...), make([]byte, 101-len(pngHeader))...), "image/png", nil
	}
	b, err := Build(context.Background(), testArticle(`<img src="a" alt="alt-text">`), fetch, Limits{ImageBytes: 100})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := unzip(t, b)
	if _, ok := files["OEBPS/Images/img-1.png"]; ok {
		t.Errorf("over-sized image embedded: %v", keys(files))
	}
	if chapter := files["OEBPS/Text/entry.xhtml"]; !strings.Contains(parseStrict(t, chapter), "alt-text") {
		t.Errorf("chapter lacks the alt text:\n%s", chapter)
	}
}

func TestBuild_ZeroLimitsBoundNothing(t *testing.T) {
	fetch := func(context.Context, string) ([]byte, string, error) {
		return append(append([]byte{}, pngHeader...), make([]byte, 3<<20)...), "image/png", nil
	}
	b, err := Build(context.Background(), testArticle(`<img src="a"><img src="b"><img src="c">`), fetch, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := unzip(t, b)
	for _, n := range []string{"1", "2", "3"} {
		if _, ok := files["OEBPS/Images/img-"+n+".png"]; !ok {
			t.Errorf("img-%s missing: %v", n, keys(files))
		}
	}
}

func TestBuild_Header(t *testing.T) {
	a := testArticle("x")
	a.Description = "A short summary."
	a.Authors = []string{"", "Ada", "Bob"}
	a.ReadingTime = 1
	chapter := build(t, a, noImages)["OEBPS/Text/entry.xhtml"]
	parseStrict(t, chapter)
	title := strings.Index(chapter, "</h1>")
	desc := strings.Index(chapter, `<p class="desc">A short summary.</p>`)
	if title < 0 || desc < title {
		t.Errorf("description missing or before the title:\n%s", chapter)
	}
	for _, want := range []string{"<li>By Ada, Bob</li>", "<li>About 1 minute read</li>"} {
		if !strings.Contains(chapter, want) {
			t.Errorf("chapter lacks %q:\n%s", want, chapter)
		}
	}
	a.ReadingTime = 4
	if chapter := build(t, a, noImages)["OEBPS/Text/entry.xhtml"]; !strings.Contains(chapter, "<li>About 4 minutes read</li>") {
		t.Errorf("chapter lacks the plural reading time:\n%s", chapter)
	}
}

func TestBuild_HeaderEmptyFields(t *testing.T) {
	a := testArticle("x")
	a.Description, a.Authors, a.ReadingTime = "", nil, 0
	chapter := build(t, a, noImages)["OEBPS/Text/entry.xhtml"]
	parseStrict(t, chapter)
	for _, unwanted := range []string{`class="desc"`, "By ", "minute"} {
		if strings.Contains(chapter, unwanted) {
			t.Errorf("chapter contains %q:\n%s", unwanted, chapter)
		}
	}
}

func TestBuild_ReencodedImage(t *testing.T) {
	src := encodePNG(t, photoLike(500, 500, 0xff))
	fetch := func(context.Context, string) ([]byte, string, error) { return src, "image/png", nil }
	files := build(t, testArticle(`<img src="u1"><img src="u1">`), fetch)

	if _, ok := files["OEBPS/Images/img-1.jpg"]; !ok {
		t.Fatalf("no img-1.jpg: %v", keys(files))
	}
	opf := files["OEBPS/content.opf"]
	if !strings.Contains(opf, `href="Images/img-1.jpg" media-type="image/jpeg"`) || strings.Contains(opf, ".png") {
		t.Errorf("manifest:\n%s", opf)
	}
	chapter := files["OEBPS/Text/entry.xhtml"]
	if strings.Count(chapter, `src="../Images/img-1.jpg"`) != 2 || strings.Contains(chapter, ".png") {
		t.Errorf("chapter:\n%s", chapter)
	}
}

func TestBuild_CapAppliesAfterReencode(t *testing.T) {
	src := encodePNG(t, photoLike(1300, 1300, 0xff))
	if len(src) <= 2<<20 {
		t.Fatalf("precondition: PNG is %d bytes, want > 2 MiB", len(src))
	}
	fetch := func(context.Context, string) ([]byte, string, error) { return src, "image/png", nil }
	files := build(t, testArticle(`<img src="a">`), fetch)
	jpg, ok := files["OEBPS/Images/img-1.jpg"]
	if !ok {
		t.Fatalf("not embedded as JPEG: %v", keys(files))
	}
	if len(jpg) > 2<<20 {
		t.Fatalf("precondition: JPEG is %d bytes, want <= 2 MiB", len(jpg))
	}
	t.Logf("PNG %d bytes, JPEG %d bytes", len(src), len(jpg))
}
