package subusage

import "testing"

func TestPackageProviderOrderIsStable(t *testing.T) {
	providers := initialProviders()
	if providers[0].Name != "codex" || providers[5].Name != "gemini" {
		t.Fatalf("provider order changed: %+v", providers)
	}
}
