package subusage

import (
	"math"
	"time"
)

// SessionWindowSeconds, MinuteWindowSeconds and WeeklyWindowSeconds are the
// canonical rolling windows.
const (
	SessionWindowSeconds = 5.0 * 3600.0
	MinuteWindowSeconds  = 60.0
	WeeklyWindowSeconds  = 7.0 * 24.0 * 3600.0
)

// elapsedPct returns the fraction (0-100) of a window that has elapsed given the
// window length and its reset (end) time. Ported from the Rust `elapsed_pct`.
func elapsedPct(resetsAt time.Time, windowSeconds float64, now time.Time) float64 {
	if windowSeconds <= 0 {
		return 0
	}
	windowStart := resetsAt.Add(-time.Duration(int64(windowSeconds)) * time.Second)
	return clampPct(now.Sub(windowStart).Seconds() / windowSeconds * 100)
}

func clampPct(value float64) float64 {
	if math.IsNaN(value) || value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

// scoreProvider derives the burn-rate score for one provider from its windows.
// The authoritative subscription window is used when the provider names one via
// Representative (Anthropic's unified representative-claim); otherwise the
// weekly window is preferred as the meaningful billing signal. The per-minute
// rate-limit window is also considered so a provider that is temporarily
// request-limited is not scored as if it had headroom. score = used_pct -
// elapsed_pct (negative = under budget).
func scoreProvider(p *ProviderUsage) {
	score := 0.0
	switch {
	case p.Representative != "" && p.Session != nil && p.Session.Label == p.Representative:
		score = windowScore(p.Session)
	case p.Representative != "" && p.Weekly != nil && p.Weekly.Label == p.Representative:
		score = windowScore(p.Weekly)
	case p.Weekly != nil && (p.Weekly.UsedPct > 0 || p.Weekly.ElapsedPct > 0):
		score = p.Weekly.UsedPct - p.Weekly.ElapsedPct
	case p.Session != nil && (p.Session.UsedPct > 0 || p.Session.ElapsedPct > 0):
		score = p.Session.UsedPct - p.Session.ElapsedPct
	}
	if p.Minute != nil {
		if ms := windowScore(p.Minute); ms > score {
			score = ms
		}
	}
	p.Score = score
	p.StateIndex = scoreToState(score)
}

func windowScore(w *Window) float64 {
	return w.UsedPct - w.ElapsedPct
}

// scoreToState maps a score to a state index 1-10 (mood illustration).
func scoreToState(score float64) int {
	for _, b := range []struct {
		threshold float64
		state     int
	}{
		{-30, 1}, {-20, 2}, {-10, 3}, {-5, 4}, {-2, 5},
		{2, 6}, {10, 7}, {20, 8}, {30, 9},
	} {
		if score <= b.threshold {
			return b.state
		}
	}
	return 10
}

// combineScores blends the per-provider scores into a single value skewed toward
// the worst (hottest) provider: combined = mean + (max - mean) * 0.6.
func combineScores(providers []ProviderUsage) Combined {
	scores := make([]float64, 0, len(providers))
	for i := range providers {
		if providers[i].Available {
			scores = append(scores, providers[i].Score)
		}
	}
	if len(scores) == 0 {
		return Combined{Score: 0, StateIndex: 6, Pace: paceLabel(0), Providers: 0}
	}
	sum, max := 0.0, scores[0]
	for _, s := range scores {
		sum += s
		if s > max {
			max = s
		}
	}
	mean := sum / float64(len(scores))
	combined := mean + (max-mean)*0.6
	return Combined{
		Score:      combined,
		StateIndex: scoreToState(combined),
		Pace:       paceLabel(combined),
		Providers:  len(scores),
	}
}

// paceLabel returns the pace summary (plain text, matching the Rust facade).
func paceLabel(score float64) string {
	switch {
	case score < -10:
		return "Well under budget"
	case score < 0:
		return "Slightly under budget"
	case score < 10:
		return "Watch your pace"
	default:
		return "Over budget - slow down!"
	}
}
