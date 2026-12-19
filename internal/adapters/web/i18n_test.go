package web

import (
	"html/template"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/text/language"
)

func TestLoadLocales_RealCatalogs(t *testing.T) {
	sub, err := fs.Sub(localeFS, "locales")
	if err != nil {
		t.Fatal(err)
	}
	ls, err := loadLocales(sub)
	if err != nil {
		t.Fatalf("loadLocales: %v", err)
	}
	if ls.list[0].lang() != "en" {
		t.Errorf("first locale = %q, want en", ls.list[0].lang())
	}
}

func TestLoadLocales_Errors(t *testing.T) {
	tests := []struct {
		name string
		fsys fstest.MapFS
		want string
	}{
		{"key mismatch", fstest.MapFS{
			"en.json": {Data: []byte(`{"a":"A","b":"B"}`)},
			"fr.json": {Data: []byte(`{"a":"A"}`)},
		}, `fr.json: missing key "b"`},
		{"mismatch names the real file", fstest.MapFS{
			"en.json":    {Data: []byte(`{"a":"A","b":"B"}`)},
			"fr-fr.json": {Data: []byte(`{"a":"A"}`)},
		}, `fr-fr.json: missing key "b"`},
		{"same language twice", fstest.MapFS{
			"en.json": {Data: []byte(`{"a":"A"}`)},
			"fr.json": {Data: []byte(`{"a":"A"}`)},
			"FR.json": {Data: []byte(`{"a":"A"}`)},
		}, "FR.json and fr.json"},
		{"extra key", fstest.MapFS{
			"en.json": {Data: []byte(`{"a":"A"}`)},
			"fr.json": {Data: []byte(`{"a":"A","z":"Z"}`)},
		}, `unexpected key "z"`},
		{"missing verb", fstest.MapFS{
			"en.json": {Data: []byte(`{"a":"%d items for %s"}`)},
			"fr.json": {Data: []byte(`{"a":"%d éléments"}`)},
		}, `fr.json: key "a": verbs [%d %s]`},
		{"swapped verbs", fstest.MapFS{
			"en.json": {Data: []byte(`{"a":"%d items for %s"}`)},
			"fr.json": {Data: []byte(`{"a":"%s éléments pour %d"}`)},
		}, `fr.json: key "a": verbs`},
		{"no english", fstest.MapFS{
			"fr.json": {Data: []byte(`{"a":"A"}`)},
		}, "en.json"},
		{"not flat", fstest.MapFS{
			"en.json": {Data: []byte(`{"a":{"b":"B"}}`)},
		}, "en.json"},
		{"bad tag", fstest.MapFS{
			"en.json":        {Data: []byte(`{"a":"A"}`)},
			"not a tag.json": {Data: []byte(`{"a":"A"}`)},
		}, "not a tag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadLocales(tt.fsys)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func testLocales(t *testing.T) *locales {
	t.Helper()
	ls, err := loadLocales(fstest.MapFS{
		"en.json": {Data: []byte(`{"a":"A"}`)},
		"fr.json": {Data: []byte(`{"a":"A"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return ls
}

func TestMatch(t *testing.T) {
	ls := testLocales(t)
	tests := map[string]string{
		"":                   "en",
		"*":                  "en",
		";;;":                "en",
		"de":                 "en",
		"fr":                 "fr",
		"fr-CA":              "fr",
		"fr-FR,fr;q=0.9":     "fr",
		"en;q=0.5, fr;q=0.9": "fr",
		"en-GB":              "en",
	}
	for header, want := range tests {
		t.Run(header, func(t *testing.T) {
			if got := ls.match(header).lang(); got != want {
				t.Errorf("match(%q) = %q, want %q", header, got, want)
			}
		})
	}
}

func TestT(t *testing.T) {
	l := &locale{msgs: map[string]string{
		"plain": "hello",
		"pct":   "50 %",
		"items": "%d items",
	}}
	tests := []struct {
		name string
		key  string
		args []any
		want string
	}{
		{"no args", "plain", nil, "hello"},
		{"percent without args", "pct", nil, "50 %"},
		{"args", "items", []any{3}, "3 items"},
		{"missing key", "nope", nil, "nope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := l.t(tt.key, tt.args...); got != tt.want {
				t.Errorf("t(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestT_EscapedByTemplate(t *testing.T) {
	l := &locale{msgs: map[string]string{"k": "<b>x</b>"}}
	tmpl := template.Must(template.New("x").Funcs(template.FuncMap{"t": l.t}).Parse(`{{t "k"}}`))
	var sb strings.Builder
	if err := tmpl.Execute(&sb, nil); err != nil {
		t.Fatal(err)
	}
	if want := "&lt;b&gt;x&lt;/b&gt;"; sb.String() != want {
		t.Errorf("got %q, want %q", sb.String(), want)
	}
}

var (
	templateKeys = regexp.MustCompile(`(?:\{\{|\()\s*(t|plural) "([^"]+)"`)
	goKeys       = regexp.MustCompile(`\.(t|plural)\("([^"]+)"`)
)

// TestCatalog_KeysUsed fails on a key that templates or code ask for and en.json lacks.
func TestCatalog_KeysUsed(t *testing.T) {
	sub, err := fs.Sub(localeFS, "locales")
	if err != nil {
		t.Fatal(err)
	}
	ls, err := loadLocales(sub)
	if err != nil {
		t.Fatal(err)
	}
	en := ls.list[0].msgs
	check := func(where, fn, key string) {
		t.Helper()
		keys := []string{key}
		if fn == "plural" {
			keys = []string{key + ".one", key + ".other"}
		}
		for _, k := range keys {
			if _, ok := en[k]; !ok {
				t.Errorf("%s: key %q is not in en.json", where, k)
			}
		}
	}

	tmpls, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil || len(tmpls) == 0 {
		t.Fatalf("templates: %v, %v", tmpls, err)
	}
	for _, f := range tmpls {
		b, err := fs.ReadFile(templateFS, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range templateKeys.FindAllStringSubmatch(string(b), -1) {
			check(f, m[1], m[2])
		}
	}

	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range goKeys.FindAllStringSubmatch(string(b), -1) {
			check(f.Name(), m[1], m[2])
		}
	}

	for _, key := range problemMessages {
		check("problemMessages", "t", key)
	}
	for _, o := range statusOptions {
		check("statusOptions", "t", o.label)
	}
	for _, key := range stepNames {
		check("stepNames", "t", key)
	}
}

func TestPlural(t *testing.T) {
	l := &locale{tag: language.English, msgs: map[string]string{"k.one": "%d doc of %s", "k.other": "%d docs of %s"}}
	fr := &locale{tag: language.French, msgs: l.msgs}
	tests := []struct {
		l    *locale
		n    int
		want string
	}{{l, 0, "0 docs of x"}, {l, 1, "1 doc of x"}, {l, 2, "2 docs of x"}, {fr, 0, "0 doc of x"}, {fr, 1, "1 doc of x"}, {fr, 2, "2 docs of x"}}
	for _, tt := range tests {
		if got := tt.l.plural("k", tt.n, "x"); got != tt.want {
			t.Errorf("%s plural(%d) = %q, want %q", tt.l.tag, tt.n, got, tt.want)
		}
	}
}
