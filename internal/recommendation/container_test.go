package recommendation

import (
	"os"
	"testing"
)

// Invoked only by scripts/check-container.sh against disposable Docker volumes.
func TestContainerJournal(t *testing.T) {
	mode := os.Getenv("CONTAINER_JOURNAL_CHECK")
	if mode == "" {
		t.Skip("container-only storage check")
	}
	if os.Geteuid() == 0 {
		t.Fatal("container must run as non-root")
	}
	j := FileRecommendationJournal{Directory: "/app/.tradingbot-recommendations"}
	record := journalRecord(t, aiSnapshot(), aiDecision())
	switch mode {
	case "write":
		if err := j.Save(record); err != nil {
			t.Fatal(err)
		}
	case "readonly":
		if err := j.Save(record); err == nil {
			t.Fatal("read-only journal write succeeded")
		}
		return
	case "read":
	default:
		t.Fatalf("unknown check %q", mode)
	}
	latest, err := j.Latest(record.AccountID, []string{record.Symbol})
	if err != nil {
		t.Fatal(err)
	}
	if latest[record.Symbol] == nil {
		t.Fatal("persisted recommendation missing")
	}
	if mode == "write" && latest[record.Symbol].ID != record.ID {
		t.Fatal("saved recommendation not read back")
	}
}
