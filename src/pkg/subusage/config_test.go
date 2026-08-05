package subusage

import "testing"

func TestNormalizeConfigRequiresExplicitHome(t *testing.T) {
	_, err := New(Config{})
	if err == nil {
		t.Fatal("New accepted configuration without an explicit home resolver")
	}
}

func TestNormalizeConfigUsesInjectedHomeResolver(t *testing.T) {
	poller, err := New(Config{HomeResolver: func() (string, error) { return "/configured/home", nil }})
	if err != nil {
		t.Fatalf("New returned error: %v", err)
	}
	if poller.settings.paths.CodexSessions != "/configured/home/.codex/sessions" {
		t.Fatalf("Codex path = %q", poller.settings.paths.CodexSessions)
	}
}
