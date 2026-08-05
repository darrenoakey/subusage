package subusage

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const (
	providerCount          = 6
	claudeIndex            = 1
	providerBreakerBase    = time.Minute
	providerBreakerMaximum = 15 * time.Minute
)

// Poller caches provider readings, retains last-good data through transient
// failures, and optionally refreshes them in a background loop.
type Poller struct {
	mutex                sync.Mutex
	providers            []ProviderUsage
	combined             Combined
	generatedAt          time.Time
	nextProvider         int
	lastSnapshotRead     time.Time
	claudeProbeNotBefore time.Time
	breakers             []*breaker
	settings             settings
}

// New validates configuration and creates an idle poller with standard static
// entries for local and postpaid providers.
func New(config Config) (*Poller, error) {
	settings, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	providers := initialProviders()
	breakers := make([]*breaker, providerCount)
	for index := range breakers {
		if index != claudeIndex {
			breakers[index] = newBreaker(providerBreakerBase, providerBreakerMaximum, settings.now)
		}
	}
	return &Poller{providers: providers, combined: combineScores(providers), breakers: breakers, settings: settings}, nil
}

// Start performs a complete collection and then refreshes one provider per
// active tick until context cancellation. It returns immediately.
func (poller *Poller) Start(context context.Context) {
	go poller.run(context)
}

func (poller *Poller) run(context context.Context) {
	poller.Collect(context)
	delay := poller.settings.idle
	for wait(context, delay) {
		if poller.snapshotRecentlyRead() {
			poller.refreshNext(context)
			delay = poller.settings.poll
		} else {
			delay = poller.settings.idle
		}
	}
}

func wait(context context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-context.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Collect performs one complete provider poll, updates the cache atomically,
// and returns the resulting snapshot. Per-provider failures remain represented
// in the snapshot and do not fail the whole collection.
func (poller *Poller) Collect(context context.Context) Snapshot {
	now := poller.settings.now().UTC()
	next := make([]ProviderUsage, providerCount)
	for index := range next {
		if context.Err() != nil {
			next[index] = poller.previous(index)
			continue
		}
		next[index] = poller.readProviderSafe(context, index, now)
		poller.recordOutcome(index, next[index])
	}
	poller.mutex.Lock()
	for index := range next {
		poller.providers[index] = mergeLastGood(poller.providers[index], next[index])
	}
	poller.generatedAt = now
	poller.combined = combineScores(poller.providers)
	snapshot := poller.snapshotLocked(false)
	poller.mutex.Unlock()
	return snapshot
}

// Snapshot returns a defensive copy of the latest cached reading without I/O.
func (poller *Poller) Snapshot() Snapshot {
	poller.mutex.Lock()
	defer poller.mutex.Unlock()
	poller.lastSnapshotRead = poller.settings.now()
	return poller.snapshotLocked(false)
}

func (poller *Poller) snapshotLocked(markRead bool) Snapshot {
	if markRead {
		poller.lastSnapshotRead = poller.settings.now()
	}
	providers := make([]ProviderUsage, len(poller.providers))
	for index := range poller.providers {
		providers[index] = cloneProvider(poller.providers[index])
	}
	return Snapshot{Providers: providers, Combined: poller.combined, GeneratedAt: poller.generatedAt}
}

func cloneProvider(provider ProviderUsage) ProviderUsage {
	provider.Session = cloneWindow(provider.Session)
	provider.Minute = cloneWindow(provider.Minute)
	provider.Weekly = cloneWindow(provider.Weekly)
	if provider.UpdatedAt != nil {
		value := *provider.UpdatedAt
		provider.UpdatedAt = &value
	}
	return provider
}

func cloneWindow(window *Window) *Window {
	if window == nil {
		return nil
	}
	copy := *window
	if window.ResetsAt != nil {
		value := *window.ResetsAt
		copy.ResetsAt = &value
	}
	return &copy
}

func (poller *Poller) snapshotRecentlyRead() bool {
	poller.mutex.Lock()
	defer poller.mutex.Unlock()
	return !poller.lastSnapshotRead.IsZero() && poller.settings.now().Sub(poller.lastSnapshotRead) <= poller.settings.idleWindow
}

func (poller *Poller) refreshNext(context context.Context) {
	poller.mutex.Lock()
	index := poller.nextProvider % providerCount
	poller.nextProvider++
	poller.mutex.Unlock()
	if index != claudeIndex && !poller.breakers[index].allow() {
		return
	}
	next := poller.readProviderSafe(context, index, poller.settings.now().UTC())
	poller.recordOutcome(index, next)
	poller.mutex.Lock()
	poller.providers[index] = mergeLastGood(poller.providers[index], next)
	poller.generatedAt = poller.settings.now().UTC()
	poller.combined = combineScores(poller.providers)
	poller.mutex.Unlock()
}

func (poller *Poller) previous(index int) ProviderUsage {
	poller.mutex.Lock()
	defer poller.mutex.Unlock()
	return cloneProvider(poller.providers[index])
}

func (poller *Poller) recordOutcome(index int, usage ProviderUsage) {
	if index == claudeIndex {
		return
	}
	if usage.Available {
		poller.breakers[index].success()
	} else {
		poller.breakers[index].failure()
	}
}

func (poller *Poller) readProviderSafe(context context.Context, index int, now time.Time) (next ProviderUsage) {
	previous := poller.previous(index)
	defer func() {
		if recovered := recover(); recovered != nil {
			next = unavailable(previous.Name, previous.DisplayName, fmt.Sprintf("provider poll panicked: %v", recovered))
		}
	}()
	if index == claudeIndex {
		return poller.readClaudeGated(context, now)
	}
	return poller.readProvider(context, index, now)
}

func (poller *Poller) readProvider(context context.Context, index int, now time.Time) ProviderUsage {
	switch index {
	case 0:
		return codexProvider(now, poller.settings.paths.CodexSessions)
	case 2:
		return zaiProvider(context, now, poller.settings)
	case 3:
		return xaiProvider(context, now, poller.settings)
	case 4:
		return kimiProvider(context, now, poller.settings)
	case 5:
		return geminiProvider(context, now, poller.settings)
	default:
		return unavailable("unknown", "Unknown", "unknown subscription provider")
	}
}

func (poller *Poller) readClaudeGated(context context.Context, now time.Time) ProviderUsage {
	poller.mutex.Lock()
	notBefore := poller.claudeProbeNotBefore
	poller.mutex.Unlock()
	if !notBefore.IsZero() && now.Before(notBefore) {
		return unavailable("claude", "Claude", "Claude usage probe deferred until "+notBefore.Format(time.RFC3339))
	}
	reading := claudeProviderReading(context, now, poller.settings)
	poller.mutex.Lock()
	poller.claudeProbeNotBefore = nextClaudeProbeGate(now, poller.claudeProbeNotBefore, reading)
	poller.mutex.Unlock()
	return reading.usage
}

func nextClaudeProbeGate(now, current time.Time, reading claudeReading) time.Time {
	if !reading.deferUntil.IsZero() {
		return clampProbeGate(now, reading.deferUntil)
	}
	if reading.usage.Available {
		return time.Time{}
	}
	return current
}

func clampProbeGate(now, until time.Time) time.Time {
	if until.Before(now.Add(time.Minute)) {
		return now.Add(time.Minute)
	}
	if until.After(now.Add(6 * time.Hour)) {
		return now.Add(6 * time.Hour)
	}
	return until
}
