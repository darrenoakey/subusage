package subusage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	geminiQuotaUrl      = "https://cloudcode-pa.googleapis.com/v1internal:retrieveUserQuota"
	geminiLoadUrl       = "https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"
	geminiWindowSeconds = 24 * 60 * 60.0
	geminiTokenUrl      = "https://oauth2.googleapis.com/token"
)

type geminiBucket struct {
	RemainingFraction float64 `json:"remainingFraction"`
	ResetTime         string  `json:"resetTime"`
	ModelId           string  `json:"modelId"`
}

func geminiProvider(context context.Context, now time.Time, settings settings) ProviderUsage {
	provider := unavailable("gemini", "Gemini", "")
	credential, err := geminiCredential(context, settings)
	if err != nil {
		provider.Reason = err.Error()
		return provider
	}
	project, plan := geminiLoadCodeAssist(context, settings.httpClient, credential.AccessToken)
	buckets, err := geminiFetchQuota(context, settings.httpClient, credential.AccessToken, project)
	if err != nil {
		provider.Reason = err.Error()
		return provider
	}
	window := geminiWindow(buckets, now)
	if window == nil {
		provider.Reason = "no Gemini quota buckets returned"
		return provider
	}
	markExact(&provider, now)
	if plan == "" {
		plan = "Gemini"
	}
	provider.Plan = plan
	provider.Session = window
	scoreProvider(&provider)
	return provider
}

func geminiCredential(context context.Context, settings settings) (Credential, error) {
	if settings.credentials != nil {
		credential, err := settings.credentials.Credential(context, "gemini")
		if err == nil && credential.AccessToken != "" {
			return maybeRefreshGemini(context, settings, credential)
		}
	}
	raw, err := os.ReadFile(settings.paths.GeminiCredentials)
	if err != nil {
		return Credential{}, fmt.Errorf("gemini credentials missing")
	}
	var credential struct {
		AccessToken  string  `json:"access_token"`
		RefreshToken string  `json:"refresh_token"`
		Expiry       float64 `json:"expiry_date"`
	}
	if json.Unmarshal(raw, &credential) != nil {
		return Credential{}, fmt.Errorf("parse Gemini credentials")
	}
	if strings.TrimSpace(credential.AccessToken) == "" {
		return Credential{}, fmt.Errorf("gemini credentials have no access token")
	}
	return maybeRefreshGemini(context, settings, Credential{AccessToken: credential.AccessToken, RefreshToken: credential.RefreshToken, ExpiresAt: time.UnixMilli(int64(credential.Expiry)).UTC()})
}

func maybeRefreshGemini(context context.Context, settings settings, credential Credential) (Credential, error) {
	if credential.ExpiresAt.IsZero() || credential.ExpiresAt.After(settings.now().Add(5*time.Minute)) {
		return credential, nil
	}
	if !settings.allowWrites {
		return credential, nil
	}
	if credential.RefreshToken == "" || credential.ClientId == "" || credential.ClientSecret == "" {
		return Credential{}, fmt.Errorf("gemini credential refresh requires refresh token, client id, and client secret")
	}
	values := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {credential.RefreshToken}, "client_id": {credential.ClientId}, "client_secret": {credential.ClientSecret}}
	return refreshForm(context, settings, "gemini", geminiTokenUrl, credential, values)
}

func geminiLoadCodeAssist(context context.Context, client *http.Client, token string) (string, string) {
	request, err := http.NewRequest(http.MethodPost, geminiLoadUrl, bytes.NewBufferString(`{"metadata":{"ideType":"GEMINI_CLI","pluginType":"GEMINI"}}`))
	if err != nil {
		return "", ""
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	body, _, status, err := performRequest(context, client, request)
	if err != nil || status != http.StatusOK {
		return "", ""
	}
	var parsed struct {
		CurrentTier *struct {
			Id string `json:"id"`
		} `json:"currentTier"`
		PaidTier *struct {
			Name string `json:"name"`
		} `json:"paidTier"`
		Project json.RawMessage `json:"cloudaicompanionProject"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return "", ""
	}
	plan := ""
	if parsed.PaidTier != nil {
		plan = parsed.PaidTier.Name
	} else if parsed.CurrentTier != nil {
		plan = parsed.CurrentTier.Id
	}
	return geminiProject(parsed.Project), plan
}

func geminiProject(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return strings.TrimSpace(value)
	}
	var object struct {
		Id        string `json:"id"`
		ProjectId string `json:"projectId"`
	}
	if json.Unmarshal(raw, &object) != nil {
		return ""
	}
	if object.ProjectId != "" {
		return object.ProjectId
	}
	return object.Id
}

func geminiFetchQuota(context context.Context, client *http.Client, token, project string) ([]geminiBucket, error) {
	payload, err := json.Marshal(map[string]string{"project": project})
	if err != nil {
		return nil, fmt.Errorf("encode Gemini quota request: %w", err)
	}
	request, err := http.NewRequest(http.MethodPost, geminiQuotaUrl, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build Gemini quota request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	body, _, status, err := performRequest(context, client, request)
	if err != nil {
		return nil, fmt.Errorf("gemini quota: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("gemini quota status %d", status)
	}
	var response struct {
		Buckets []geminiBucket `json:"buckets"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("parse Gemini quota: %w", err)
	}
	return response.Buckets, nil
}

func geminiWindow(buckets []geminiBucket, now time.Time) *Window {
	var selected *geminiBucket
	for index := range buckets {
		bucket := &buckets[index]
		if bucket.ModelId == "" || bucket.RemainingFraction < 0 {
			continue
		}
		if selected == nil || bucket.RemainingFraction < selected.RemainingFraction {
			selected = bucket
		}
	}
	if selected == nil {
		return nil
	}
	reset, ok := geminiParseResetTime(selected.ResetTime)
	if !ok {
		reset = now.Add(time.Duration(geminiWindowSeconds) * time.Second)
	}
	return &Window{Label: "24h", WindowSeconds: geminiWindowSeconds, UsedPct: clampPct((1 - selected.RemainingFraction) * 100), ElapsedPct: elapsedPct(reset, geminiWindowSeconds, now), ResetsAt: &reset}
}

func geminiParseResetTime(value string) (time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}
