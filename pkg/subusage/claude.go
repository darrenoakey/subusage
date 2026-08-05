package subusage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	claudeMessagesUrl             = "https://api.anthropic.com/v1/messages"
	claudeTokenUrl                = "https://platform.claude.com/v1/oauth/token"
	claudeClientId                = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	claudeProbeModel              = "claude-haiku-4-5-20251001"
	claudeDesktopPlanUsageMaxAge  = 30 * time.Minute
	claudeDesktopResetPriorFloor  = 25.0
	claudeDesktopResetCurrentCeil = 5.0
	claudeMinuteReserve           = 2
)

type claudeReading struct {
	usage      ProviderUsage
	deferUntil time.Time
}

func claudeProviderReading(context context.Context, now time.Time, settings settings) claudeReading {
	credential, err := readCredential(context, settings, "claude")
	if err != nil || strings.TrimSpace(credential.AccessToken) == "" {
		return claudeFallback(now, settings.paths.ClaudeDesktopUsage, "Claude credentials missing")
	}
	outcome, err := claudeUsageHeaders(context, settings.httpClient, credential.AccessToken)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "rejected (401)") && credential.RefreshToken != "" && settings.allowWrites {
		refreshed, refreshError := refreshJson(context, settings, "claude", claudeTokenUrl, credential, map[string]string{"grant_type": "refresh_token", "refresh_token": credential.RefreshToken, "client_id": claudeClientId})
		if refreshError == nil {
			outcome, err = claudeUsageHeaders(context, settings.httpClient, refreshed.AccessToken)
		}
	}
	if err != nil {
		return claudeFallback(now, settings.paths.ClaudeDesktopUsage, err.Error())
	}
	if outcome.status == http.StatusTooManyRequests {
		return claudeRateLimitedReading(outcome.headers, now)
	}
	return claudeSuccessfulReading(outcome.headers, now)
}

func readCredential(context context.Context, settings settings, provider string) (Credential, error) {
	if settings.credentials == nil {
		return Credential{}, fmt.Errorf("%s credentials missing", provider)
	}
	credential, err := settings.credentials.Credential(context, provider)
	if err != nil {
		return Credential{}, fmt.Errorf("%s credentials unavailable", provider)
	}
	return credential, nil
}

type claudeProbeOutcome struct {
	headers http.Header
	body    []byte
	status  int
}

func claudeUsageHeaders(context context.Context, client *http.Client, token string) (claudeProbeOutcome, error) {
	payload, err := json.Marshal(map[string]any{"model": claudeProbeModel, "max_tokens": 1, "messages": []map[string]string{{"role": "user", "content": "."}}})
	if err != nil {
		return claudeProbeOutcome{}, fmt.Errorf("encode Claude usage request: %w", err)
	}
	request, err := http.NewRequest(http.MethodPost, claudeMessagesUrl, bytes.NewReader(payload))
	if err != nil {
		return claudeProbeOutcome{}, fmt.Errorf("build Claude usage request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("anthropic-version", "2023-06-01")
	request.Header.Set("anthropic-beta", "oauth-2025-04-20,claude-code-20250219")
	request.Header.Set("Content-Type", "application/json")
	body, headers, status, err := performRequest(context, client, request)
	if err != nil {
		return claudeProbeOutcome{}, fmt.Errorf("claude usage: %w", err)
	}
	if status == http.StatusUnauthorized {
		return claudeProbeOutcome{}, fmt.Errorf("claude token rejected (401)")
	}
	if status != http.StatusOK && status != http.StatusTooManyRequests {
		return claudeProbeOutcome{}, fmt.Errorf("claude usage status %d", status)
	}
	return claudeProbeOutcome{headers: headers, body: body, status: status}, nil
}

func claudeSuccessfulReading(headers http.Header, now time.Time) claudeReading {
	provider := claudeUsageFromHeaders(headers, now)
	if !provider.Available {
		return claudeReading{usage: provider}
	}
	reading := claudeReading{usage: provider}
	if provider.Minute != nil && provider.Minute.ResetsAt != nil {
		remaining, err := strconv.ParseFloat(headers.Get("anthropic-ratelimit-requests-remaining"), 64)
		if err == nil && remaining < claudeMinuteReserve {
			reading.deferUntil = *provider.Minute.ResetsAt
		}
	}
	return reading
}

func claudeUsageFromHeaders(headers http.Header, now time.Time) ProviderUsage {
	provider := unavailable("claude", "Claude", "no Claude rate-limit headers in response")
	provider.Session = claudeWindow("5h", headers.Get("anthropic-ratelimit-unified-5h-utilization"), headers.Get("anthropic-ratelimit-unified-5h-reset"), SessionWindowSeconds, now)
	provider.Weekly = claudeWindow("7d", headers.Get("anthropic-ratelimit-unified-7d-utilization"), headers.Get("anthropic-ratelimit-unified-7d-reset"), WeeklyWindowSeconds, now)
	provider.Minute = claudeMinuteWindow(headers, now)
	if provider.Session == nil && provider.Weekly == nil && provider.Minute == nil {
		return provider
	}
	markExact(&provider, now)
	provider.Plan = "subscription"
	provider.Representative = claudeRepresentativeClaim(headers)
	scoreProvider(&provider)
	return provider
}

func claudeRateLimitedReading(headers http.Header, now time.Time) claudeReading {
	provider := claudeUsageFromHeaders(headers, now)
	reset, ok := claudeEarliestReset(headers, now)
	if !ok {
		reset = now.Add(5 * time.Minute)
	}
	if provider.Available {
		provider.Reason = fmt.Sprintf("Claude rate-limit hit; retry after %s", reset.Format(time.RFC3339))
	} else {
		provider.Reason = fmt.Sprintf("Claude rate-limit hit; retry after %s", reset.Format(time.RFC3339))
	}
	return claudeReading{usage: provider, deferUntil: reset}
}

func parseClaudeResetTime(value string) (time.Time, bool) {
	if seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && seconds > 0 {
		if seconds > 1e12 {
			return time.UnixMilli(seconds).UTC(), true
		}
		return time.Unix(seconds, 0).UTC(), true
	}
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	return parsed.UTC(), err == nil
}

func claudeRepresentativeClaim(headers http.Header) string {
	switch headers.Get("anthropic-ratelimit-unified-representative-claim") {
	case "five_hour":
		return "5h"
	case "seven_day":
		return "7d"
	}
	return ""
}

func claudeWindow(label, utilization, reset string, seconds float64, now time.Time) *Window {
	fraction, err := strconv.ParseFloat(utilization, 64)
	if err != nil {
		return nil
	}
	if fraction > 1 {
		fraction /= 100
	}
	window := &Window{Label: label, WindowSeconds: seconds, UsedPct: clampPct(fraction * 100)}
	if resetTime, ok := parseClaudeResetTime(reset); ok {
		window.ResetsAt = &resetTime
		window.ElapsedPct = elapsedPct(resetTime, seconds, now)
	}
	return window
}

type claudeDimension struct{ label, limit, remaining, reset string }

var claudeDimensions = []claudeDimension{
	{"requests", "anthropic-ratelimit-requests-limit", "anthropic-ratelimit-requests-remaining", "anthropic-ratelimit-requests-reset"},
	{"input-tokens", "anthropic-ratelimit-input-tokens-limit", "anthropic-ratelimit-input-tokens-remaining", "anthropic-ratelimit-input-tokens-reset"},
	{"output-tokens", "anthropic-ratelimit-output-tokens-limit", "anthropic-ratelimit-output-tokens-remaining", "anthropic-ratelimit-output-tokens-reset"},
	{"tokens", "anthropic-ratelimit-tokens-limit", "anthropic-ratelimit-tokens-remaining", "anthropic-ratelimit-tokens-reset"},
}

func claudeMinuteWindow(headers http.Header, now time.Time) *Window {
	var hottest *Window
	for _, dimension := range claudeDimensions {
		limit, limitError := strconv.ParseFloat(headers.Get(dimension.limit), 64)
		remaining, remainingError := strconv.ParseFloat(headers.Get(dimension.remaining), 64)
		if limitError != nil || remainingError != nil || limit <= 0 {
			continue
		}
		used := clampPct((limit - remaining) / limit * 100)
		if hottest != nil && used <= hottest.UsedPct {
			continue
		}
		reset, ok := parseClaudeResetTime(headers.Get(dimension.reset))
		if !ok {
			reset = now.Add(time.Minute)
		}
		hottest = &Window{Label: "1m", WindowSeconds: MinuteWindowSeconds, UsedPct: used, ElapsedPct: elapsedPct(reset, MinuteWindowSeconds, now), ResetsAt: &reset}
	}
	return hottest
}

func claudeEarliestReset(headers http.Header, now time.Time) (time.Time, bool) {
	var earliest time.Time
	for _, name := range []string{"anthropic-ratelimit-unified-reset", "anthropic-ratelimit-requests-reset", "anthropic-ratelimit-input-tokens-reset", "anthropic-ratelimit-output-tokens-reset", "anthropic-ratelimit-tokens-reset"} {
		value, ok := parseClaudeResetTime(headers.Get(name))
		if ok && (earliest.IsZero() || value.Before(earliest)) {
			earliest = value
		}
	}
	if seconds, err := strconv.Atoi(headers.Get("retry-after")); err == nil {
		value := now.Add(time.Duration(seconds) * time.Second)
		if earliest.IsZero() || value.Before(earliest) {
			earliest = value
		}
	}
	return earliest, !earliest.IsZero()
}

type claudeDesktopFile struct {
	Samples []claudeDesktopSample `json:"samples"`
}
type claudeDesktopSample struct {
	Timestamp    int64  `json:"t"`
	Organization string `json:"org"`
	Usage        struct {
		FiveHour float64 `json:"fh"`
		SevenDay float64 `json:"sd"`
	} `json:"u"`
}

type claudeDesktopTimedSample struct {
	sample    claudeDesktopSample
	sampledAt time.Time
}

func claudeFallback(now time.Time, path, cause string) claudeReading {
	provider, ok := claudeDesktopReading(now, path, cause)
	if ok {
		return claudeReading{usage: provider, deferUntil: now.Add(2 * time.Minute)}
	}
	return claudeReading{usage: unavailable("claude", "Claude", cause)}
}

func claudeDesktopReading(now time.Time, path, cause string) (ProviderUsage, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ProviderUsage{}, false
	}
	var file claudeDesktopFile
	if json.Unmarshal(raw, &file) != nil {
		return ProviderUsage{}, false
	}
	latest, age, ok := latestClaudeDesktopSample(file.Samples, now)
	if !ok {
		return ProviderUsage{}, false
	}
	history := claudeDesktopOrganizationHistory(file.Samples, latest.Organization, now)
	sessionStart, hasSessionStart := claudeDesktopWindowStart(history, func(sample claudeDesktopSample) float64 { return sample.Usage.FiveHour })
	weeklyStart, hasWeeklyStart := claudeDesktopWindowStart(history, func(sample claudeDesktopSample) float64 { return sample.Usage.SevenDay })
	provider := unavailable("claude", "Claude", "")
	markExact(&provider, now.Add(-age))
	provider.Plan = "subscription"
	provider.Source = "claude_desktop_plan_usage"
	provider.Session = claudeDesktopWindow("5h", SessionWindowSeconds, latest.Usage.FiveHour, sessionStart, hasSessionStart, now)
	provider.Weekly = claudeDesktopWindow("7d", WeeklyWindowSeconds, latest.Usage.SevenDay, weeklyStart, hasWeeklyStart, now)
	if provider.Weekly.UsedPct >= provider.Session.UsedPct {
		provider.Representative = "7d"
	} else {
		provider.Representative = "5h"
	}
	provider.Reason = fmt.Sprintf("Claude Desktop fallback (%s; sample age %s)", cause, age.Round(time.Second))
	scoreProvider(&provider)
	return provider, true
}

func latestClaudeDesktopSample(samples []claudeDesktopSample, now time.Time) (claudeDesktopSample, time.Duration, bool) {
	var latest claudeDesktopSample
	for _, sample := range samples {
		if sample.Timestamp > latest.Timestamp {
			latest = sample
		}
	}
	if latest.Timestamp <= 0 {
		return claudeDesktopSample{}, 0, false
	}
	sampledAt := time.UnixMilli(latest.Timestamp).UTC()
	if sampledAt.After(now) {
		sampledAt = now
	}
	age := now.Sub(sampledAt)
	if age > claudeDesktopPlanUsageMaxAge {
		return claudeDesktopSample{}, 0, false
	}
	return latest, age, true
}

func claudeDesktopOrganizationHistory(samples []claudeDesktopSample, organization string, now time.Time) []claudeDesktopTimedSample {
	history := make([]claudeDesktopTimedSample, 0, len(samples))
	for _, sample := range samples {
		if sample.Organization != organization {
			continue
		}
		if sample.Timestamp <= 0 {
			return nil
		}
		sampledAt := time.UnixMilli(sample.Timestamp).UTC()
		if sampledAt.After(now) || (len(history) > 0 && !sampledAt.After(history[len(history)-1].sampledAt)) {
			return nil
		}
		history = append(history, claudeDesktopTimedSample{sample: sample, sampledAt: sampledAt})
	}
	return history
}

func claudeDesktopWindowStart(history []claudeDesktopTimedSample, utilization func(claudeDesktopSample) float64) (time.Time, bool) {
	var start time.Time
	for index := 1; index < len(history); index++ {
		prior := utilization(history[index-1].sample)
		current := utilization(history[index].sample)
		if prior > claudeDesktopResetPriorFloor && current <= claudeDesktopResetCurrentCeil {
			start = history[index].sampledAt
		}
	}
	return start, !start.IsZero()
}

func claudeDesktopWindow(label string, seconds, used float64, start time.Time, hasStart bool, now time.Time) *Window {
	window := &Window{Label: label, WindowSeconds: seconds, UsedPct: clampPct(used)}
	if !hasStart {
		return window
	}
	reset := start.Add(time.Duration(int64(seconds)) * time.Second)
	if !reset.After(now) {
		return window
	}
	reset = reset.UTC()
	window.ResetsAt = &reset
	window.ElapsedPct = elapsedPct(reset, seconds, now)
	return window
}

func isTransientClaudeUsageFailure(reason string) bool {
	lower := strings.ToLower(reason)
	return strings.Contains(lower, "deferred") || strings.Contains(lower, "rate-limit") || strings.Contains(lower, "429") || strings.Contains(lower, "desktop fallback") || strings.Contains(lower, "request failed")
}
