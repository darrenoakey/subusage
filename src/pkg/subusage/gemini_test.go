package subusage

import (
	"testing"
	"time"
)

func TestGeminiWindowUsesMostConsumedCapturedBucket(t *testing.T) {
	now := time.Date(2026, 8, 5, 0, 0, 0, 0, time.UTC)
	window := geminiWindow([]geminiBucket{{ModelId: "a", RemainingFraction: .8, ResetTime: "2026-08-06T00:00:00Z"}, {ModelId: "b", RemainingFraction: .25, ResetTime: "2026-08-06T00:00:00Z"}}, now)
	if window == nil || window.UsedPct != 75 || window.Label != "24h" {
		t.Fatalf("window = %+v", window)
	}
}
