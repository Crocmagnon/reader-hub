package files

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// Spine returns the reading order of the stored EPUB v: each spine document's
// hash and text length.
func (s *Store) Spine(v reading.FileVersion) (reading.Spine, error) {
	p, err := s.path(v)
	if err != nil {
		return reading.Spine{}, err
	}
	z, err := zip.OpenReader(p)
	if errors.Is(err, fs.ErrNotExist) {
		return reading.Spine{}, fmt.Errorf("file version %s: %w", v, hub.ErrNotFound)
	}
	if err != nil {
		return reading.Spine{}, fmt.Errorf("epub %s: %w", v, err)
	}
	defer func() { _ = z.Close() }()
	hrefs, err := spineHrefs(&z.Reader)
	if err != nil {
		return reading.Spine{}, fmt.Errorf("epub %s: %w", v, err)
	}
	sp := reading.Spine{File: v}
	for _, href := range hrefs {
		b, err := readEntry(&z.Reader, href)
		if err != nil {
			return reading.Spine{}, fmt.Errorf("epub %s: %w", v, err)
		}
		n, err := textLen(b)
		if err != nil {
			// ponytail: an unreadable chapter counts its markup too, so it weighs more than
			// it should; text lengths only feed percentages, so it beats an unknown spine.
			n = utf8.RuneCount(b)
		}
		sum := sha256.Sum256(b)
		sp.Docs = append(sp.Docs, reading.SpineDoc{Hash: hex.EncodeToString(sum[:]), TextLen: n})
	}
	return sp, nil
}

// spineHrefs returns the zip paths of the spine documents, in reading order.
func spineHrefs(z *zip.Reader) ([]string, error) {
	var container struct {
		Rootfiles []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := unmarshalEntry(z, "META-INF/container.xml", &container); err != nil {
		return nil, err
	}
	if len(container.Rootfiles) == 0 {
		return nil, errors.New("container.xml names no rootfile")
	}
	opfPath := container.Rootfiles[0].FullPath
	var opf struct {
		Items []struct {
			ID   string `xml:"id,attr"`
			Href string `xml:"href,attr"`
		} `xml:"manifest>item"`
		Itemrefs []struct {
			IDRef string `xml:"idref,attr"`
		} `xml:"spine>itemref"`
	}
	if err := unmarshalEntry(z, opfPath, &opf); err != nil {
		return nil, err
	}
	hrefByID := map[string]string{}
	for _, it := range opf.Items {
		hrefByID[it.ID] = it.Href
	}
	var out []string
	for _, ref := range opf.Itemrefs {
		href, ok := hrefByID[ref.IDRef]
		if !ok {
			return nil, fmt.Errorf("spine item %q is not in the manifest", ref.IDRef)
		}
		href, _, _ = strings.Cut(href, "#")
		href, err := url.PathUnescape(href)
		if err != nil {
			return nil, fmt.Errorf("spine item %q: %w", ref.IDRef, err)
		}
		out = append(out, path.Join(path.Dir(opfPath), href))
	}
	return out, nil
}

func readEntry(z *zip.Reader, name string) ([]byte, error) {
	f, err := z.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

func unmarshalEntry(z *zip.Reader, name string, v any) error {
	b, err := readEntry(z, name)
	if err != nil {
		return err
	}
	if err := newDecoder(b).Decode(v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// textLen counts the code points of the text outside head, script and style,
// whitespace runs collapsed to one space. Each text chunk is followed by a
// space, so an inline tag inside a word adds one: an accepted approximation.
func textLen(b []byte) (int, error) {
	d := newDecoder(b)
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	var text strings.Builder
	skip := 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if skipped(t.Name) {
				skip++
			}
		case xml.EndElement:
			if skipped(t.Name) && skip > 0 {
				skip--
			}
		case xml.CharData:
			if skip == 0 {
				text.Write(t)
				text.WriteByte(' ')
			}
		}
	}
	return utf8.RuneCountInString(strings.Join(strings.Fields(text.String()), " ")), nil
}

func newDecoder(b []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.CharsetReader = latin1
	return d
}

// latin1 decodes ISO-8859-1 and windows-1252 to UTF-8, each byte as the code
// point of the same value: windows-1252's 0x80-0x9F become control characters
// instead of quotes and dashes (0x85 even a space): text lengths barely move.
func latin1(charset string, r io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1", "windows-1252", "cp1252":
	default:
		return nil, fmt.Errorf("unsupported encoding %q", charset)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = rune(c)
	}
	return strings.NewReader(string(rs)), nil
}

func skipped(n xml.Name) bool {
	switch strings.ToLower(n.Local) {
	case "head", "script", "style":
		return true
	}
	return false
}
