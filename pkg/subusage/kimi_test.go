package subusage

import (
	"testing"
	"time"
)

func TestKimiQuotaWindowParsesCapturedQuota(t *testing.T) {
	reset := time.Unix(2000, 0).UTC()
	window := kimiQuotaWindow("5h", &kimiQuota{Limit: "100", Remaining: "40", ResetTime: &reset}, SessionWindowSeconds, time.Unix(1000, 0))
	if window == nil || window.UsedPct != 60 || window.Label != "5h" {
		t.Fatalf("window = %+v", window)
	}
}
