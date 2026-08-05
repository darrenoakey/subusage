package subusage

import (
	"testing"
	"time"
)

func TestMapZaiLimitsIgnoresNonTokenQuota(t *testing.T) {
	reset := time.Unix(2000, 0).UnixMilli()
	session, weekly := mapZaiLimits([]zaiLimit{{Type: "TIME_LIMIT", Unit: 5, Number: 1, Percentage: 99, NextResetTime: reset}, {Type: "TOKENS_LIMIT", Unit: 3, Number: 5, Percentage: 20, NextResetTime: reset}, {Type: "TOKENS_LIMIT", Unit: 6, Number: 1, Percentage: 40, NextResetTime: reset}}, time.Unix(1000, 0))
	if session == nil || weekly == nil || session.UsedPct != 20 || weekly.UsedPct != 40 {
		t.Fatalf("windows = %+v %+v", session, weekly)
	}
}
