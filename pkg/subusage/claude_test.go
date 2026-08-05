package subusage

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClaudeUsageFromCapturedHeaders(t *testing.T) {
	now := time.Unix(1000, 0)
	headers := http.Header{}
	headers.Set("anthropic-ratelimit-unified-5h-utilization", "0.25")
	headers.Set("anthropic-ratelimit-unified-5h-reset", "2000")
	headers.Set("anthropic-ratelimit-unified-7d-utilization", "60")
	headers.Set("anthropic-ratelimit-unified-7d-reset", "10000")
	headers.Set("anthropic-ratelimit-unified-representative-claim", "seven_day")
	provider := claudeUsageFromHeaders(headers, now)
	if !provider.Available || provider.Session.UsedPct != 25 || provider.Weekly.UsedPct != 60 || provider.Representative != "7d" {
		t.Fatalf("provider = %+v", provider)
	}
}

func TestClaudeDesktopReadingUsesFreshCapturedSample(t *testing.T) {
	now := time.Unix(2000, 0).UTC()
	path := filepath.Join(t.TempDir(), "usage.json")
	payload, err := json.Marshal(map[string]any{"samples": []map[string]any{{"t": now.Add(-time.Minute).UnixMilli(), "u": map[string]float64{"fh": 30, "sd": 40}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	provider, ok := claudeDesktopReading(now, path, "probe unavailable")
	if !ok || provider.Source != "claude_desktop_plan_usage" || provider.Session.UsedPct != 30 {
		t.Fatalf("provider = %+v, ok=%v", provider, ok)
	}
}

func TestClaudeDesktopReadingDerivesWindowMetadataFromResetBoundaries(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	path := writeClaudeDesktopSamples(t, []claudeDesktopSample{
		claudeDesktopTestSample(now.Add(-4*24*time.Hour-time.Hour), "selected", 10, 69),
		claudeDesktopTestSample(now.Add(-4*24*time.Hour), "selected", 0, 0),
		claudeDesktopTestSample(now.Add(-3*time.Hour), "selected", 60, 65),
		claudeDesktopTestSample(now.Add(-2*time.Hour), "selected", 0, 60),
		claudeDesktopTestSample(now.Add(-3*time.Minute), "selected", 47, 70),
	})

	provider, ok := claudeDesktopReading(now, path, "probe unavailable")
	if !ok {
		t.Fatal("expected desktop fallback reading")
	}
	assertClaudeDesktopWindow(t, provider.Session, 47, now.Add(3*time.Hour), 40)
	assertClaudeDesktopWindow(t, provider.Weekly, 70, now.Add(3*24*time.Hour), 400.0/7.0)
}

func TestClaudeDesktopReadingSuppressesUntrustworthyResetBoundaries(t *testing.T) {
	now := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name         string
		samples      []claudeDesktopSample
		wantFiveHour float64
		wantSevenDay float64
	}{
		{
			name: "reordered timestamps",
			samples: []claudeDesktopSample{
				claudeDesktopTestSample(now.Add(-3*time.Minute), "selected", 44, 63),
				claudeDesktopTestSample(now.Add(-4*time.Hour), "selected", 70, 75),
				claudeDesktopTestSample(now.Add(-2*time.Hour), "selected", 0, 0),
			},
			wantFiveHour: 44,
			wantSevenDay: 63,
		},
		{
			name: "duplicate timestamps",
			samples: []claudeDesktopSample{
				claudeDesktopTestSample(now.Add(-4*time.Hour), "selected", 70, 75),
				claudeDesktopTestSample(now.Add(-2*time.Hour), "selected", 0, 0),
				claudeDesktopTestSample(now.Add(-2*time.Hour), "selected", 35, 40),
				claudeDesktopTestSample(now.Add(-3*time.Minute), "selected", 44, 63),
			},
			wantFiveHour: 44,
			wantSevenDay: 63,
		},
		{
			name: "invalid timestamp",
			samples: []claudeDesktopSample{
				claudeDesktopTestSample(time.UnixMilli(0), "selected", 70, 75),
				claudeDesktopTestSample(now.Add(-2*time.Hour), "selected", 0, 0),
				claudeDesktopTestSample(now.Add(-3*time.Minute), "selected", 44, 63),
			},
			wantFiveHour: 44,
			wantSevenDay: 63,
		},
		{
			name: "future boundary",
			samples: []claudeDesktopSample{
				claudeDesktopTestSample(now.Add(-time.Hour), "selected", 70, 75),
				claudeDesktopTestSample(now.Add(time.Minute), "selected", 0, 0),
			},
		},
		{
			name: "cross organization transition",
			samples: []claudeDesktopSample{
				claudeDesktopTestSample(now.Add(-2*time.Hour), "other", 70, 75),
				claudeDesktopTestSample(now.Add(-time.Hour), "selected", 0, 0),
				claudeDesktopTestSample(now.Add(-3*time.Minute), "selected", 44, 63),
			},
			wantFiveHour: 44,
			wantSevenDay: 63,
		},
		{
			name: "absent boundary",
			samples: []claudeDesktopSample{
				claudeDesktopTestSample(now.Add(-time.Hour), "selected", 10, 20),
				claudeDesktopTestSample(now.Add(-3*time.Minute), "selected", 44, 63),
			},
			wantFiveHour: 44,
			wantSevenDay: 63,
		},
		{
			name: "expired boundary",
			samples: []claudeDesktopSample{
				claudeDesktopTestSample(now.Add(-8*24*time.Hour-time.Hour), "selected", 70, 75),
				claudeDesktopTestSample(now.Add(-8*24*time.Hour), "selected", 0, 0),
				claudeDesktopTestSample(now.Add(-3*time.Minute), "selected", 44, 63),
			},
			wantFiveHour: 44,
			wantSevenDay: 63,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := writeClaudeDesktopSamples(t, test.samples)
			provider, ok := claudeDesktopReading(now, path, "probe unavailable")
			if !ok {
				t.Fatal("expected fresh desktop fallback reading")
			}
			if provider.Session.UsedPct != test.wantFiveHour || provider.Weekly.UsedPct != test.wantSevenDay {
				t.Fatalf("latest organization usage: session=%+v weekly=%+v", provider.Session, provider.Weekly)
			}
			if provider.Session.ResetsAt != nil || provider.Session.ElapsedPct != 0 ||
				provider.Weekly.ResetsAt != nil || provider.Weekly.ElapsedPct != 0 {
				t.Fatalf("untrustworthy metadata: session=%+v weekly=%+v", provider.Session, provider.Weekly)
			}
		})
	}
}

func claudeDesktopTestSample(at time.Time, organization string, fiveHour, sevenDay float64) claudeDesktopSample {
	sample := claudeDesktopSample{Timestamp: at.UnixMilli(), Organization: organization}
	sample.Usage.FiveHour = fiveHour
	sample.Usage.SevenDay = sevenDay
	return sample
}

func writeClaudeDesktopSamples(t *testing.T, samples []claudeDesktopSample) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage.json")
	payload, err := json.Marshal(claudeDesktopFile{Samples: samples})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertClaudeDesktopWindow(t *testing.T, window *Window, used float64, reset time.Time, elapsed float64) {
	t.Helper()
	if window == nil || window.UsedPct != used || window.ResetsAt == nil {
		t.Fatalf("window = %+v, want used=%v reset=%v", window, used, reset)
	}
	if !window.ResetsAt.Equal(reset) {
		t.Fatalf("resets_at = %v, want %v", *window.ResetsAt, reset)
	}
	if difference := window.ElapsedPct - elapsed; difference < -0.01 || difference > 0.01 {
		t.Fatalf("elapsed_pct = %v, want %v", window.ElapsedPct, elapsed)
	}
}
