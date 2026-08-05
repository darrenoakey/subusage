package subusage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Z.AI (GLM) reports usage as TOKENS_LIMIT limits keyed by unit/number. unit=3
// is the 5-hour session window; unit=6 is the weekly window. TIME_LIMIT (unit=5)
// is the unrelated web-tool quota and is ignored. The API key is supplied by
// Config.Credentials, never an environment variable.
const (
	zaiQuotaURL = "https://api.z.ai/api/monitor/usage/quota/limit"
	zaiUnitHour = 3
	zaiUnitWeek = 6
)

type zaiLimit struct {
	Type          string  `json:"type"`
	Unit          int     `json:"unit"`
	Number        int     `json:"number"`
	Percentage    float64 `json:"percentage"`
	NextResetTime int64   `json:"nextResetTime"`
}

type zaiResponse struct {
	Success bool   `json:"success"`
	Msg     string `json:"msg"`
	Data    struct {
		Level  string     `json:"level"`
		Limits []zaiLimit `json:"limits"`
	} `json:"data"`
}

func zaiProvider(context context.Context, now time.Time, settings settings) ProviderUsage {
	p := unavailable("zai", "GLM-5", "")
	if settings.credentials == nil {
		p.Reason = "Z.AI credentials missing"
		return p
	}
	credential, err := settings.credentials.Credential(context, "zai")
	if err != nil || credential.AccessToken == "" {
		p.Reason = "Z.AI credentials missing"
		return p
	}
	res, err := zaiFetch(context, settings.httpClient, credential.AccessToken)
	if err != nil {
		p.Reason = err.Error()
		return p
	}
	markExact(&p, now)
	p.Plan = res.Data.Level
	p.Session, p.Weekly = mapZaiLimits(res.Data.Limits, now)
	scoreProvider(&p)
	return p
}

func zaiFetch(context context.Context, client *http.Client, token string) (zaiResponse, error) {
	request, err := http.NewRequest(http.MethodGet, zaiQuotaURL, nil)
	if err != nil {
		return zaiResponse{}, fmt.Errorf("build zai quota request: %w", err)
	}
	request.Header.Set("Authorization", token)
	request.Header.Set("Accept-Language", "en-US,en")
	request.Header.Set("Content-Type", "application/json")
	body, _, status, err := performRequest(context, client, request)
	if err != nil {
		return zaiResponse{}, fmt.Errorf("zai quota: %w", err)
	}
	if status != http.StatusOK {
		return zaiResponse{}, fmt.Errorf("zai quota status %d", status)
	}
	var parsed zaiResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return zaiResponse{}, fmt.Errorf("parse zai quota: %w", err)
	}
	if !parsed.Success {
		return zaiResponse{}, fmt.Errorf("zai quota failed: %s", parsed.Msg)
	}
	return parsed, nil
}

func mapZaiLimits(limits []zaiLimit, now time.Time) (session, weekly *Window) {
	for i := range limits {
		l := limits[i]
		if l.Type != "TOKENS_LIMIT" {
			continue
		}
		switch l.Unit {
		case zaiUnitHour:
			if w := zaiWindow(zaiWindowLabel(l.Unit, l.Number), l, float64(l.Number)*3600, now); w != nil {
				session = w
			}
		case zaiUnitWeek:
			if w := zaiWindow(zaiWindowLabel(l.Unit, l.Number), l, float64(l.Number)*WeeklyWindowSeconds, now); w != nil {
				weekly = w
			}
		}
	}
	return session, weekly
}

func zaiWindowLabel(unit, number int) string {
	switch unit {
	case zaiUnitHour:
		return fmt.Sprintf("%dh", number)
	case zaiUnitWeek:
		return fmt.Sprintf("%dd", number*7)
	default:
		return fmt.Sprintf("%d", number)
	}
}

func zaiWindow(label string, l zaiLimit, windowSeconds float64, now time.Time) *Window {
	if l.NextResetTime <= 0 {
		return nil
	}
	t := time.UnixMilli(l.NextResetTime).UTC()
	return &Window{
		Label:         label,
		WindowSeconds: windowSeconds,
		UsedPct:       clampPct(l.Percentage),
		ElapsedPct:    elapsedPct(t, windowSeconds, now),
		ResetsAt:      &t,
	}
}
