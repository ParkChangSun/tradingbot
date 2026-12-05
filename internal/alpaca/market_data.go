package alpaca

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	tradingsdk "github.com/alpacahq/alpaca-trade-api-go/v3/alpaca"
	"github.com/alpacahq/alpaca-trade-api-go/v3/marketdata"
	"github.com/park/tradingbot/internal/analysis"
	"github.com/shopspring/decimal"
)

const alpacaDataAPIBaseURL = "https://data.alpaca.markets"

// MarketData reuses the broker's connection configuration and transport;
// all requests here go through the SDK's separate read-only market-data client.
type MarketData struct{ connection, calendar *Broker }

func NewMarketData(key, secret string, client *http.Client) (*MarketData, error) {
	return newMarketData(alpacaDataAPIBaseURL, key, secret, client)
}

func newMarketData(baseURL, key, secret string, client *http.Client) (*MarketData, error) {
	connection, err := newBroker(baseURL, key, secret, client)
	if err != nil {
		return nil, err
	}
	calendar, err := NewBroker(key, secret, client)
	if err != nil {
		return nil, err
	}
	return &MarketData{connection: connection, calendar: calendar}, nil
}

func (m *MarketData) DailyBars(ctx context.Context, req analysis.HistoryRequest) ([]analysis.DailyBar, error) {
	if err := analysis.ValidateHistoryRequest(req); err != nil {
		return nil, err
	}
	bars, err := callMarketData(m, ctx, func(sdk *marketdata.Client) ([]marketdata.Bar, error) {
		return sdk.GetBars(req.Symbol, marketdata.GetBarsRequest{
			TimeFrame: marketdata.OneDay, Start: req.Start, End: req.Cutoff.Add(-time.Nanosecond), TotalLimit: req.Count,
			Feed: analysis.DailyHistoryFeed, Adjustment: marketdata.AdjustmentSplit, Sort: marketdata.SortDesc, Currency: "USD",
		})
	})
	if err != nil {
		return nil, fmt.Errorf("get daily bars for %s: %w", req.Symbol, err)
	}
	result := make([]analysis.DailyBar, len(bars))
	for i, bar := range bars {
		result[i] = analysis.DailyBar{Timestamp: bar.Timestamp, Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close, Volume: bar.Volume}
	}
	return result, nil
}

func (m *MarketData) LatestQuote(ctx context.Context, symbol string) (analysis.LatestQuote, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	if symbol == "" {
		return analysis.LatestQuote{}, fmt.Errorf("quote symbol is required")
	}
	quote, err := callMarketData(m, ctx, func(sdk *marketdata.Client) (*marketdata.Quote, error) {
		return sdk.GetLatestQuote(symbol, marketdata.GetLatestQuoteRequest{Feed: analysis.DailyHistoryFeed, Currency: "USD"})
	})
	if err != nil {
		return analysis.LatestQuote{}, fmt.Errorf("get latest quote for %s: %w", symbol, err)
	}
	if quote == nil {
		return analysis.LatestQuote{}, fmt.Errorf("latest quote is missing for %s", symbol)
	}
	if math.IsNaN(quote.BidPrice) || math.IsInf(quote.BidPrice, 0) || math.IsNaN(quote.AskPrice) || math.IsInf(quote.AskPrice, 0) {
		return analysis.LatestQuote{}, fmt.Errorf("quote contains non-finite prices")
	}
	return analysis.LatestQuote{Symbol: symbol, Feed: analysis.DailyHistoryFeed, Timestamp: quote.Timestamp, BidPrice: decimal.NewFromFloat(quote.BidPrice).String(), AskPrice: decimal.NewFromFloat(quote.AskPrice).String()}, nil
}

func (m *MarketData) News(ctx context.Context, req analysis.NewsRequest) ([]analysis.NewsArticle, error) {
	if err := analysis.ValidateNewsRequest(req); err != nil {
		return nil, err
	}
	const limit = 4097
	articles, err := callMarketData(m, ctx, func(sdk *marketdata.Client) ([]marketdata.News, error) {
		return sdk.GetNews(marketdata.GetNewsRequest{Symbols: []string{req.Symbol}, Start: req.Start, End: req.End, Sort: marketdata.SortDesc, PageLimit: 50, TotalLimit: limit})
	})
	if err != nil {
		return nil, fmt.Errorf("get Alpaca news for %s: %w", req.Symbol, err)
	}
	if len(articles) >= limit {
		return nil, analysis.ErrDenseNews
	}
	result := make([]analysis.NewsArticle, len(articles))
	for i, a := range articles {
		result[i] = analysis.NewsArticle{ID: a.ID, Headline: a.Headline, Summary: a.Summary, URL: a.URL, PublishedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt, Symbols: a.Symbols}
	}
	return result, nil
}

// Share the existing explicit authentication, bounded transport and cancellation
// behavior across history, quote, and news requests. No feed or endpoint fallback.
func callMarketData[T any](m *MarketData, ctx context.Context, call func(*marketdata.Client) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	b := m.connection
	transport := b.client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	var requestID string
	client := *b.client
	client.Transport = alpacaTransport{ctx: ctx, base: transport, apiKey: b.apiKey, apiSecret: b.apiSecret, requestID: &requestID}
	sdk := marketdata.NewClient(marketdata.ClientOpts{
		APIKey: b.apiKey, APISecret: b.apiSecret, BaseURL: b.baseURL,
		HTTPClient: &client, RetryLimit: -1,
	})
	result, err := call(sdk)
	if err != nil {
		if ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
		}
		if requestID != "" {
			return zero, fmt.Errorf("market data request (request ID %s): %w", requestID, err)
		}
		return zero, err
	}
	return result, nil
}

func (m *MarketData) Hourly(ctx context.Context, symbol string, now time.Time) ([]analysis.HourBar, error) {
	end := now.Truncate(time.Hour)
	bars, err := callMarketData(m, ctx, func(c *marketdata.Client) ([]marketdata.Bar, error) {
		return c.GetBars(symbol, marketdata.GetBarsRequest{TimeFrame: marketdata.OneHour, Start: end.AddDate(0, 0, -14), End: end.Add(-time.Second), Feed: analysis.DailyHistoryFeed, Adjustment: marketdata.AdjustmentSplit, Sort: marketdata.SortDesc, TotalLimit: 8, Currency: "USD"})
	})
	if err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return nil, err
	}
	if len(bars) == 0 {
		return []analysis.HourBar{}, nil
	}
	days, err := callAlpaca(m.calendar, ctx, func(c *tradingsdk.Client) ([]tradingsdk.CalendarDay, error) {
		return c.GetCalendar(tradingsdk.GetCalendarRequest{Start: bars[len(bars)-1].Timestamp.In(loc), End: now.In(loc)})
	})
	if err != nil {
		return nil, fmt.Errorf("get session calendar: %w", err)
	}
	type sessionHours struct{ open, close time.Time }
	hours := map[string]sessionHours{}
	for _, day := range days {
		open, e1 := time.ParseInLocation("2006-01-02 15:04", day.Date+" "+day.Open, loc)
		close, e2 := time.ParseInLocation("2006-01-02 15:04", day.Date+" "+day.Close, loc)
		if e1 != nil || e2 != nil || !close.After(open) {
			return nil, fmt.Errorf("invalid market calendar")
		}
		hours[day.Date] = sessionHours{open, close}
	}
	out := make([]analysis.HourBar, len(bars))
	for i, b := range bars {
		if b.Timestamp.Before(end.AddDate(0, 0, -14)) || !b.Timestamp.Equal(b.Timestamp.Truncate(time.Hour)) || b.Timestamp.After(end.Add(-time.Hour)) || (i > 0 && !b.Timestamp.Before(bars[i-1].Timestamp)) || b.Low <= 0 || b.Low > math.Min(b.Open, b.Close) || b.High < math.Max(b.Open, b.Close) {
			return nil, fmt.Errorf("invalid hourly bar")
		}
		local := b.Timestamp.In(loc)
		session := "overnight"
		if day, ok := hours[local.Format(time.DateOnly)]; ok && local.Hour() >= 4 && local.Hour() < 20 {
			switch {
			case !local.Before(day.close):
				session = "after_hours"
			case local.Before(day.open):
				session = "premarket"
				if local.Add(time.Hour).After(day.open) {
					session = "premarket_regular"
				}
			default:
				session = "regular"
				if local.Add(time.Hour).After(day.close) {
					session = "regular_after_hours"
				}
			}
		}
		out[len(bars)-1-i] = analysis.HourBar{DailyBar: analysis.DailyBar{Timestamp: b.Timestamp, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}, Session: session}
	}
	return out, nil
}
