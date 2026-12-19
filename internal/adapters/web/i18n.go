package web

import (
	"embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"

	"github.com/Crocmagnon/reader-hub/internal/domain/hub"
)

//go:embed locales/*.json
var localeFS embed.FS

const fallbackLocale = "en"

// locale is one translation catalog.
type locale struct {
	tag  language.Tag
	msgs map[string]string
	file string
}

// t returns the text for key, filled with args when given. A missing key
// yields the key itself so that a page never shows an empty string.
func (l *locale) t(key string, args ...any) string {
	msg, ok := l.msgs[key]
	if !ok {
		return key
	}
	if len(args) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, args...)
}

// plural returns the text of key+".one" or key+".other" by the language's
// cardinal rule for n, filled with n then args.
func (l *locale) plural(key string, n int, args ...any) string {
	suffix := ".other"
	if plural.Cardinal.MatchPlural(l.tag, n, 0, 0, 0, 0) == plural.One {
		suffix = ".one"
	}
	return l.t(key+suffix, append([]any{n}, args...)...)
}

// repeatName is what a repeating group generates collections by, as text.
func (l *locale) repeatName(by hub.RepeatKey) string {
	switch by {
	case hub.RepeatLabel:
		return l.t("repeat.label")
	case hub.RepeatAuthor:
		return l.t("repeat.author")
	default:
		return l.t("repeat.series")
	}
}

// lang is the BCP 47 tag, for the html lang attribute.
func (l *locale) lang() string {
	return l.tag.String()
}

// locales is the set of available catalogs, English first.
type locales struct {
	list    []*locale
	matcher language.Matcher
}

// loadLocales reads one <tag>.json catalog per language at the root of fsys.
// English must exist and every catalog must have exactly its keys.
func loadLocales(fsys fs.FS) (*locales, error) {
	files, err := fs.Glob(fsys, "*.json")
	if err != nil {
		return nil, err
	}
	var list []*locale
	for _, file := range files {
		name := strings.TrimSuffix(file, ".json")
		tag, err := language.Parse(name)
		if err != nil {
			return nil, fmt.Errorf("locale file %s: not a language tag: %w", file, err)
		}
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			return nil, err
		}
		var msgs map[string]string
		if err := json.Unmarshal(data, &msgs); err != nil {
			return nil, fmt.Errorf("locale file %s: %w", file, err)
		}
		if i := slices.IndexFunc(list, func(l *locale) bool { return l.tag == tag }); i >= 0 {
			return nil, fmt.Errorf("locale files %s and %s are the same language %s", list[i].file, file, tag)
		}
		list = append(list, &locale{tag: tag, msgs: msgs, file: file})
	}

	i := slices.IndexFunc(list, func(l *locale) bool { return l.lang() == fallbackLocale })
	if i < 0 {
		return nil, errors.New("locale file " + fallbackLocale + ".json is missing")
	}
	list[0], list[i] = list[i], list[0]
	for _, l := range list[1:] {
		if err := sameKeys(list[0].msgs, l.msgs); err != nil {
			return nil, fmt.Errorf("locale file %s: %w", l.file, err)
		}
	}

	tags := make([]language.Tag, len(list))
	for i, l := range list {
		tags[i] = l.tag
	}
	return &locales{list: list, matcher: language.NewMatcher(tags)}, nil
}

var verbRe = regexp.MustCompile(`%%|%[-+# 0-9.]*[a-zA-Z]`)

// verbs lists the fmt verbs of msg in order, ignoring a literal %%.
func verbs(msg string) []string {
	var out []string
	for _, v := range verbRe.FindAllString(msg, -1) {
		if v != "%%" {
			out = append(out, v)
		}
	}
	return out
}

// sameKeys checks that got has exactly the keys of ref, each with the same
// fmt verbs in the same order.
func sameKeys(ref, got map[string]string) error {
	for _, k := range slices.Sorted(maps.Keys(ref)) {
		msg, ok := got[k]
		if !ok {
			return fmt.Errorf("missing key %q", k)
		}
		if want, have := verbs(ref[k]), verbs(msg); !slices.Equal(want, have) {
			return fmt.Errorf("key %q: verbs %v expected, got %v", k, want, have)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(got)) {
		if _, ok := ref[k]; !ok {
			return fmt.Errorf("unexpected key %q", k)
		}
	}
	return nil
}

// match picks the catalog that best fits an Accept-Language header, English
// when none does or the header is invalid.
func (ls *locales) match(acceptLanguage string) *locale {
	tags, _, err := language.ParseAcceptLanguage(acceptLanguage)
	if err != nil || len(tags) == 0 {
		return ls.list[0]
	}
	_, i, _ := ls.matcher.Match(tags...)
	return ls.list[i]
}

// percent formats a fraction from 0 to 1, rounded down: 0.996 is not done yet.
func (l *locale) percent(f float64) string {
	return l.t("format.percent", int(math.Floor(f*100+1e-9))) // 1e-9: 0.29*100 is 28.999…
}
