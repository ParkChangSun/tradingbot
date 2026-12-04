package main

import (
	"context"
	"errors"
	"github.com/park/tradingbot/internal/analysis"
	"testing"
	"time"
)

func newsFixture() (analysis.NewsRequest, analysis.NewsArticle) {
	req := analysis.NewsRequest{Symbol: "AAPL", Start: testClockTime.Add(-24 * time.Hour), End: testClockTime}
	return req, analysis.NewsArticle{ID: 1, Headline: "Company reports earnings", Summary: "Reported revenue increased.", URL: "https://example.test/news/1", PublishedAt: req.Start, UpdatedAt: req.End, Symbols: []string{"AAPL"}}
}

func TestDailyCycleNewsInputAndFailures(t *testing.T) {
	_, a := newsFixture()
	for _, tt := range []struct {
		name      string
		news      []analysis.NewsArticle
		failure   error
		wantError bool
	}{
		{"articles", []analysis.NewsArticle{a}, nil, false}, {"no articles", nil, nil, false}, {"source failure", nil, errors.New("unavailable"), true},
		{"invalid article", []analysis.NewsArticle{{ID: 1}}, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := &fakeMarketData{news: tt.news, newsFailure: tt.failure}
			policy := &fakePolicy{decision: analysis.Decision{Action: analysis.DecisionHold}}
			cycle, err := analysis.NewDailyCycle(&fakeBroker{}, policy, data, "AAPL")
			if err != nil {
				t.Fatal(err)
			}
			_, err = cycle.Run(context.Background())
			if tt.wantError {
				if err == nil || policy.calls != 0 {
					t.Fatalf("err=%v calls=%d", err, policy.calls)
				}
				return
			}
			if err != nil || policy.calls != 1 || len(policy.snapshot.News.Articles) != len(tt.news) || policy.snapshot.News.Symbol != "AAPL" || policy.snapshot.News.End.Sub(policy.snapshot.News.Start) != 24*time.Hour {
				t.Fatalf("snapshot=%+v err=%v", policy.snapshot, err)
			}
		})
	}
}
