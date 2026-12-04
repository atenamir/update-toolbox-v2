package application

import (
	"testing"
	"time"
)

func TestNativeRetentionKeepsNewestPerComponent(t *testing.T) {
	now := time.Now()
	all := []NativePruneCandidate{
		{Component: "baadbaan", Snapshot: "old", FinishedAt: now.Add(-10 * 24 * time.Hour)},
		{Component: "technical", Snapshot: "only-technical", FinishedAt: now.Add(-10 * 24 * time.Hour)},
		{Component: "baadbaan", Snapshot: "recent", FinishedAt: now.Add(-time.Hour)},
		{Component: "baadbaan", Snapshot: "too-recent", FinishedAt: now.Add(-2 * time.Hour)},
	}
	got := nativeRetentionCandidates(all, 1, now.Add(-24*time.Hour))
	if len(got) != 1 || got[0].Snapshot != "old" {
		t.Fatalf("incorrect native retention %+v", got)
	}
}
