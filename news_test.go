package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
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
	articles := make([]NewsArticle, maxNewsArticles+1)
	for i := range articles {
		articles[i] = article
		articles[i].ID = i + 1
	}
	got, err = validateNews(req, articles)
	if err != nil || !got.Limited || len(got.Articles) != maxNewsArticles || got.Articles[0].ID != 1 {
		t.Fatalf("bounded=%+v err=%v", got, err)
	}
	// Start and end are inclusive, and older publication with an in-window update is valid.
	article.UpdatedAt = req.Start
	if _, err = validateNews(req, []NewsArticle{article}); err != nil {
		t.Fatal(err)
	}
}

func TestNewsSDKPaginationAndAuthentication(t *testing.T) {
	req, a := newsFixture()
	calls := 0
	data, err := NewAlpacaMarketData("fake-key", "fake-secret", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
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
		data, _ := NewAlpacaMarketData("fake", "fake", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return httpResponse(status, `{"message":"unavailable"}`), nil
		})})
		if _, err := data.News(context.Background(), req); err == nil || calls != 1 {
			t.Fatalf("status=%d calls=%d err=%v", status, calls, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data, _ := NewAlpacaMarketData("fake", "fake", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("request after cancellation"); return nil, nil })})
	if _, err := data.News(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDailyCycleNewsInputAndFailures(t *testing.T) {
	_, a := newsFixture()
	for _, tt := range []struct {
		name      string
		news      []NewsArticle
		failure   error
		wantError bool
	}{
		{"articles", []NewsArticle{a}, nil, false}, {"no articles", nil, nil, false}, {"source failure", nil, errors.New("unavailable"), true},
		{"invalid article", []NewsArticle{{ID: 1}}, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := &fakeMarketData{news: tt.news, newsFailure: tt.failure}
			policy := &fakePolicy{decision: Decision{Action: DecisionHold}}
			cycle, err := NewDailyCycle(&fakeBroker{}, policy, data, "AAPL")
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

func TestNewsIncludedInAIRequestAndJournal(t *testing.T) {
	req, a := newsFixture()
	snapshot := aiSnapshot(t)
	var err error
	snapshot.News, err = validateNews(req, []NewsArticle{a})
	if err != nil {
		t.Fatal(err)
	}
	journal := &testJournal{}
	policy := mustAIPolicy(t, journal, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(body["input"])
		for _, want := range []string{a.Headline, a.Summary, "published_at", "updated_at", "alpaca_news"} {
			if !strings.Contains(string(encoded), want) {
				t.Errorf("missing %q", want)
			}
		}
		return httpResponse(200, aiResponseBody(t, aiDecision())), nil
	}))
	if _, err := policy.Decide(context.Background(), snapshot); err != nil {
		t.Fatal(err)
	}
	// Verify the same context survives journal serialization, not only the request.
	if len(journal.saved) != 2 {
		t.Fatalf("journal records=%d", len(journal.saved))
	}
	record := journal.saved[len(journal.saved)-1]
	fileJournal := FileRecommendationJournal{Directory: t.TempDir()}
	if err := fileJournal.Save(record); err != nil {
		t.Fatal(err)
	}
	stored, err := readRecommendationRecord(fileJournal.accountDirectory(record.AccountID) + "/" + record.ID + ".json")
	if err != nil || len(stored.Input.Snapshot.News.Articles) != 1 || stored.Input.Snapshot.News.Articles[0].ID != a.ID {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
}

func TestOversizedNewsPreventsPaidRequest(t *testing.T) {
	req, article := newsFixture()
	article.Headline = strings.Repeat("x", int(maxAIInputTokens))
	snapshot := aiSnapshot(t)
	var err error
	snapshot.News, err = validateNews(req, []NewsArticle{article})
	if err != nil {
		t.Fatal(err)
	}
	journal := &testJournal{}
	policy := mustAIPolicy(t, journal, roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("paid request for oversized news")
		return nil, nil
	}))
	if _, err := policy.Decide(context.Background(), snapshot); !errors.Is(err, ErrAIBudget) || len(journal.saved) != 0 {
		t.Fatalf("err=%v records=%d", err, len(journal.saved))
	}
}

func TestPreNewsJournalRemainsReadable(t *testing.T) {
	for _, version := range []string{"loss-aware-v1", "loss-aware-v2"} {
		record := journalRecord(t, aiSnapshot(t), aiDecision())
		record.PromptVersion = version
		journal := FileRecommendationJournal{Directory: t.TempDir()}
		if err := journal.Save(record); err != nil {
			t.Fatal(err)
		}
		latest, err := journal.Latest(record.AccountID, []string{"AAPL"})
		if err != nil || latest["AAPL"] == nil || latest["AAPL"].PromptVersion != version {
			t.Fatalf("latest=%+v err=%v", latest, err)
		}
	}
}

func TestNewsInputFitsWithoutRaisingBudget(t *testing.T) {
	for _, kind := range []string{"summaries", "headlines"} {
		t.Run(kind, func(t *testing.T) {
			req, article := newsFixture()
			articles := make([]NewsArticle, maxNewsArticles)
			for i := range articles {
				articles[i] = article
				articles[i].ID = i + 1
				if kind == "summaries" {
					articles[i].Summary = strings.Repeat("s", 2000)
				} else {
					articles[i].Summary = ""
					articles[i].Headline = strings.Repeat("h", 1600)
				}
			}
			snapshot := aiSnapshot(t)
			var err error
			snapshot.News, err = validateNews(req, articles)
			if err != nil {
				t.Fatal(err)
			}
			input, err := buildRecommendationContext(snapshot, nil)
			if err != nil {
				t.Fatal(err)
			}
			journal := &testJournal{}
			policy := mustAIPolicy(t, journal, roundTripFunc(func(r *http.Request) (*http.Response, error) {
				var request struct {
					Input []struct {
						Content string `json:"content"`
					} `json:"input"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				var context RecommendationContext
				if err := json.Unmarshal([]byte(request.Input[1].Content), &context); err != nil {
					t.Fatal(err)
				}
				if kind == "summaries" && !context.Snapshot.News.SummariesOmitted {
					t.Fatal("summary reduction not disclosed")
				}
				if kind == "headlines" && context.Snapshot.News.OmittedArticles == 0 {
					t.Fatal("article reduction not disclosed")
				}
				return httpResponse(200, aiResponseBody(t, aiDecision())), nil
			}))
			prepared, body, upper, reserved, err := policy.prepareRequest(input)
			if err != nil || upper > maxAIInputTokens || reserved > defaultCycleBudgetNanodollars || len(body) == 0 {
				t.Fatalf("upper=%d reserved=%d err=%v", upper, reserved, err)
			}
			if len(prepared.Snapshot.News.Articles) == 0 || len(prepared.Snapshot.History.Bars) != 20 || prepared.Snapshot.Account != snapshot.Account {
				t.Fatal("required context lost")
			}
			if kind == "summaries" && (snapshot.News.Articles[0].Summary == "" || len(prepared.Snapshot.News.Articles) != 10) {
				t.Fatal("caller mutated or unnecessary article removal")
			}
			if _, err := policy.Decide(context.Background(), snapshot); err != nil {
				t.Fatal(err)
			}
			record := journal.saved[len(journal.saved)-1]
			if record.Input.Snapshot.News.SummariesOmitted != prepared.Snapshot.News.SummariesOmitted || record.Input.Snapshot.News.OmittedArticles != prepared.Snapshot.News.OmittedArticles {
				t.Fatal("journal does not match prepared input")
			}
		})
	}
}

func TestAIBudgetErrorsIdentifyLimit(t *testing.T) {
	for _, tt := range []struct {
		bytes, budget int64
		want          string
	}{
		{maxAIInputTokens, defaultCycleBudgetNanodollars, "input bound: request_bytes="},
		{100, 1, "spending bound: reserved_nanodollars="},
	} {
		_, _, err := reserveAICost(tt.bytes, tt.budget)
		if !errors.Is(err, ErrAIBudget) || !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("err=%v", err)
		}
	}
}
