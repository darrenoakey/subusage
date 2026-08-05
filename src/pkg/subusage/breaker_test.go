package subusage

import (
	"testing"
	"time"
)

func TestBreakerEscalatesAndSuccessResets(t *testing.T) {
	now := time.Unix(1000, 0)
	breaker := newBreaker(time.Minute, 15*time.Minute, func() time.Time { return now })
	breaker.failure()
	if breaker.allow() {
		t.Fatal("breaker allowed immediately after failure")
	}
	now = now.Add(time.Minute)
	if !breaker.allow() {
		t.Fatal("breaker remained closed after base interval")
	}
	breaker.failure()
	now = now.Add(time.Minute)
	if breaker.allow() {
		t.Fatal("breaker did not escalate second failure")
	}
	breaker.success()
	if !breaker.allow() {
		t.Fatal("breaker did not reset on success")
	}
}
