package subusage

import (
	"sync"
	"time"
)

type breaker struct {
	mutex    sync.Mutex
	base     time.Duration
	maximum  time.Duration
	failures int
	next     time.Time
	now      func() time.Time
}

func newBreaker(base, maximum time.Duration, now func() time.Time) *breaker {
	return &breaker{base: base, maximum: maximum, now: now}
}

func (breaker *breaker) allow() bool {
	breaker.mutex.Lock()
	defer breaker.mutex.Unlock()
	return breaker.next.IsZero() || !breaker.now().Before(breaker.next)
}

func (breaker *breaker) failure() {
	breaker.mutex.Lock()
	defer breaker.mutex.Unlock()
	breaker.failures++
	pause := breaker.base * time.Duration(1<<min(breaker.failures-1, 20))
	if pause > breaker.maximum {
		pause = breaker.maximum
	}
	breaker.next = breaker.now().Add(pause)
}

func (breaker *breaker) success() {
	breaker.mutex.Lock()
	defer breaker.mutex.Unlock()
	breaker.failures = 0
	breaker.next = time.Time{}
}
