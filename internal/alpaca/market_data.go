package alpaca

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/alpacahq/alpaca-trade-api-go/v3/marketdata"
	"github.com/park/tradingbot/internal/analysis"
	"github.com/shopspring/decimal"
)

const alpacaDataAPIBaseURL = "https://data.alpaca.markets"

// MarketData reuses the broker's connection configuration and transport;
// all requests here go through the SDK's separate read-only market-data client.
type MarketData struct{ connection *Broker }

func NewMarketData(key, secret string, client *http.Client) (*MarketData, error) {
	return newMarketData(alpacaDataAPIBaseURL, key, secret, client)
}

func newMarketData(baseURL, key, secret string, client *http.Client) (*MarketData, error) {
	connection, err := newBroker(baseURL, key, secret, client)
	if err != nil {
		return nil, err
	}
	return &MarketData{connection: connection}, nil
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
	articles, err := callMarketData(m, ctx, func(sdk *marketdata.Client) ([]marketdata.News, error) {
		return sdk.GetNews(marketdata.GetNewsRequest{Symbols: []string{req.Symbol}, Start: req.Start, End: req.End, Sort: marketdata.SortDesc, TotalLimit: analysis.MaxNewsArticles + 1})
	})
	if err != nil {
		return nil, fmt.Errorf("get Alpaca news for %s: %w", req.Symbol, err)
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
