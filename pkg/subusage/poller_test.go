package subusage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCollectReturnsCompleteSnapshotAndClaudeFallback(t *testing.T) {
	home := t.TempDir()
	now := time.Unix(2000, 0).UTC()
	desktopPath := filepath.Join(home, "claude-usage.json")
	payload, err := json.Marshal(map[string]any{"samples": []map[string]any{{"t": now.UnixMilli(), "u": map[string]float64{"fh": 20, "sd": 30}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(desktopPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	poller, err := New(Config{HomeDirectory: home, Paths: Paths{ClaudeDesktopUsage: desktopPath}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := poller.Collect(context.Background())
	if len(snapshot.Providers) != 9 || snapshot.GeneratedAt != now || !snapshot.Providers[1].Available || snapshot.Providers[1].Source != "claude_desktop_plan_usage" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestSnapshotReturnsDefensiveWindowCopy(t *testing.T) {
	poller, err := New(Config{HomeDirectory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	poller.mutex.Lock()
	poller.providers[0].Session = &Window{UsedPct: 10}
	poller.mutex.Unlock()
	first := poller.Snapshot()
	first.Providers[0].Session.UsedPct = 99
	second := poller.Snapshot()
	if second.Providers[0].Session.UsedPct != 10 {
		t.Fatalf("cached window mutated: %+v", second.Providers[0].Session)
	}
}
