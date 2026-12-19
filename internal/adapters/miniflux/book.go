package miniflux

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/lib/articlebook"
)

// entry is a Miniflux entry, as its API returns it.
type entry struct {
	ID          int64     `json:"id"`
	Status      string    `json:"status"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	Author      string    `json:"author"`
	Content     string    `json:"content"`
	Language    string    `json:"language"`
	CreatedAt   time.Time `json:"created_at"`
	ReadingTime int       `json:"reading_time"`
	Feed        feed      `json:"feed"`
}

type feed struct {
	Title    string   `json:"title"`
	SiteURL  string   `json:"site_url"`
	Category category `json:"category"`
}

type category struct {
	Title string `json:"title"`
}

// limits bound the images of an entry's EPUB.
var limits = articlebook.Limits{ImageBytes: 2 << 20, TotalBytes: 5 << 20, Timeout: 60 * time.Second}

// entryUID identifies an entry across reader-hub databases: Miniflux IDs are only unique
// within one Miniflux instance, so the feed's site URL takes part.
func entryUID(siteURL string, id int64) string {
	sum := sha256.Sum256([]byte(siteURL + "\x00" + strconv.FormatInt(id, 10)))
	return hex.EncodeToString(sum[:])[:32]
}

// article converts the entry to what articlebook renders.
func (e entry) article() articlebook.Article {
	a := articlebook.Article{
		ID:          "urn:reader-hub:miniflux:" + entryUID(e.Feed.SiteURL, e.ID),
		Title:       e.Title,
		Site:        e.Feed.Title,
		URL:         e.URL,
		Lang:        e.Language,
		Date:        e.CreatedAt,
		ReadingTime: e.ReadingTime,
		HTML:        e.Content,
	}
	if e.Author != "" {
		a.Authors = []string{e.Author}
	}
	return a
}
