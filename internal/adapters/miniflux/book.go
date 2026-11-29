package miniflux

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"html/template"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/adapters/miniflux/epub"
)

// entry is a Miniflux entry, as its API returns it.
type entry struct {
	ID        int64     `json:"id"`
	Status    string    `json:"status"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Author    string    `json:"author"`
	Content   string    `json:"content"`
	Language  string    `json:"language"`
	CreatedAt time.Time `json:"created_at"`
	Feed      feed      `json:"feed"`
}

type feed struct {
	Title    string   `json:"title"`
	SiteURL  string   `json:"site_url"`
	Category category `json:"category"`
}

type category struct {
	Title string `json:"title"`
}

// fetchImage downloads an image of an entry and returns its bytes and media type.
type fetchImage func(ctx context.Context, url string) (data []byte, mediaType string, err error)

const (
	maxImageBytesTotal = 5 << 20
	imagesTimeout      = 60 * time.Second
)

var (
	//go:embed stylesheet.css
	stylesheet string
	//go:embed chapter.html.tmpl
	chapterSource string
	chapterTmpl   = template.Must(template.New("chapter").Parse(chapterSource))
)

// entryUID identifies an entry across reader-hub databases: Miniflux IDs are only unique
// within one Miniflux instance, so the feed's site URL takes part.
func entryUID(siteURL string, id int64) string {
	sum := sha256.Sum256([]byte(siteURL + "\x00" + strconv.FormatInt(id, 10)))
	return hex.EncodeToString(sum[:])[:32]
}

type image struct {
	name, mediaType string
	data            []byte
}

// buildEPUB renders an entry as an EPUB with Readeck's layout and stylesheet. Its images
// are fetched and embedded; one that cannot be fetched, or would exceed the entry's
// budget, is replaced by its alt text and never fails the build.
func buildEPUB(ctx context.Context, e entry, fetch fetchImage) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, imagesTimeout)
	defer cancel()

	var images []image
	local := map[string]string{} // src → path from the chapter; "" when dropped
	total := 0
	content, truncated := toXHTML(e.Content, func(src string) (string, bool) {
		if p, seen := local[src]; seen {
			return p, p != ""
		}
		local[src] = ""
		if total >= maxImageBytesTotal {
			return "", false
		}
		data, mediaType, err := fetch(ctx, src)
		ext, isImage := imageExt[mediaType]
		if err != nil {
			slog.Warn("miniflux: image dropped", "entry", e.ID, "err", err)
			return "", false
		}
		if !isImage || total+len(data) > maxImageBytesTotal {
			return "", false
		}
		total += len(data)
		name := fmt.Sprintf("Images/img-%d.%s", len(images)+1, ext)
		images = append(images, image{name: name, mediaType: mediaType, data: data})
		local[src] = "../" + name
		return local[src], true
	})
	if truncated {
		slog.Warn("miniflux: entry content truncated at an HTML syntax error", "entry", e.ID)
	}

	// Text XML cannot carry would make the chapter unreadable.
	e.Title, e.Feed.Title, e.Author = xmlChars(e.Title), xmlChars(e.Feed.Title), xmlChars(e.Author)
	e.URL, e.Language = xmlChars(e.URL), xmlChars(e.Language)
	lang := e.Language
	if lang == "" {
		lang = "und"
	}
	host := e.URL
	if u, err := url.Parse(e.URL); err == nil && u.Host != "" {
		host = u.Host
	}
	date := ""
	if !e.CreatedAt.IsZero() {
		date = e.CreatedAt.Format("2006-01-02")
	}
	chapter := bytes.NewBufferString(xml.Header)
	if err := chapterTmpl.Execute(chapter, map[string]any{
		"Lang":    lang,
		"Title":   e.Title,
		"Site":    e.Feed.Title,
		"Date":    date,
		"Author":  e.Author,
		"URL":     e.URL,
		"Host":    host,
		"Content": template.HTML(content), // well-formed XHTML from toXHTML
	}); err != nil {
		return nil, fmt.Errorf("render chapter: %w", err)
	}

	var out bytes.Buffer
	w := epub.New(&out)
	if err := w.Bootstrap(); err != nil {
		return nil, err
	}
	w.SetTitle(e.Title)
	w.SetCreator(e.Feed.Title)
	w.SetLanguage(lang)
	w.SetID("urn:reader-hub:miniflux:" + entryUID(e.Feed.SiteURL, e.ID))
	if err := w.AddFile("stylesheet", "Styles/stylesheet.css", "text/css", strings.NewReader(stylesheet)); err != nil {
		return nil, err
	}
	if err := w.AddChapter("entry", e.Title, "Text/entry.xhtml", chapter); err != nil {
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
