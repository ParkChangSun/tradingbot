package alpaca

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/alpacahq/alpaca-trade-api-go/v3/alpaca"
	"github.com/park/tradingbot/internal/analysis"
	"github.com/shopspring/decimal"
)

const alpacaPaperAPIBaseURL = "https://paper-api.alpaca.markets"

type Broker struct {
	baseURL   string
	apiKey    string
	apiSecret string
	client    *http.Client
}

func NewBroker(apiKey, apiSecret string, client *http.Client) (*Broker, error) {
	return newBroker(alpacaPaperAPIBaseURL, apiKey, apiSecret, client)
}

func newBroker(baseURL, apiKey, apiSecret string, client *http.Client) (*Broker, error) {
	parsedURL, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" || parsedURL.User != nil {
		return nil, fmt.Errorf("invalid Alpaca API base URL")
	}
	apiKey = strings.TrimSpace(apiKey)
	apiSecret = strings.TrimSpace(apiSecret)
	if apiKey == "" {
		return nil, fmt.Errorf("Alpaca API key is required")
	}
	if apiSecret == "" {
		return nil, fmt.Errorf("Alpaca API secret is required")
	}
	if client == nil {
		return nil, fmt.Errorf("HTTP client is required")
	}

	return &Broker{
		baseURL:   strings.TrimRight(parsedURL.String(), "/"),
		apiKey:    apiKey,
		apiSecret: apiSecret,
		client:    client,
	}, nil
}

func (b *Broker) Clock(ctx context.Context) (analysis.MarketClock, error) {
	response, err := callAlpaca(b, ctx, func(client *alpaca.Client) (*alpaca.Clock, error) { return client.GetClock() })
	if err != nil {
		return analysis.MarketClock{}, err
	}

	return analysis.MarketClock{
		Timestamp: response.Timestamp,
		IsOpen:    response.IsOpen,
		NextOpen:  response.NextOpen,
		NextClose: response.NextClose,
	}, nil
}

func (b *Broker) Account(ctx context.Context) (analysis.AccountSnapshot, error) {
	response, err := callAlpaca(b, ctx, func(client *alpaca.Client) (*alpaca.Account, error) { return client.GetAccount() })
	if err != nil {
		return analysis.AccountSnapshot{}, err
	}

	return analysis.AccountSnapshot{
		ID:             response.ID,
		Status:         response.Status,
		Currency:       response.Currency,
		BuyingPower:    response.BuyingPower.String(),
		Equity:         response.Equity.String(),
		Cash:           response.Cash.String(),
		TradingBlocked: response.TradingBlocked,
	}, nil
}

func (b *Broker) Positions(ctx context.Context) ([]analysis.Position, error) {
	response, err := callAlpaca(b, ctx, func(client *alpaca.Client) ([]alpaca.Position, error) { return client.GetPositions() })
	if err != nil {
		return nil, err
	}

	positions := make([]analysis.Position, len(response))
	for i, position := range response {
		positions[i] = analysis.Position{
			AssetID:           position.AssetID,
			Symbol:            position.Symbol,
			AssetClass:        string(position.AssetClass),
			Quantity:          position.Qty.String(),
			Side:              position.Side,
			MarketValue:       optionalDecimal(position.MarketValue),
			AverageEntryPrice: position.AvgEntryPrice.String(),
		}
	}
	return positions, nil
}

func (b *Broker) OpenOrders(ctx context.Context) ([]analysis.OpenOrder, error) {
	response, err := callAlpaca(b, ctx, func(client *alpaca.Client) ([]alpaca.Order, error) {
		return client.GetOrders(alpaca.GetOrdersRequest{Status: "open", Limit: 500, Direction: "asc"})
	})
	if err != nil {
		return nil, err
	}

	orders := make([]analysis.OpenOrder, len(response))
	for i, order := range response {
		orders[i] = analysis.OpenOrder{
			ID:            order.ID,
			ClientOrderID: order.ClientOrderID,
			Symbol:        order.Symbol,
			AssetClass:    string(order.AssetClass),
			Side:          string(order.Side),
			Quantity:      optionalDecimal(order.Qty),
			Status:        order.Status,
			SubmittedAt:   order.SubmittedAt,
		}
	}
	return orders, nil
}

// callAlpaca uses a per-call client so context and response metadata never leak
// between concurrent broker calls. The caller's HTTP client is copied, not mutated.
func callAlpaca[T any](b *Broker, ctx context.Context, call func(*alpaca.Client) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	transport := b.client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	var requestID string
	client := *b.client
	client.Transport = alpacaTransport{ctx: ctx, base: transport, apiKey: b.apiKey, apiSecret: b.apiSecret, requestID: &requestID}
	sdk := alpaca.NewClient(alpaca.ClientOpts{
		APIKey: b.apiKey, APISecret: b.apiSecret, BaseURL: b.baseURL,
		HTTPClient: &client,
		// Zero selects the SDK default retries; a negative value disables retries.
		RetryLimit: -1,
	})
	result, err := call(sdk)
	if err != nil {
		if ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
		}
		if requestID != "" {
			return zero, fmt.Errorf("Alpaca request failed (request ID %s): %w", requestID, err)
		}
		return zero, fmt.Errorf("Alpaca request failed: %w", err)
	}
	return result, nil
}

func optionalDecimal(value *decimal.Decimal) string {
	if value == nil {
		return ""
	}
	return value.String()
}
