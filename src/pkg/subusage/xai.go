package subusage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	xaiCreditsUrl = "https://cli-chat-proxy.grok.com/v1/billing?format=credits"
	xaiChatUrl    = "https://api.x.ai/v1/chat/completions"
	xaiTokenUrl   = "https://auth.x.ai/oauth2/token"
)

type xaiCreditUsage struct {
	usedPct, windowSeconds float64
	resetsAt               *time.Time
}

func xaiProvider(context context.Context, now time.Time, settings settings) ProviderUsage {
	provider := unavailable("xai", "Grok", "")
	credential, plan, err := xaiCredential(context, settings)
	if err != nil {
		provider.Reason = err.Error()
		return provider
	}
	usage, err := xaiFetchCreditUsage(context, settings.httpClient, credential.AccessToken)
	if err == nil {
		markExact(&provider, now)
		provider.Source = "xai_credit_usage"
		provider.Plan = plan
		provider.Weekly = xaiCreditWindow(usage, now)
		scoreProvider(&provider)
		return provider
	}
	limits, fallbackError := xaiFetchRateLimits(context, settings.httpClient, credential.AccessToken)
	if fallbackError != nil {
		provider.Reason = fmt.Sprintf("credit usage: %s; subscription rate-limits: %s", err, fallbackError)
		return provider
	}
	markExact(&provider, now)
	provider.Plan = plan
	provider.Session = xaiRateWindow("requests", limits.requestLimit, limits.requestRemaining)
	provider.Weekly = xaiRateWindow("tokens", limits.tokenLimit, limits.tokenRemaining)
	scoreProvider(&provider)
	return provider
}

type xaiRateLimits struct{ tokenLimit, tokenRemaining, requestLimit, requestRemaining float64 }

func xaiFetchRateLimits(context context.Context, client *http.Client, token string) (xaiRateLimits, error) {
	payload, err := json.Marshal(map[string]any{"model": "grok-4-1-fast-non-reasoning", "messages": []map[string]string{{"role": "user", "content": fmt.Sprintf("subusage-probe-%d", time.Now().UnixNano())}}, "max_tokens": 1, "stream": false})
	if err != nil {
		return xaiRateLimits{}, fmt.Errorf("encode xAI rate-limit request: %w", err)
	}
	request, err := http.NewRequest(http.MethodPost, xaiChatUrl, bytes.NewReader(payload))
	if err != nil {
		return xaiRateLimits{}, fmt.Errorf("build xAI rate-limit request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	_, headers, status, err := performRequest(context, client, request)
	if err != nil {
		return xaiRateLimits{}, err
	}
	if status != http.StatusOK {
		return xaiRateLimits{}, fmt.Errorf("xAI chat probe status %d", status)
	}
	return parseXaiRateLimits(headers)
}

func parseXaiRateLimits(headers http.Header) (xaiRateLimits, error) {
	values := []*float64{}
	limits := xaiRateLimits{}
	values = append(values, &limits.tokenLimit, &limits.tokenRemaining, &limits.requestLimit, &limits.requestRemaining)
	names := []string{"x-ratelimit-limit-tokens", "x-ratelimit-remaining-tokens", "x-ratelimit-limit-requests", "x-ratelimit-remaining-requests"}
	for index, name := range names {
		value, err := strconv.ParseFloat(headers.Get(name), 64)
		if err != nil {
			return xaiRateLimits{}, fmt.Errorf("xAI chat probe missing %s", name)
		}
		*values[index] = value
	}
	return limits, nil
}

func xaiRateWindow(label string, limit, remaining float64) *Window {
	used := 0.0
	if limit > 0 {
		used = clampPct((limit - remaining) / limit * 100)
	}
	return &Window{Label: label, WindowSeconds: MinuteWindowSeconds, UsedPct: used}
}

func xaiCredential(context context.Context, settings settings) (Credential, string, error) {
	if settings.credentials != nil {
		credential, err := settings.credentials.Credential(context, "xai")
		if err == nil && strings.TrimSpace(credential.AccessToken) != "" {
			credential, err = maybeRefreshXai(context, settings, credential)
			if err != nil {
				return Credential{}, "", err
			}
			return credential, xaiPlan(credential.AccessToken), nil
		}
	}
	raw, err := os.ReadFile(settings.paths.XaiCredentials)
	if err != nil {
		return Credential{}, "", fmt.Errorf("xAI credentials missing")
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return Credential{}, "", fmt.Errorf("parse xAI credentials")
	}
	for _, encoded := range entries {
		var fields map[string]json.RawMessage
		if json.Unmarshal(encoded, &fields) != nil {
			continue
		}
		var token, refreshToken, clientId, expiryText string
		_ = json.Unmarshal(fields["key"], &token)
		_ = json.Unmarshal(fields["refresh_token"], &refreshToken)
		_ = json.Unmarshal(fields["oidc_client_id"], &clientId)
		if clientId == "" {
			_ = json.Unmarshal(fields["client_id"], &clientId)
		}
		_ = json.Unmarshal(fields["expires_at"], &expiryText)
		if token != "" {
			credential := Credential{AccessToken: token, RefreshToken: refreshToken, ClientId: clientId}
			if expiry, parseError := time.Parse(time.RFC3339, expiryText); parseError == nil {
				credential.ExpiresAt = expiry
			}
			credential, err = maybeRefreshXai(context, settings, credential)
			if err != nil {
				return Credential{}, "", err
			}
			return credential, xaiPlan(credential.AccessToken), nil
		}
	}
	return Credential{}, "", fmt.Errorf("xAI credentials have no access token")
}

func maybeRefreshXai(context context.Context, settings settings, credential Credential) (Credential, error) {
	if credential.ExpiresAt.IsZero() || credential.ExpiresAt.After(settings.now().Add(5*time.Minute)) {
		return credential, nil
	}
	if !settings.allowWrites {
		return credential, nil
	}
	if credential.RefreshToken == "" || credential.ClientId == "" {
		return Credential{}, fmt.Errorf("xAI credential refresh requires refresh token and client id")
	}
	values := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {credential.RefreshToken}, "client_id": {credential.ClientId}}
	return refreshForm(context, settings, "xai", xaiTokenUrl, credential, values)
}

func xaiPlan(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return "subscription"
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "subscription"
	}
	var claims struct {
		Tier int64 `json:"tier"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Tier == 0 {
		return "subscription"
	}
	return fmt.Sprintf("tier-%d", claims.Tier)
}

func xaiFetchCreditUsage(context context.Context, client *http.Client, token string) (xaiCreditUsage, error) {
	request, err := http.NewRequest(http.MethodGet, xaiCreditsUrl, nil)
	if err != nil {
		return xaiCreditUsage{}, fmt.Errorf("build xAI usage request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("x-grok-client-version", "0.2.101")
	request.Header.Set("x-grok-client-mode", "grok-shell")
	body, _, status, err := performRequest(context, client, request)
	if err != nil {
		return xaiCreditUsage{}, fmt.Errorf("xAI credit usage: %w", err)
	}
	if status != http.StatusOK {
		return xaiCreditUsage{}, fmt.Errorf("xAI credit usage status %d", status)
	}
	return xaiParseCreditUsage(body)
}

func xaiParseCreditUsage(body []byte) (xaiCreditUsage, error) {
	var parsed struct {
		Config struct {
			CurrentPeriod      *struct{ Start, End *time.Time } `json:"currentPeriod"`
			CreditUsagePercent *float64                         `json:"creditUsagePercent"`
		} `json:"config"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return xaiCreditUsage{}, fmt.Errorf("parse xAI credit usage: %w", err)
	}
	if parsed.Config.CreditUsagePercent == nil {
		return xaiCreditUsage{}, fmt.Errorf("xAI credit usage missing creditUsagePercent")
	}
	usage := xaiCreditUsage{usedPct: clampPct(*parsed.Config.CreditUsagePercent), windowSeconds: WeeklyWindowSeconds}
	period := parsed.Config.CurrentPeriod
	if period != nil && period.Start != nil && period.End != nil && period.End.After(*period.Start) {
		usage.windowSeconds = period.End.Sub(*period.Start).Seconds()
		end := period.End.UTC()
		usage.resetsAt = &end
	}
	return usage, nil
}

func xaiCreditWindow(usage xaiCreditUsage, now time.Time) *Window {
	window := &Window{Label: "7d", WindowSeconds: usage.windowSeconds, UsedPct: usage.usedPct}
	if usage.resetsAt != nil {
		window.ResetsAt = usage.resetsAt
		window.ElapsedPct = elapsedPct(*usage.resetsAt, usage.windowSeconds, now)
	}
	return window
}
