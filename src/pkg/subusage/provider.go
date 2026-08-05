package subusage

import (
	"strings"
	"time"
)

// unavailable is a provider that could not be read (available=false). state_index
// 6 is the neutral "zen" mood so an unread provider does not skew the combined
// gauge hot or cold.
func unavailable(name, displayName, reason string) ProviderUsage {
	return ProviderUsage{
		Name:        name,
		DisplayName: displayName,
		State:       "unavailable",
		Available:   false,
		Exact:       false,
		Source:      usageReaderSource(name),
		Reason:      reason,
		StateIndex:  6,
	}
}

// unknownProvider is a postpaid provider with no local remaining-budget source
// wired (bedrock/openai): available (you can use it) but not exact.
func unknownProvider(name, displayName, reason string) ProviderUsage {
	return ProviderUsage{
		Name:        name,
		DisplayName: displayName,
		Plan:        "postpaid",
		State:       "unknown",
		Available:   true,
		Exact:       false,
		Source:      usageReaderSource(name),
		Reason:      reason,
		StateIndex:  6,
	}
}

// localProvider is local inference (ollama): available, exact, but no metered
// token budget to burn.
func localProvider(name, displayName, reason string) ProviderUsage {
	return ProviderUsage{
		Name:        name,
		DisplayName: displayName,
		Plan:        "local",
		State:       "local",
		Available:   true,
		Exact:       true,
		Source:      "local_model_capacity",
		Reason:      reason,
		StateIndex:  6,
	}
}

func usageReaderSource(name string) string {
	switch name {
	case "codex":
		return "codex_session_rate_limits"
	case "claude":
		return "claude_api_rate_limits"
	case "zai":
		return "zai_quota_endpoint"
	case "xai":
		return "xai_subscription_rate_limits"
	case "kimi":
		return "kimi_usages_endpoint"
	case "gemini":
		return "gemini_cloudcode_quota"
	default:
		return "subscription_usage_reader"
	}
}

// markExact flips a provider to the available/exact state after a successful read
// and stamps the read time.
func markExact(p *ProviderUsage, now time.Time) {
	p.Available = true
	p.Exact = true
	p.State = "exact"
	p.Source = usageReaderSource(p.Name)
	t := now
	p.UpdatedAt = &t
	p.Reason = ""
}

// initialProviders is the not-yet-polled starting vector, in the fixed order the
// poller round-robins and the snapshot serializes.
func initialProviders() []ProviderUsage {
	return []ProviderUsage{
		unavailable("codex", "Codex", "not yet polled"),
		unavailable("claude", "Claude", "not yet polled"),
		unavailable("zai", "GLM-5", "not yet polled"),
		unavailable("xai", "Grok", "not yet polled"),
		unavailable("kimi", "Kimi K3", "not yet polled"),
		unavailable("gemini", "Gemini", "not yet polled"),
		localProvider("ollama", "Ollama", "local inference has no metered token budget"),
		unknownProvider("bedrock", "Amazon Bedrock", "AWS postpaid path; no local remaining-budget source wired"),
		unknownProvider("openai", "OpenAI API", "direct OpenAI API billing budget reader not wired"),
	}
}

// stateStale marks a reading whose numbers are the last SUCCESSFUL poll but
// whose newest probe failed. It is deliberately distinct from "unavailable"
// (nothing was ever read) so consumers can tell "the reader broke" from "the
// provider said no".
const stateStale = "stale"

// mergeLastGood keeps the last successful reading when a refresh comes back
// unavailable, so a failed probe never replaces a good value. A transient
// Claude rate-limit failure retains the last exact quota with a rewritten
// reason; any other NON-definitive failure after a prior success is carried
// forward as a stale reading. A definitive failure (the credentials are gone —
// we know we cannot call this provider at all) still clears availability,
// because reporting a usable quota for a provider we provably cannot reach
// would send turns at a dead endpoint.
func mergeLastGood(prev, next ProviderUsage) ProviderUsage {
	if next.Available {
		return next
	}
	if shouldPreserveLastGoodOnTransientFailure(prev, next) {
		retained := prev
		retained.Reason = "last exact quota retained; latest poll deferred: " + next.Reason
		return retained
	}
	if prev.Available && !isDefinitiveUsageFailure(next.Reason) {
		return staleReading(prev, next.Reason)
	}
	if prev.Available {
		// Definitive: keep the labelling context (plan, when we last had a
		// real reading) but surface the provider as unavailable.
		failed := next
		failed.UpdatedAt = prev.UpdatedAt
		if failed.Plan == "" {
			failed.Plan = prev.Plan
		}
		return failed
	}
	return next
}

// isDefinitiveUsageFailure reports whether a failed usage probe proves the
// provider is unusable rather than merely unmeasured. Missing or unusable
// CREDENTIALS are the definitive case: no retry of the gauge will help and any
// turn routed there fails immediately. Everything else — timeouts, deferrals,
// endpoint 5xx, parse errors — measures the probe, not the provider, and must
// not evict a good reading.
func isDefinitiveUsageFailure(reason string) bool {
	lowered := strings.ToLower(reason)
	for _, marker := range []string{
		"credentials not in daz-secrets",
		"credentials missing",
		"credentials not found",
		"credentials have no",
		"no auth entries",
		"unauthorized",
		"has no access token",
		"no refresh token",
	} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}

// staleReading carries the last good reading forward when the newest probe
// failed. A failed probe measures the PROBE, not the quota: the previous
// behaviour replaced a good reading with available=false, which the catalog's
// capacity derivation then read as "exhausted" and silently dropped a perfectly
// healthy provider out of the agentic pool (and hard-429'd an explicit pin) on
// an encrypted-provider hiccup or a quota-endpoint timeout. The retained reading keeps its
// windows, plan and original updated_at — the staleness is visible as
// state="stale" plus that ageing timestamp — so capacity keeps reasoning about
// the last thing actually measured instead of inventing an outage.
func staleReading(prev ProviderUsage, reason string) ProviderUsage {
	stale := prev
	stale.State = stateStale
	if reason == "" {
		reason = "usage probe failed"
	}
	stale.Reason = "last good reading retained (stale); latest poll failed: " + reason
	return stale
}

func shouldPreserveLastGoodOnTransientFailure(prev, next ProviderUsage) bool {
	return prev.Available && prev.Exact && next.Name == "claude" &&
		isTransientClaudeUsageFailure(next.Reason)
}
