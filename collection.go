package main

import (
	"context"
	"errors"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

func (b *botService) collectNews(ctx context.Context, s *cycleState, snap *analysis.DailySnapshot) error {
	now := snap.Clock.Timestamp
	end := now.Add(-b.config.NewsDelay).Truncate(time.Second)
	start := s.Checkpoint
	if start.IsZero() {
		if s.FirstNewsStart.IsZero() {
			s.FirstNewsStart = end.Add(-24 * time.Hour)
		}
		start = s.FirstNewsStart
	}
	snap.News = analysis.DailyNews{Symbol: s.Symbol, Source: "alpaca_news", Start: start, End: end}
	if !end.After(start) {
		return nil
	}
	// Commit each fully paginated window. Split dense intervals without dropping stories.
	for start.Before(end) {
		stop := start.Add(24 * time.Hour)
		if stop.After(end) {
			stop = end
		}
		var articles []analysis.NewsArticle
		for {
			req := analysis.NewsRequest{Symbol: s.Symbol, Start: start, End: stop}
			raw, err := b.market.News(ctx, req)
			if errors.Is(err, analysis.ErrDenseNews) && stop.Sub(start) > time.Second {
				stop = start.Add(stop.Sub(start) / 2).Truncate(time.Second)
				continue
			}
			if err != nil {
				return err
			}
			news, err := analysis.ValidateNews(req, raw)
			if err != nil {
				return err
			}
			articles = news.Articles
			break
		}
		for _, a := range articles {
			old, ok := s.Stories[a.ID]
			if ok && !a.UpdatedAt.After(old.Article.UpdatedAt) {
				continue
			}
			first := now
			if old.Pending {
				first = old.FirstSeen
			}
			s.Stories[a.ID] = story{Article: a, Pending: true, FirstSeen: first}
			snap.News.Articles = append(snap.News.Articles, a)
		}
		s.Checkpoint = stop
		start = stop
	}
	return nil
}
