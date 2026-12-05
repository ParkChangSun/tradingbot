package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/park/tradingbot/internal/analysis"
)

type story struct {
	Article     analysis.NewsArticle
	Pending     bool
	Reason      string
	Disposition string
	FirstSeen   time.Time
}
type cycleState struct {
	Version                  int
	FirstNewsStart           time.Time
	Symbol                   string
	Checkpoint               time.Time
	NextReview               time.Time
	LastAssessment           time.Time
	LastMarket               time.Time
	LastNewsCheck            time.Time
	LastReview               time.Time
	NewsStatus, ReviewStatus string
	Stories                  map[int]story
	Notes                    map[string]analysis.EventNote
}

func readState(path, symbol string) (cycleState, error) {
	s := cycleState{Version: 1, Symbol: symbol, Stories: map[int]story{}, Notes: map[string]analysis.EventNote{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s = cycleState{}
	if err = json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.Version != 1 || s.Symbol != symbol || s.Stories == nil || s.Notes == nil {
		return s, fmt.Errorf("invalid state or mismatched symbol")
	}
	return s, nil
}

func storeJSON(path string, v any) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".writing-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func pending(s cycleState) []story {
	var out []story
	for _, a := range s.Stories {
		if a.Pending {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Article, out[j].Article
		if a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.ID < b.ID
		}
		return a.UpdatedAt.After(b.UpdatedAt)
	})
	return out
}
