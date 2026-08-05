package subusage

import "testing"

func TestScoreProviderUsesRepresentativeWindowAndMinuteMaximum(t *testing.T) {
	provider := ProviderUsage{Available: true, Representative: "5h", Session: &Window{Label: "5h", UsedPct: 60, ElapsedPct: 50}, Weekly: &Window{Label: "7d", UsedPct: 90, ElapsedPct: 10}, Minute: &Window{UsedPct: 80, ElapsedPct: 20}}
	scoreProvider(&provider)
	if provider.Score != 60 {
		t.Fatalf("score = %v, want 60", provider.Score)
	}
}

func TestCombineScoresSkewsTowardHottestProvider(t *testing.T) {
	combined := combineScores([]ProviderUsage{{Available: true, Score: -10}, {Available: true, Score: 20}})
	if combined.Score != 14 || combined.Providers != 2 {
		t.Fatalf("combined = %+v", combined)
	}
}
