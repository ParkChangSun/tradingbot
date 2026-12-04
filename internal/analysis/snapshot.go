package analysis

import (
	"context"
	"time"
)

// Broker exposes only the read operations needed to build a daily snapshot.
// Order submission is intentionally absent. Preview constraints do not constitute
// a complete execution or risk policy.
type Broker interface {
	Clock(context.Context) (MarketClock, error)
	Account(context.Context) (AccountSnapshot, error)
	Positions(context.Context) ([]Position, error)
	OpenOrders(context.Context) ([]OpenOrder, error)
}

type MarketClock struct {
	Timestamp time.Time
	IsOpen    bool
	NextOpen  time.Time
	NextClose time.Time
}

type AccountSnapshot struct {
	ID             string
	Status         string
	Currency       string
	BuyingPower    string
	Equity         string
	Cash           string
	TradingBlocked bool
}

type Position struct {
	AssetID           string
	Symbol            string
	AssetClass        string
	Quantity          string
	Side              string
	MarketValue       string
	AverageEntryPrice string
	PortfolioWeight   string // Signed market value / account equity; calculated for AI context.
}

type OpenOrder struct {
	ID            string
	ClientOrderID string
	Symbol        string
	AssetClass    string
	Side          string
	Quantity      string
	Status        string
	SubmittedAt   time.Time
}

type DailySnapshot struct {
	Clock      MarketClock
	Account    AccountSnapshot
	Positions  []Position
	OpenOrders []OpenOrder
	History    DailyHistory
	News       DailyNews
}
