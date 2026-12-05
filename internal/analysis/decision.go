package analysis

import "context"

type DecisionAction string

const (
	DecisionHold DecisionAction = "hold"
	DecisionBuy  DecisionAction = "buy"
	DecisionSell DecisionAction = "sell"
)

// Decision describes directional intent only. The program's planner owns preview
// quantities; executable order type and time-in-force remain undecided.
type Decision struct {
	Review                   []ReviewItem   `json:"review,omitempty"`
	Action                   DecisionAction `json:"action"`
	Symbol                   string         `json:"symbol"`
	Rationale                string         `json:"rationale"`
	ExpectedHoldingSessions  *int           `json:"expected_holding_sessions"`
	ReassessmentConditions   []string       `json:"reassessment_conditions"`
	NextReviewDate           string         `json:"next_review_date"`
	PreviousRecommendationID *string        `json:"previous_recommendation_id"`
	ChangeExplanation        string         `json:"change_explanation"`
	RecordID                 string         `json:"-"`
	Usage                    *TokenUsage    `json:"-"`
}

type DecisionPolicy interface {
	Decide(context.Context, DailySnapshot) (Decision, error)
}

// HoldPolicy is the default when AI recommendations are not enabled. It always
// holds; neither policy has access to order submission.
type HoldPolicy struct{}

func (HoldPolicy) Decide(context.Context, DailySnapshot) (Decision, error) {
	return Decision{
		Action:    DecisionHold,
		Rationale: "AI recommendations are not enabled; order submission is not implemented",
	}, nil
}

type TokenUsage struct {
	InputTokens          int64 `json:"input_tokens"`
	OutputTokens         int64 `json:"output_tokens"`
	CostUpperNanodollars int64 `json:"cost_upper_nanodollars"` // Uncached rates; reasoning included.
}
