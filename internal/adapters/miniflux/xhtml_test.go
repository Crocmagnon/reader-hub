package miniflux

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// parseStrict fails the test unless s is well-formed XML, and returns its text content.
func parseStrict(t *testing.T, s string) string {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(s))
	var text strings.Builder
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return text.String()
		}
		if err != nil {
			t.Fatalf("not well-formed: %v\n%s", err, s)
		}
		if c, ok := tok.(xml.CharData); ok {
			text.Write(c)
		}
	}
}

func keepImg(src string) (string, bool) { return src, true }

func TestXHTML_TagSoup(t *testing.T) {
	cases := []struct {
		in       string
		wantText []string
		wantRaw  []string
	}{
		{
			in:       `<p>Hello&nbsp;world &eacute; <br> line<img src="a.png" alt=x>`,
			wantText: []string{"Hello world é"},
			wantRaw:  []string{`<img src="a.png"`},
		},
		{in: `<ul><li>one<li>two</ul><p>para<p>para2`, wantText: []string{"one", "two", "para2"}},
		{in: `<p>a <b>bold <i>both</b> after</i></p>`, wantText: []string{"after"}},
		{in: `<input disabled> <a href="?a=1&b=2">x</a></br>`},
		{in: `<svg xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="#a"/></svg><P CLASS=x>up</P>`, wantText: []string{"up"}},
	}
	for _, c := range cases {
		out, _ := toXHTML(c.in, keepImg)
		text := parseStrict(t, out)
		for _, w := range c.wantText {
			if !strings.Contains(text, w) {
				t.Errorf("%q: text %q lacks %q", c.in, text, w)
			}
		}
		for _, w := range c.wantRaw {
			if !strings.Contains(out, w) {
				t.Errorf("%q: output %q lacks %q", c.in, out, w)
			}
		}
	}
}

func TestXHTML_DropsEmbedsAndScripts(t *testing.T) {
	in := `<iframe src="https://e.example/v">fallback</iframe><video><source src="v.mp4">txt</video>` +
		`<script>x</script><img srcset="a 1x" src="b">`
	out, _ := toXHTML(in, keepImg)
	parseStrict(t, out)
	for _, bad := range []string{"iframe", "video", "source", "script", "fallback", "srcset"} {
		if strings.Contains(out, bad) {
			t.Errorf("output keeps %q: %s", bad, out)
		}
	}
	if !strings.Contains(out, `<img src="b"`) {
		t.Errorf("img lost its src: %s", out)
	}
}

func TestXHTML_DropsDocumentTags(t *testing.T) {
	out, _ := toXHTML(`<html><head><title>T</title></head><body><p>x</p><frameset><frame src="f">fb</frame></frameset></body></html>`, keepImg)
	parseStrict(t, out)
	for _, bad := range []string{"<html", "<head", "<body", "<title", "<frame ", "fb"} {
		if strings.Contains(out, bad) {
			t.Errorf("output keeps %q: %s", bad, out)
		}
	}
	if !strings.Contains(out, "<p>x</p>") || !strings.Contains(out, "T") {
		t.Errorf("text lost: %s", out)
	}
}

func TestXHTML_RefusedImageKeepsAlt(t *testing.T) {
	out, _ := toXHTML(`<p>a<img src="x" alt="the alt">b</p>`, func(string) (string, bool) { return "", false })
	text := parseStrict(t, out)
	if strings.Contains(out, "<img") || text != "athe altb" {
		t.Errorf("got %s", out)
	}
}

func TestXHTML_UnclosedSiblings(t *testing.T) {
	got, _ := toXHTML(`<ul><li>one<li>two</ul><p>para<p>para2`, keepImg)
	if want := `<div><ul><li>one</li><li>two</li></ul><p>para</p><p>para2</p></div>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestXHTML_Nesting(t *testing.T) {
	cases := map[string]string{
		`<blockquote><p>a<blockquote>b</blockquote>c</blockquote>d`:        `<div><blockquote><p>a<blockquote>b</blockquote>c</p></blockquote>d</div>`,
		`<ul><li>a<ul><li>b</li></ul></li><li>c</li></ul>`:                 `<div><ul><li>a<ul><li>b</li></ul></li><li>c</li></ul></div>`,
		`<div>a<div>b</div>c</div>d`:                                       `<div><div>a<div>b</div>c</div>d</div>`,
		`<form><input name=q><button onclick=x>Go</button></form><meta x>`: `<div>Go</div>`,
	}
	for in, want := range cases {
		if got, _ := toXHTML(in, keepImg); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", in, got, want)
		}
	}
}

func TestXHTML_HostileNestingIsFast(t *testing.T) {
	for _, in := range []string{
		strings.Repeat("<b>", 200_000) + strings.Repeat("</i>", 200_000),
		strings.Repeat("<div><b>", 100_000) + strings.Repeat("</div>", 100_000),
	} {
		start := time.Now()
		out, _ := toXHTML(in, keepImg)
		if d := time.Since(start); d > time.Second {
			t.Errorf("%d bytes took %v", len(in), d)
		}
		parseStrict(t, out)
	}
}

func TestXHTML_BadInputKeepsText(t *testing.T) {
	cases := []struct {
		in, text  string
		truncated bool
	}{
		{"<p>a\x01b\x00c</p>", "abc", false},
		{"<p>1 < 2 and 3<4</p>", "1 < 2 and 3<4", false},
		{"<p>kept <a href=\"x>lost", "kept ", true},
	}
	for _, c := range cases {
		out, truncated := toXHTML(c.in, keepImg)
		if text := parseStrict(t, out); text != c.text || truncated != c.truncated {
			t.Errorf("%q: text %q truncated %v, want %q %v", c.in, text, truncated, c.text, c.truncated)
		}
	}
}

func TestXHTML_Attributes(t *testing.T) {
	in := `<a href="javascript:alert(1)" style="x">j</a><a href="data:text/html,x">d</a>` +
		`<a href=" HTTPS://ok.example/">h</a><a href="mailto:a@b">m</a><a href="#n">f</a>`
	want := `<div><a>j</a><a>d</a><a href=" HTTPS://ok.example/">h</a><a href="mailto:a@b">m</a><a href="#n">f</a></div>`
	if got, _ := toXHTML(in, keepImg); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
