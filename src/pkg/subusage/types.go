// Package subusage computes subscription-burn usage in-process for reusable
// clients that need a cached, provider-neutral quota snapshot.
//
// Each subscription provider reports rolling windows. The 5-hour "session" and
// 7-day "weekly" windows are the subscription-burn budget. A 1-minute "minute"
// window carries the current per-minute rate-limit headroom. The library never
// invents numbers — a provider that cannot be read reports available=false with a
// concrete reason, and the poller retains the last good reading through transient
// failures.
package subusage

import "time"

// Window is one rolling usage window (5-hour session, 1-minute rate-limit, or
// 7-day weekly). Ported from the Rust `Window` struct: resets_at is omitted when
// unknown. Optional fields are omitted when a provider does not report them.
type Window struct {
	Label         string     `json:"label"`
	WindowSeconds float64    `json:"window_seconds"`
	UsedPct       float64    `json:"used_pct"`
	ElapsedPct    float64    `json:"elapsed_pct"`
	ResetsAt      *time.Time `json:"resets_at,omitempty"`
}

// ProviderUsage is a single provider's gauge state. Field order mirrors the Rust
// `ProviderUsage` struct so the serialized key order matches byte-for-byte;
// plan/reason/session/minute/weekly/representative/updated_at are omitted when
// empty/null. The minute window carries the tightest per-minute rate-limit
// dimension (requests, input tokens, output tokens). Representative names the
// authoritative subscription window ("5h" or "7d") when the provider reports one
// (Anthropic's unified representative-claim header); other windows are shown for
// context but do not drive capacity decisions.
type ProviderUsage struct {
	Name           string     `json:"name"`
	DisplayName    string     `json:"display_name"`
	Plan           string     `json:"plan,omitempty"`
	State          string     `json:"state"`
	Available      bool       `json:"available"`
	Exact          bool       `json:"exact"`
	Source         string     `json:"source"`
	UpdatedAt      *time.Time `json:"updated_at,omitempty"`
	Reason         string     `json:"reason,omitempty"`
	Representative string     `json:"representative,omitempty"`
	Session        *Window    `json:"session,omitempty"`
	Minute         *Window    `json:"minute,omitempty"`
	Weekly         *Window    `json:"weekly,omitempty"`
	Score          float64    `json:"score"`
	StateIndex     int        `json:"state_index"`
}

// Combined is the worst-skewed blend across all available providers.
type Combined struct {
	Score      float64 `json:"score"`
	StateIndex int     `json:"state_index"`
	Pace       string  `json:"pace"`
	Providers  int     `json:"providers"`
}

// Snapshot is one complete cached subscription-usage feed.
type Snapshot struct {
	Providers   []ProviderUsage `json:"providers"`
	Combined    Combined        `json:"combined"`
	GeneratedAt time.Time       `json:"generated_at"`
}
