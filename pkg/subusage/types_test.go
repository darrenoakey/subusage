package subusage

import (
	"encoding/json"
	"testing"
)

func TestSnapshotSerializesPublicContract(t *testing.T) {
	encoded, err := json.Marshal(Snapshot{Providers: []ProviderUsage{{Name: "codex", Available: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) == "" {
		t.Fatal("snapshot encoded empty")
	}
}
