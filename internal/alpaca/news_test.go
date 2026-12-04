package alpaca

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

func newsFixture() (analysis.NewsRequest, analysis.NewsArticle) {
	req := analysis.NewsRequest{Symbol: "AAPL", Start: testClockTime.Add(-24 * time.Hour), End: testClockTime}
	return req, analysis.NewsArticle{ID: 1, Headline: "Company reports earnings", Summary: "Reported revenue increased.", URL: "https://example.test/news/1", PublishedAt: req.Start, UpdatedAt: req.End, Symbols: []string{"AAPL"}}
}

func TestNewsSDKPaginationAndAuthentication(t *testing.T) {
	req, a := newsFixture()
	calls := 0
	data, err := NewMarketData("fake-key", "fake-secret", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "data.alpaca.markets" || r.URL.Path != "/v1beta1/news" || r.Header.Get("APCA-API-KEY-ID") != "fake-key" || r.Header.Get("APCA-API-SECRET-KEY") != "fake-secret" {
			t.Errorf("unexpected request %s", r.URL)
		}
		q := r.URL.Query()
		for k, want := range map[string]string{"symbols": "AAPL", "start": req.Start.Format(time.RFC3339), "end": req.End.Format(time.RFC3339), "sort": "desc"} {
			if q.Get(k) != want {
				t.Errorf("%s=%s", k, q.Get(k))
			}
		}
		if q.Get("include_content") == "true" {
			t.Error("full content requested")
		}
		var next any
		if calls == 1 {
			next = "next"
			if q.Get("limit") != "11" {
				t.Error(q.Encode())
			}
		} else {
			if calls != 2 || q.Get("page_token") != "next" {
				t.Error(q.Encode())
			}
			a.ID = 2
		}
		payload, _ := json.Marshal(map[string]any{"news": []map[string]any{{"id": a.ID, "headline": a.Headline, "summary": a.Summary, "url": a.URL, "symbols": a.Symbols, "created_at": a.PublishedAt, "updated_at": a.UpdatedAt}}, "next_page_token": next})
		return httpResponse(200, string(payload)), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	articles, err := data.News(context.Background(), req)
	if err != nil || calls != 2 || len(articles) != 2 || articles[0].Summary != a.Summary {
		t.Fatalf("calls=%d articles=%v err=%v", calls, articles, err)
	}
}

func TestNewsFailureAndCancellation(t *testing.T) {
	req, _ := newsFixture()
	for _, status := range []int{403, 429, 500} {
		calls := 0
		data, _ := NewMarketData("fake", "fake", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return httpResponse(status, `{"message":"unavailable"}`), nil
		})})
		if _, err := data.News(context.Background(), req); err == nil || calls != 1 {
			t.Fatalf("status=%d calls=%d err=%v", status, calls, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data, _ := NewMarketData("fake", "fake", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("request after cancellation"); return nil, nil })})
	if _, err := data.News(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
