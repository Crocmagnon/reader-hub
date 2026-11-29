package miniflux

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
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
		out := toXHTML(c.in, keepImg)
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
	out := toXHTML(in, keepImg)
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

func TestXHTML_RefusedImageKeepsAlt(t *testing.T) {
	out := toXHTML(`<p>a<img src="x" alt="the alt">b</p>`, func(string) (string, bool) { return "", false })
	text := parseStrict(t, out)
	if strings.Contains(out, "<img") || text != "athe altb" {
		t.Errorf("got %s", out)
	}
}

func TestXHTML_UnclosedSiblings(t *testing.T) {
	got := toXHTML(`<ul><li>one<li>two</ul><p>para<p>para2`, keepImg)
	if want := `<div><ul><li>one</li><li>two</li></ul><p>para</p><p>para2</p></div>`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
