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
