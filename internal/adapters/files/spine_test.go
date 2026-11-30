package files

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// epub builds a zip of the given entries, in order.
func epub(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		f, err := w.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestFiles_Spine(t *testing.T) {
	const (
		ch1 = `<html><head><title>T</title><style>p{}</style></head><body><p>Hello   world</p><script>x()</script><p>é</p></body></html>`
		ch2 = `<html><body><p>Two</p></body></html>`
	)
	b := epub(t,
		[2]string{"mimetype", "application/epub+zip"},
		[2]string{"META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`},
		[2]string{"OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <manifest>
    <item id="ch2" href="Text/ch2.xhtml#top" media-type="application/xhtml+xml"/>
    <item id="ch1" href="Text/ch%201.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine><itemref idref="ch1"/><itemref idref="ch2"/></spine>
</package>`},
		[2]string{"OEBPS/Text/ch 1.xhtml", ch1},
		[2]string{"OEBPS/Text/ch2.xhtml", ch2},
	)
	s := New(t.TempDir())
	v, _, err := s.Put(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Spine(v)
	if err != nil {
		t.Fatal(err)
	}
	want := reading.Spine{File: v, Docs: []reading.SpineDoc{{Hash: sha(ch1), TextLen: 13}, {Hash: sha(ch2), TextLen: 3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestFiles_SpineNotEPUB(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Spine(reading.FileVersion(sha("absent"))); !errors.Is(err, hub.ErrNotFound) {
		t.Errorf("missing file: %v, want ErrNotFound", err)
	}
	for name, content := range map[string][]byte{
		"plain bytes":   []byte("not a zip"),
		"no container":  epub(t, [2]string{"mimetype", "application/epub+zip"}),
		"missing entry": epub(t, [2]string{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`}, [2]string{"c.opf", `<package><manifest><item id="a" href="a.xhtml"/></manifest><spine><itemref idref="a"/></spine></package>`}),
	} {
		v, _, err := s.Put(strings.NewReader(string(content)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Spine(v); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// TestFiles_SpineEncodings: a Latin-1 or windows-1252 declaration is read, and
// a chapter whose text cannot be read gets an estimated length instead of
// failing the whole spine.
func TestFiles_SpineEncodings(t *testing.T) {
	const (
		latin1  = "<?xml version=\"1.0\" encoding=\"iso-8859-1\"?><html><body><p>\xe9t\xe9</p></body></html>"
		cp1252  = "<?xml version=\"1.0\" encoding=\"windows-1252\"?><html><body><p>\x93ok\x94</p></body></html>"
		broken  = "<html><body><p>caf\xe9</p></body></html>"
		good    = `<html><body><p>Two</p></body></html>`
		opfHead = "<?xml version=\"1.0\" encoding=\"windows-1252\"?>\n<package><manifest>"
	)
	b := epub(t,
		[2]string{"META-INF/container.xml", `<container><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`},
		[2]string{"c.opf", opfHead + "<item id=\"a\" href=\"a.xhtml\" title=\"\xe9\"/><item id=\"b\" href=\"b.xhtml\"/><item id=\"c\" href=\"c.xhtml\"/><item id=\"d\" href=\"d.xhtml\"/></manifest><spine><itemref idref=\"a\"/><itemref idref=\"b\"/><itemref idref=\"c\"/><itemref idref=\"d\"/></spine></package>"},
		[2]string{"a.xhtml", latin1},
		[2]string{"b.xhtml", cp1252},
		[2]string{"c.xhtml", broken},
		[2]string{"d.xhtml", good},
	)
	s := New(t.TempDir())
	v, _, err := s.Put(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Spine(v)
	if err != nil {
		t.Fatal(err)
	}
	want := reading.Spine{File: v, Docs: []reading.SpineDoc{
		{Hash: sha(latin1), TextLen: 3},
		{Hash: sha(cp1252), TextLen: 4},
		{Hash: sha(broken), TextLen: len(broken)},
		{Hash: sha(good), TextLen: 3},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
