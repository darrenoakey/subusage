package subusage

import (
	"net/http"
	"testing"
	"time"
)

func TestXaiParseCapturedCreditUsage(t *testing.T) {
	usage, err := xaiParseCreditUsage([]byte(`{"config":{"creditUsagePercent":37.5,"currentPeriod":{"start":"2026-08-01T00:00:00Z","end":"2026-08-08T00:00:00Z"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if usage.usedPct != 37.5 || usage.windowSeconds != WeeklyWindowSeconds || usage.resetsAt == nil || !usage.resetsAt.Equal(time.Date(2026, 8, 8, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestParseXaiCapturedRateLimitHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Set("x-ratelimit-limit-tokens", "1000")
	headers.Set("x-ratelimit-remaining-tokens", "250")
	headers.Set("x-ratelimit-limit-requests", "10")
	headers.Set("x-ratelimit-remaining-requests", "4")
	limits, err := parseXaiRateLimits(headers)
	if err != nil {
		t.Fatal(err)
	}
	if limits.tokenRemaining != 250 || limits.requestRemaining != 4 {
		t.Fatalf("limits = %+v", limits)
	}
}
