package subusage

import (
	"strings"
	"testing"
	"time"
)

func TestMergeLastGoodRetainsTransientFailureAsStale(t *testing.T) {
	now := time.Unix(1000, 0)
	previous := ProviderUsage{Name: "kimi", DisplayName: "Kimi", Available: true, Exact: true, State: "exact", UpdatedAt: &now, Weekly: &Window{UsedPct: 40}}
	merged := mergeLastGood(previous, unavailable("kimi", "Kimi", "endpoint timed out"))
	if !merged.Available || merged.State != stateStale || merged.Weekly.UsedPct != 40 || !strings.Contains(merged.Reason, "retained") {
		t.Fatalf("merged = %+v", merged)
	}
}

func TestInitialProvidersIncludesStaticEntries(t *testing.T) {
	providers := initialProviders()
	if len(providers) != 9 || providers[6].Name != "ollama" || providers[7].Name != "bedrock" || providers[8].Name != "openai" {
		t.Fatalf("providers = %+v", providers)
	}
}
