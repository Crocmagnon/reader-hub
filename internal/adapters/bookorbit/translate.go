// Package bookorbit talks to BookOrbit and translates its vocabulary for the domain.
package bookorbit

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
	"github.com/Crocmagnon/reader-hub/internal/domain/upstream"
)

// card is the part of a BookOrbit book card (POST /books/query) reader-hub uses.
type card struct {
	ID              int64       `json:"id"`
	Status          string      `json:"status"` // present | missing
	Title           string      `json:"title"`
	Authors         []string    `json:"authors"`
	Language        string      `json:"language"`
	SeriesName      *string     `json:"seriesName"`
	SeriesIndex     *string     `json:"seriesIndex"` // a label such as "2" or "2.5", not a number
	Tags            []string    `json:"tags"`
	AddedAt         time.Time   `json:"addedAt"`
	Files           []bookFile  `json:"files"`
	ReadingProgress *float64    `json:"readingProgress"` // the primary file's, 0–100
	ReadStatus      *readStatus `json:"readStatus"`
}

type bookFile struct {
	ID        int64  `json:"id"`
	Format    string `json:"format"`
	Role      string `json:"role"`
	SizeBytes *int64 `json:"sizeBytes"`
}

type readStatus struct {
	Status string `json:"status"`
	Source string `json:"source"` // auto | manual
}

// rawOf encodes a card's reading state: a manual finished or not-started status
// as "read" or "unread", anything else as the progress "p=<pct>", rounded to one
// decimal so BookOrbit's float32 storage reads back as what was pushed.
func rawOf(c card) upstream.Raw {
	if s := c.ReadStatus; s != nil && s.Source == "manual" {
		switch s.Status {
		case "read", "skimmed", "abandoned":
			return "read"
		case "unread", "want_to_read":
			return "unread"
		}
	}
	var p float64
	if c.ReadingProgress != nil {
		p = *c.ReadingProgress
	}
	return progressRaw(p)
}

func progressRaw(pct float64) upstream.Raw { return upstream.Raw(fmt.Sprintf("p=%.1f", pct)) }

// percent decodes a "p=" raw; ok is false for any other raw.
func percent(r upstream.Raw) (float64, bool) {
	s, ok := strings.CutPrefix(string(r), "p=")
	if !ok {
		return 0, false
	}
	p, err := strconv.ParseFloat(s, 64)
	return p, err == nil
}

// Translator implements upstream.Translator with BookOrbit's raws (see rawOf).
type Translator struct{}

func (Translator) Gesture(prev, cur upstream.Raw) (upstream.Gesture, bool) {
	before, _ := percent(prev) // 0 when prev is not a progress
	p, isProgress := percent(cur)
	switch {
	case cur == "read" && prev != "read":
		return upstream.Gesture{Kind: upstream.Read}, true
	// "Want to read" on a book never started must not open a cycle.
	case cur == "unread" && (prev == "read" || before > 0):
		return upstream.Gesture{Kind: upstream.Unread}, true
	case isProgress && p > before:
		return upstream.Gesture{Kind: upstream.Progress, Fraction: p / 100}, true
	}
	return upstream.Gesture{}, false
}

// Target caps progress at 97 % so BookOrbit does not derive "read" (its default
// threshold is 98 %) while the reader is still reading.
func (Translator) Target(status reading.Status, fraction float64) upstream.Raw {
	switch status {
	case reading.Read:
		return "read"
	case reading.Reading:
		return progressRaw(min(math.Round(fraction*1000)/10, 97))
	}
	return "unread"
}
