package recommendation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

// The analysis package tests raw news validation. These fixtures model the
// validated snapshot handed to the recommendation policy.
func newsFixture() (analysis.DailyNews, analysis.NewsArticle) {
	news := analysis.DailyNews{Symbol: "AAPL", Source: "alpaca_news", Start: testClockTime.Add(-24 * time.Hour), End: testClockTime}
	article := analysis.NewsArticle{ID: 1, Headline: "Company reports earnings", Summary: "Reported revenue increased.", URL: "https://example.test/news/1", PublishedAt: news.Start, UpdatedAt: news.End, Symbols: []string{news.Symbol}}
	return news, article
}

func TestNewsIncludedInAIRequestAndJournal(t *testing.T) {
	news, a := newsFixture()
	snapshot := aiSnapshot()
	news.Articles = []analysis.NewsArticle{a}
	snapshot.News = news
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
	news, article := newsFixture()
	article.Headline = strings.Repeat("x", int(maxAIInputTokens))
	snapshot := aiSnapshot()
	news.Articles = []analysis.NewsArticle{article}
	snapshot.News = news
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
		record := journalRecord(t, aiSnapshot(), aiDecision())
		record.PromptVersion = version
		journal := FileRecommendationJournal{Directory: t.TempDir()}
		if err := journal.Save(record); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(journal.accountDirectory(record.AccountID), record.ID+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var legacy map[string]any
		if err := json.Unmarshal(data, &legacy); err != nil {
			t.Fatal(err)
		}
		input, ok := legacy["input"].(map[string]any)
		if !ok {
			t.Fatal("journal input missing")
		}
		snapshot, ok := input["snapshot"].(map[string]any)
		if !ok {
			t.Fatal("journal snapshot missing")
		}
		delete(snapshot, "News")
		data, err = json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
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
			news, article := newsFixture()
			articles := make([]analysis.NewsArticle, 10)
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
			snapshot := aiSnapshot()
			news.Articles = articles
			snapshot.News = news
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
			if err != nil || upper > maxAIInputTokens || reserved > DefaultCycleBudgetNanodollars || len(body) == 0 {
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
		{maxAIInputTokens, DefaultCycleBudgetNanodollars, "input bound: request_bytes="},
		{100, 1, "spending bound: reserved_nanodollars="},
	} {
		_, _, err := reserveAICost(tt.bytes, tt.budget)
		if !errors.Is(err, ErrAIBudget) || !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("err=%v", err)
		}
	}
}

func TestBatchReviewReservationsAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	s := aiSnapshot()
	s.Batch = true
	news, a := newsFixture()
	news.Articles = []analysis.NewsArticle{a}
	s.News = news
	d := aiDecision()
	d.Review = []analysis.ReviewItem{{Key: "earnings", IDs: []int{a.ID}, Disposition: "keep", Fact: a.Summary, Evidence: a.Summary, ReviewAt: testClockTime.Add(24 * time.Hour).Format(time.RFC3339)}}
	calls := 0
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return httpResponse(200, aiResponseBody(t, d)), nil
	})
	journal := MonthlyJournal{FileRecommendationJournal: FileRecommendationJournal{Directory: dir}, Limit: DefaultCycleBudgetNanodollars}
	p := mustAIPolicy(t, journal, transport)
	if _, err := p.Decide(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	spent, err := journal.Spent(time.Now())
	if err != nil || spent != 3000000 {
		t.Fatalf("spend %d %v", spent, err)
	}
	journal.Limit = spent + 1
	p = mustAIPolicy(t, journal, transport)
	if _, err := p.Decide(context.Background(), s); !errors.Is(err, ErrMonthlyBudget) || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
	d.Review[0].Evidence = "invented claim"
	if err := validateBatch(d, s); err == nil {
		t.Fatal("invented source excerpt accepted")
	}
}

func TestUnknownUsageReservationSurvivesRestart(t *testing.T) {
	r := journalRecord(t, aiSnapshot(), aiDecision())
	r.Recommendation = nil
	r.Status = "reserved"
	r.Usage = nil
	j := MonthlyJournal{FileRecommendationJournal: FileRecommendationJournal{Directory: t.TempDir()}, Limit: r.ReservedNanodollars}
	if err := j.Save(r); err != nil {
		t.Fatal(err)
	}
	restarted := MonthlyJournal{FileRecommendationJournal: j.FileRecommendationJournal, Limit: j.Limit}
	r.ID, _ = newRecordID()
	if err := restarted.Save(r); !errors.Is(err, ErrMonthlyBudget) {
		t.Fatalf("over-budget reservation %v", err)
	}
	if spent, err := j.Spent(r.CreatedAt.UTC().AddDate(0, 1, 0)); err != nil || spent != 0 {
		t.Fatal(spent, err)
	}
}
