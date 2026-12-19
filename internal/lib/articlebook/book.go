// Package articlebook renders an article as an EPUB with Readeck's layout and stylesheet.
package articlebook

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/xml"
	"fmt"
	"html/template"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/lib/articlebook/epub"
)

// Article is what Build renders.
type Article struct {
	ID          string // the complete dc:identifier, e.g. "urn:reader-hub:miniflux:<uid>"
	Title, Site string
	URL, Lang   string
	Description string
	Authors     []string
	Date        time.Time
	ReadingTime int
	HTML        string
}

// FetchImage downloads an image of an article and returns its bytes and media type.
type FetchImage func(ctx context.Context, url string) (data []byte, mediaType string, err error)

// Limits bound the images a book embeds. A zero field bounds nothing.
type Limits struct {
	ImageBytes int // one image
	TotalBytes int // all images of the book
	Timeout    time.Duration
}

// ImageExt maps the media types an EPUB may embed to their file extension.
var ImageExt = map[string]string{
	"image/jpeg":    "jpg",
	"image/png":     "png",
	"image/gif":     "gif",
	"image/webp":    "webp",
	"image/svg+xml": "svg",
}

var (
	//go:embed stylesheet.css
	stylesheet string
	//go:embed chapter.html.tmpl
	chapterSource string
	chapterTmpl   = template.Must(template.New("chapter").Parse(chapterSource))
)

type embedded struct {
	name, mediaType string
	data            []byte
}

// Build renders an article as an EPUB. Its images are fetched and embedded; one that
// cannot be fetched, or would exceed the limits, is replaced by its alt text and never
// fails the build.
func Build(ctx context.Context, a Article, fetch FetchImage, lim Limits) ([]byte, error) {
	if lim.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, lim.Timeout)
		defer cancel()
	}

	var images []embedded
	local := map[string]string{} // src → path from the chapter; "" when dropped
	total := 0
	content, truncated := toXHTML(a.HTML, func(src string) (string, bool) {
		if p, seen := local[src]; seen {
			return p, p != ""
		}
		local[src] = ""
		if lim.TotalBytes > 0 && total >= lim.TotalBytes {
			return "", false
		}
		data, mediaType, err := fetch(ctx, src)
		if err != nil {
			slog.Warn("articlebook: image dropped", "article", a.ID, "url", a.URL, "src", shorten(src), "err", err)
			return "", false
		}
		if jpg, mt, size := reencode(data, mediaType); mt != mediaType {
			slog.Info("articlebook: image reencoded", "article", a.ID, "url", a.URL, "src", shorten(src), "from", len(data), "to", len(jpg), "width", size.X, "height", size.Y)
			data, mediaType = jpg, mt
		}
		ext, isImage := ImageExt[mediaType]
		if !isImage || (lim.ImageBytes > 0 && len(data) > lim.ImageBytes) ||
			(lim.TotalBytes > 0 && total+len(data) > lim.TotalBytes) {
			return "", false
		}
		total += len(data)
		name := fmt.Sprintf("Images/img-%d.%s", len(images)+1, ext)
		images = append(images, embedded{name: name, mediaType: mediaType, data: data})
		local[src] = "../" + name
		return local[src], true
	})
	if truncated {
		slog.Warn("articlebook: content truncated at an HTML syntax error", "article", a.ID, "url", a.URL)
	}

	// Text XML cannot carry would make the chapter unreadable.
	a.Title, a.Site, a.URL, a.Lang = xmlChars(a.Title), xmlChars(a.Site), xmlChars(a.URL), xmlChars(a.Lang)
	a.Description = xmlChars(a.Description)
	authors := make([]string, 0, len(a.Authors))
	for _, name := range a.Authors {
		if name != "" {
			authors = append(authors, xmlChars(name))
		}
	}
	lang := a.Lang
	if lang == "" {
		lang = "und"
	}
	host := a.URL
	if u, err := url.Parse(a.URL); err == nil && u.Host != "" {
		host = u.Host
	}
	date := ""
	if !a.Date.IsZero() {
		date = a.Date.Format("2006-01-02")
	}
	chapter := bytes.NewBufferString(xml.Header)
	if err := chapterTmpl.Execute(chapter, map[string]any{
		"Lang":        lang,
		"Title":       a.Title,
		"Site":        a.Site,
		"Date":        date,
		"Description": a.Description,
		"Authors":     strings.Join(authors, ", "),
		"ReadingTime": a.ReadingTime,
		"URL":         a.URL,
		"Host":        host,
		"Content":     template.HTML(content), // well-formed XHTML from toXHTML
	}); err != nil {
		return nil, fmt.Errorf("render chapter: %w", err)
	}

	var out bytes.Buffer
	w := epub.New(&out)
	if err := w.Bootstrap(); err != nil {
		return nil, err
	}
	w.SetTitle(a.Title)
	w.SetCreator(a.Site)
	w.SetLanguage(lang)
	w.SetID(a.ID)
	if err := w.AddFile("stylesheet", "Styles/stylesheet.css", "text/css", strings.NewReader(stylesheet)); err != nil {
		return nil, err
	}
	if err := w.AddChapter("entry", a.Title, "Text/entry.xhtml", chapter); err != nil {
		return nil, err
	}
	for i, img := range images {
		if err := w.AddImage("img-"+strconv.Itoa(i+1), img.name, img.mediaType, bytes.NewReader(img.data)); err != nil {
			return nil, err
		}
	}
	if err := w.WritePackage(); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shorten keeps a data: URI from flooding the logs.
func shorten(src string) string {
	if len(src) > 64 {
		return src[:64] + "…"
	}
	return src
}
