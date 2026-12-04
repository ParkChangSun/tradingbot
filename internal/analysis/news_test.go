package analysis

import (
	"testing"
	"time"
)

func newsFixture() (NewsRequest, NewsArticle) {
	req := NewsRequest{Symbol: "AAPL", Start: testClockTime.Add(-24 * time.Hour), End: testClockTime}
	return req, NewsArticle{ID: 1, Headline: "Company reports earnings", Summary: "Reported revenue increased.", URL: "https://example.test/news/1", PublishedAt: req.Start, UpdatedAt: req.End, Symbols: []string{"AAPL"}}
}

func TestValidateNews(t *testing.T) {
	req, article := newsFixture()
	for _, tt := range []struct {
		name   string
		change func(*NewsArticle)
	}{
		{"wrong symbol", func(a *NewsArticle) { a.Symbols = []string{"MSFT"} }},
		{"missing ID", func(a *NewsArticle) { a.ID = 0 }},
		{"empty headline", func(a *NewsArticle) { a.Headline = " " }},
		{"invalid URL", func(a *NewsArticle) { a.URL = "javascript:alert(1)" }},
		{"before interval", func(a *NewsArticle) { a.UpdatedAt = req.Start.Add(-time.Second) }},
		{"after interval", func(a *NewsArticle) { a.UpdatedAt = req.End.Add(time.Second) }},
		{"missing publication", func(a *NewsArticle) { a.PublishedAt = time.Time{} }},
		{"publication after update", func(a *NewsArticle) { a.PublishedAt = req.End.Add(time.Second) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := article
			tt.change(&a)
			if _, err := validateNews(req, []NewsArticle{a}); err == nil {
				t.Fatal("invalid article accepted")
			}
		})
	}
	empty, err := validateNews(req, nil)
	if err != nil || empty.Articles == nil || len(empty.Articles) != 0 || empty.Limited {
		t.Fatalf("empty=%+v err=%v", empty, err)
	}
	old := article
	old.UpdatedAt = req.Start
	old.Headline = "Older revision"
	got, err := validateNews(req, []NewsArticle{old, article})
	if err != nil || len(got.Articles) != 1 || got.Articles[0].Headline != article.Headline {
		t.Fatalf("dedup=%+v err=%v", got, err)
	}
	articles := make([]NewsArticle, MaxNewsArticles+1)
	for i := range articles {
		articles[i] = article
		articles[i].ID = i + 1
	}
	got, err = validateNews(req, articles)
	if err != nil || !got.Limited || len(got.Articles) != MaxNewsArticles || got.Articles[0].ID != 1 {
		t.Fatalf("bounded=%+v err=%v", got, err)
	}
	// Start and end are inclusive, and older publication with an in-window update is valid.
	article.UpdatedAt = req.Start
	if _, err = validateNews(req, []NewsArticle{article}); err != nil {
		t.Fatal(err)
	}
}
