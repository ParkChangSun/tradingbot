package analysis

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

const MaxNewsArticles = 10

type NewsRequest struct {
	Symbol     string
	Start, End time.Time // Inclusive interval, based on provider update time.
}

type NewsArticle struct {
	ID          int       `json:"id"`
	Headline    string    `json:"headline"`
	Summary     string    `json:"summary"`
	URL         string    `json:"url"`
	PublishedAt time.Time `json:"published_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Symbols     []string  `json:"symbols"`
}

type DailyNews struct {
	Symbol           string        `json:"symbol"`
	Source           string        `json:"source"`
	Start            time.Time     `json:"start"`
	End              time.Time     `json:"end"`
	SummariesOmitted bool          `json:"summaries_omitted"`
	OmittedArticles  int           `json:"omitted_articles"`
	Limited          bool          `json:"limited"`
	Articles         []NewsArticle `json:"articles"`
}

type NewsSource interface {
	News(context.Context, NewsRequest) ([]NewsArticle, error)
}

func ValidateNewsRequest(req NewsRequest) error {
	if strings.TrimSpace(req.Symbol) == "" || req.Start.IsZero() || req.End.IsZero() || !req.Start.Before(req.End) {
		return fmt.Errorf("news symbol and valid interval are required")
	}
	return nil
}

// Reject invalid provider data instead of silently treating collection failure as no news.
// Keep the newest revision of each ID and order by update time with an ID tie-break.
func validateNews(req NewsRequest, articles []NewsArticle) (DailyNews, error) {
	if err := ValidateNewsRequest(req); err != nil {
		return DailyNews{}, err
	}
	if len(articles) > MaxNewsArticles+1 {
		return DailyNews{}, fmt.Errorf("news response exceeds article limit")
	}
	result := DailyNews{Symbol: req.Symbol, Source: "alpaca_news", Start: req.Start, End: req.End, Articles: []NewsArticle{}}
	byID := make(map[int]NewsArticle)
	for _, a := range articles {
		u, err := url.Parse(a.URL)
		if a.ID <= 0 || strings.TrimSpace(a.Headline) == "" || err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || !slices.Contains(a.Symbols, req.Symbol) {
			return DailyNews{}, fmt.Errorf("news article has invalid identity, headline, URL, or symbol")
		}
		if a.PublishedAt.IsZero() || a.UpdatedAt.IsZero() || a.UpdatedAt.Before(a.PublishedAt) || a.UpdatedAt.Before(req.Start) || a.UpdatedAt.After(req.End) {
			return DailyNews{}, fmt.Errorf("news article %d has invalid timestamps or is outside interval", a.ID)
		}
		if old, ok := byID[a.ID]; !ok || a.UpdatedAt.After(old.UpdatedAt) {
			byID[a.ID] = a
		}
	}
	for _, a := range byID {
		result.Articles = append(result.Articles, a)
	}
	slices.SortFunc(result.Articles, func(a, b NewsArticle) int {
		if n := b.UpdatedAt.Compare(a.UpdatedAt); n != 0 {
			return n
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	// An extra raw result indicates the bounded fetch may not cover the interval,
	// even when duplicates reduce the final unique count.
	result.Limited = len(articles) > MaxNewsArticles
	if len(result.Articles) > MaxNewsArticles {
		result.Articles = result.Articles[:MaxNewsArticles]
	}
	return result, nil
}
