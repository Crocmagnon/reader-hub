package articlebook

import (
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
)

// Elements dropped with everything inside them: no e-reader plays them, and their
// fallback content is usually "your browser does not support…".
var skippedSubtrees = []string{"iframe", "video", "audio", "object", "script", "style", "frame", "frameset", "head", "title"}

// Elements whose tags are dropped, keeping their text: void media sources (no subtree to
// skip), and document-level or interactive elements that have no business in a book.
var droppedTags = []string{"embed", "source", "track", "link", "meta", "base", "form", "input", "button", "html", "body"}

// maxDepth caps the open elements: deeper start tags are dropped and only their text is
// kept, so that closing tags scan a bounded stack and hostile nesting stays linear.
const maxDepth = 256

// toXHTML turns an entry's HTML, which need not be well-formed XML (unclosed <p> and
// <li>, <br>, &nbsp;, unquoted attributes, stray end tags), into a well-formed XHTML
// fragment wrapped in a <div>. img maps an <img>'s src to the path to write instead; when
// it refuses, the image is replaced by its alt text. truncated reports a syntax error the
// conversion stopped at, keeping what came before.
func toXHTML(html string, img func(src string) (local string, ok bool)) (xhtml string, truncated bool) {
	d := xml.NewDecoder(strings.NewReader(escapeStrayLT(xmlChars(html))))
	d.Strict = false
	d.Entity = xml.HTMLEntity

	var out strings.Builder
	stack := []string{"div"}
	out.WriteString("<div>")
	var skip string // the element whose subtree is being skipped
	depth := 0

	for {
		tok, err := d.RawToken()
		if err != nil {
			truncated = !errors.Is(err, io.EOF)
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Space != "" {
				continue
			}
			name := strings.ToLower(t.Name.Local)
			if skip != "" {
				if name == skip {
					depth++
				}
				continue
			}
			if slices.Contains(skippedSubtrees, name) {
				skip, depth = name, 1
				continue
			}
			if slices.Contains(droppedTags, name) {
				continue
			}
			attrs := cleanAttrs(t.Attr)
			if name == "img" {
				local, ok := img(attrs["src"])
				if !ok {
					_ = xml.EscapeText(&out, []byte(attrs["alt"]))
					continue
				}
				out.WriteString(`<img src="`)
				_ = xml.EscapeText(&out, []byte(local))
				out.WriteString(`" alt="`)
				_ = xml.EscapeText(&out, []byte(attrs["alt"]))
				out.WriteString(`"/>`)
				continue
			}
			void := slices.Contains(xml.HTMLAutoClose, name)
			if (name == "p" || name == "li") && stack[len(stack)-1] == name { // <li>one<li>two
				out.WriteString("</" + name + ">")
				stack = stack[:len(stack)-1]
			}
			if !void && len(stack) >= maxDepth {
				continue
			}
			out.WriteString("<" + name)
			for _, a := range t.Attr {
				k := strings.ToLower(a.Name.Local)
				if v, ok := attrs[k]; ok {
					out.WriteString(" " + k + `="`)
					_ = xml.EscapeText(&out, []byte(v))
					out.WriteString(`"`)
					delete(attrs, k) // a repeated attribute is written once
				}
			}
			if void {
				out.WriteString("/>")
			} else {
				out.WriteString(">")
				stack = append(stack, name)
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if skip != "" {
				if name == skip {
					if depth--; depth == 0 {
						skip = ""
					}
				}
				continue
			}
			i := len(stack) - 1 // the innermost open element of that name
			for i > 0 && stack[i] != name {
				i--
			}
			if i == 0 { // absent, a void element, or our own <div>
				continue
			}
			for len(stack) > i {
				out.WriteString("</" + stack[len(stack)-1] + ">")
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if skip == "" {
				_ = xml.EscapeText(&out, t)
			}
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		out.WriteString("</" + stack[i] + ">")
	}
	return out.String(), truncated
}

// cleanAttrs returns the attributes worth keeping, by lower-case name: no prefixed ones,
// no event handlers, styles or responsive image sources (only src is fetched), and links
// only to the web, mail or the same document. The first of repeated attributes wins.
func cleanAttrs(attrs []xml.Attr) map[string]string {
	kept := map[string]string{}
	for _, a := range attrs {
		k := strings.ToLower(a.Name.Local)
		if a.Name.Space != "" || k == "xmlns" || k == "style" || k == "srcset" || k == "sizes" ||
			strings.HasPrefix(k, "on") || (k == "href" && !safeHref(a.Value)) {
			continue
		}
		if _, dup := kept[k]; !dup {
			kept[k] = a.Value
		}
	}
	return kept
}

func safeHref(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") ||
		strings.HasPrefix(v, "mailto:") || strings.HasPrefix(v, "#")
}

// xmlChars drops the characters XML cannot carry (control characters, invalid UTF-8
// becomes U+FFFD): the decoder would stop at them, and an e-reader would refuse them.
func xmlChars(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 {
			return r
		}
		return -1
	}, s)
}

// escapeStrayLT escapes a '<' that cannot start a tag ("1 < 2"), where the decoder would
// stop; browsers show it as text.
func escapeStrayLT(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if s[i] == '<' && (i+1 == len(s) || !isTagStart(s[i+1])) {
			b.WriteString("&lt;")
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isTagStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '/' || c == '!' || c == '?'
}
