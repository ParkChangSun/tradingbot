package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/park/tradingbot/internal/analysis"
	"github.com/park/tradingbot/internal/recommendation"
)

func (b *botService) review(ctx context.Context, s *cycleState, snap analysis.DailySnapshot) (analysis.Decision, error) {
	now := snap.Clock.Timestamp
	if s.NextReview.IsZero() {
		s.NextReview = now.Add(b.config.ReviewInterval)
	}
	if now.Before(s.NextReview) {
		return analysis.Decision{}, nil
	}
	s.LastReview = now
	s.NextReview = now.Add(b.config.ReviewInterval)
	if b.config.DecisionPolicy != "openai" {
		s.ReviewStatus = "disabled"
		return analysis.Decision{}, nil
	}
	work := pending(*s)
	for _, note := range s.Notes {
		snap.Notes = append(snap.Notes, note)
	}
	sort.Slice(snap.Notes, func(i, j int) bool {
		a, c := snap.Notes[i], snap.Notes[j]
		if a.Review.Equal(c.Review) {
			return a.Key < c.Key
		}
		return a.Review.Before(c.Review)
	})
	if len(work) == 0 && (len(snap.Notes) == 0 || snap.Notes[0].Review.After(now)) {
		s.ReviewStatus = "empty"
		return analysis.Decision{}, nil
	}
	// Work oldest waiting groups first so frequent headlines cannot starve backlog.
	sort.SliceStable(work, func(i, j int) bool { return work[i].FirstSeen.Before(work[j].FirstSeen) })
	snap.Batch = true
	snap.News.Articles = nil
	for _, a := range work {
		snap.News.Articles = append(snap.News.Articles, a.Article)
		if len(snap.News.Articles) == 50 {
			break
		}
	}
	snap.News.Limited = len(work) > len(snap.News.Articles)
	// Persist the claimed window before a possibly billable request.
	s.ReviewStatus = "started"
	if err := storeJSON(filepath.Join(b.config.RecommendationDirectory, "cycle-state.json"), s); err != nil {
		return analysis.Decision{}, err
	}
	journal := recommendation.MonthlyJournal{FileRecommendationJournal: recommendation.FileRecommendationJournal{Directory: b.config.RecommendationDirectory}}
	started := time.Now().UTC()
	before, err := journal.Spent(started)
	if err != nil {
		return analysis.Decision{}, err
	}
	d, err := b.policy.Decide(ctx, snap)
	if err != nil {
		s.ReviewStatus = "failed"
		if fallback, ok := b.policy.(interface {
			UnrankedAssessment(context.Context, analysis.DailySnapshot, int64) (analysis.Decision, error)
		}); ok && errors.Is(err, recommendation.ErrInvalidBatch) && ctx.Err() == nil && started.Format("2006-01") == time.Now().UTC().Format("2006-01") {
			after, e := journal.Spent(started)
			if e != nil {
				return analysis.Decision{}, errors.Join(err, e)
			}
			snap.News.Articles = nil
			for _, a := range pending(*s) {
				snap.News.Articles = append(snap.News.Articles, a.Article)
				if len(snap.News.Articles) == 10 {
					break
				}
			}
			result, e := fallback.UnrankedAssessment(ctx, snap, b.config.CycleBudgetNanodollars-(after-before))
			if e == nil {
				s.LastAssessment = now
				s.ReviewStatus = "unranked"
				return result, nil
			}
			return analysis.Decision{}, errors.Join(err, e)
		}
		if errors.Is(err, recommendation.ErrMonthlyBudget) || errors.Is(err, recommendation.ErrAIBudget) {
			s.ReviewStatus = "deferred_budget"
		}
		return analysis.Decision{}, err
	}
	for _, r := range d.Review {
		note := s.Notes[r.Key]
		for _, id := range r.IDs {
			a := s.Stories[id]
			a.Pending = false
			a.Reason = r.Fact
			a.Disposition = r.Disposition
			s.Stories[id] = a
			if !slices.Contains(note.Sources, id) {
				note.Sources = append(note.Sources, id)
			}
		}
		switch r.Disposition {
		case "retire":
			delete(s.Notes, r.Key)
		case "keep":
			note.Key = r.Key
			note.Fact = r.Fact
			note.Evidence = r.Evidence
			if len(r.IDs) > 0 || note.Updated.IsZero() {
				note.Updated = now
				for i, id := range r.IDs {
					ts := s.Stories[id].Article.UpdatedAt
					if i == 0 || ts.After(note.Updated) {
						note.Updated = ts
					}
				}
			}
			note.Review, _ = time.Parse(time.RFC3339, r.ReviewAt)
			if max := now.Add(b.config.NoteMaxAge); note.Review.After(max) {
				note.Review = max
			}
			s.Notes[r.Key] = note
		}
	}
	s.LastAssessment = now
	s.ReviewStatus = "assessed"
	return d, nil
}
