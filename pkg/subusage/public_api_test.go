package subusage_test

import (
	"testing"

	"github.com/darrenoakey/subusage/pkg/subusage"
)

func TestDocumentedImportConstructsPoller(t *testing.T) {
	poller, err := subusage.New(subusage.Config{HomeDirectory: t.TempDir()})
	if err != nil {
		t.Fatalf("constructing poller through public API: %v", err)
	}
	if poller == nil {
		t.Fatal("constructing poller through public API returned nil")
	}
}
