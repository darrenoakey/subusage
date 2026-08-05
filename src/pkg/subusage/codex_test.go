package subusage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexProviderParsesCapturedWindowedEvent(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "rollout.jsonl")
	payload := `{"payload":{"type":"token_count"},"rate_limits":{"limit_id":"codex","primary":{"used_percent":25,"window_minutes":300,"resets_at":2000},"secondary":{"used_percent":50,"window_minutes":10080,"resets_at":10000},"plan_type":"pro"}}` + "\n"
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := codexProvider(time.Unix(1000, 0), directory)
	if !provider.Available || provider.Plan != "pro" || provider.Session.Label != "5h" || provider.Weekly.Label != "7d" {
		t.Fatalf("provider = %+v", provider)
	}
}
