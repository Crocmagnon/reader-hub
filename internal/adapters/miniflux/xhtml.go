package miniflux

import (
	"encoding/xml"
	"slices"
	"strings"
)

// Elements dropped with everything inside them: no e-reader plays them, and their
// fallback content is usually "your browser does not support…".
var skippedSubtrees = []string{"iframe", "video", "audio", "object", "script", "style"}

// Elements dropped alone: they are void in HTML, so they have no subtree to skip.
var droppedVoids = []string{"embed", "source", "track"}

// toXHTML turns an entry's HTML, which need not be well-formed XML (unclosed <p> and
// <li>, <br>, &nbsp;, unquoted attributes, stray end tags), into a well-formed XHTML
// fragment wrapped in a <div>. img maps an <img>'s src to the path to write instead; when
// it refuses, the image is replaced by its alt text.
func toXHTML(html string, img func(src string) (local string, ok bool)) string {
	d := xml.NewDecoder(strings.NewReader(html))
	d.Strict = false
	d.Entity = xml.HTMLEntity

	var out strings.Builder
	stack := []string{"div"}
	out.WriteString("<div>")
	var skip string // the element whose subtree is being skipped
	depth := 0

	for {
		tok, err := d.RawToken()
		if err != nil { // io.EOF or a syntax error: keep what was read so far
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
			if slices.Contains(droppedVoids, name) {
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
			if (name == "p" || name == "li") && stack[len(stack)-1] == name { // <li>one<li>two
				out.WriteString("</" + name + ">")
				stack = stack[:len(stack)-1]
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
			if slices.Contains(xml.HTMLAutoClose, name) {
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
			i := slices.Index(stack, name)
			if i <= 0 { // absent, a void element, or our own <div>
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
	return out.String()
}

// cleanAttrs returns the attributes worth keeping, by lower-case name: no prefixed ones,
// no event handlers, no responsive image sources (only src is fetched). The first of
// repeated attributes wins.
func cleanAttrs(attrs []xml.Attr) map[string]string {
	kept := map[string]string{}
	for _, a := range attrs {
		k := strings.ToLower(a.Name.Local)
		if a.Name.Space != "" || k == "xmlns" || k == "srcset" || k == "sizes" || strings.HasPrefix(k, "on") {
			continue
		}
		if _, dup := kept[k]; !dup {
			kept[k] = a.Value
		}
	}
	return kept
}
