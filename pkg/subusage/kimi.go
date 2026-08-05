package subusage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Kimi (Moonshot "Kimi For Coding") subscription usage. Auth is the Kimi Work
// desktop API key persisted by the daimon share dir; the public usages endpoint
// returns a weekly quota plus a short window — the same two-window shape as the
// Claude/GLM feeds. No environment-variable fallback is used.
const kimiUsagesURL = "https://api.kimi.com/coding/v1/usages"

type kimiQuota struct {
	Limit     string     `json:"limit"`
	Remaining string     `json:"remaining"`
	ResetTime *time.Time `json:"resetTime"`
}

type kimiWindowSpec struct {
	Duration float64 `json:"duration"`
	TimeUnit string  `json:"timeUnit"`
}

type kimiUsagesResponse struct {
	User struct {
		Membership struct {
			Level string `json:"level"`
		} `json:"membership"`
	} `json:"user"`
	Usage  *kimiQuota `json:"usage"`
	Limits []struct {
		Window *kimiWindowSpec `json:"window"`
		Detail *kimiQuota      `json:"detail"`
	} `json:"limits"`
}

func kimiProvider(context context.Context, now time.Time, settings settings) ProviderUsage {
	p := unavailable("kimi", "Kimi K3", "")
	key, err := kimiAPIKey(context, settings)
	if err != nil {
		p.Reason = err.Error()
		return p
	}
	parsed, err := kimiFetchUsages(context, settings.httpClient, key)
	if err != nil {
		p.Reason = err.Error()
		return p
	}
	markExact(&p, now)
	p.Plan = kimiPlanLabel(parsed.User.Membership.Level)
	if parsed.Usage != nil {
		p.Weekly = kimiQuotaWindow("7d", parsed.Usage, WeeklyWindowSeconds, now)
	}
	for _, l := range parsed.Limits {
		if l.Window == nil || l.Detail == nil {
			continue
		}
		seconds, ok := kimiWindowSeconds(l.Window)
		if !ok {
			continue
		}
		if w := kimiQuotaWindow(kimiWindowLabel(l.Window), l.Detail, seconds, now); w != nil {
			p.Session = w
			break
		}
	}
	scoreProvider(&p)
	return p
}

func kimiAPIKey(context context.Context, settings settings) (string, error) {
	if settings.credentials != nil {
		credential, err := settings.credentials.Credential(context, "kimi")
		if err == nil && strings.TrimSpace(credential.AccessToken) != "" {
			return strings.TrimSpace(credential.AccessToken), nil
		}
	}
	path := settings.paths.KimiCredentials
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	var parsed struct {
		APIKey string `json:"apiKey"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("parse %s: %w", path, err)
	}
	key := strings.TrimSpace(parsed.APIKey)
	if key == "" {
		return "", fmt.Errorf("%s has no apiKey", path)
	}
	return key, nil
}

func kimiFetchUsages(context context.Context, client *http.Client, token string) (kimiUsagesResponse, error) {
	request, err := http.NewRequest(http.MethodGet, kimiUsagesURL, nil)
	if err != nil {
		return kimiUsagesResponse{}, fmt.Errorf("build kimi usages request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	body, _, status, err := performRequest(context, client, request)
	if err != nil {
		return kimiUsagesResponse{}, fmt.Errorf("kimi usages: %w", err)
	}
	if status != http.StatusOK {
		return kimiUsagesResponse{}, fmt.Errorf("kimi usages status %d", status)
	}
	var parsed kimiUsagesResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return kimiUsagesResponse{}, fmt.Errorf("parse kimi usages: %w", err)
	}
	return parsed, nil
}

func kimiPlanLabel(level string) string {
	trimmed := strings.TrimSpace(level)
	return strings.ToLower(strings.TrimPrefix(trimmed, "LEVEL_"))
}

func kimiWindowSeconds(spec *kimiWindowSpec) (float64, bool) {
	if spec.Duration <= 0 {
		return 0, false
	}
	switch spec.TimeUnit {
	case "TIME_UNIT_MINUTE":
		return spec.Duration * 60, true
	case "TIME_UNIT_HOUR":
		return spec.Duration * 3600, true
	case "TIME_UNIT_DAY":
		return spec.Duration * 24 * 3600, true
	default:
		return 0, false
	}
}

func kimiWindowLabel(spec *kimiWindowSpec) string {
	switch spec.TimeUnit {
	case "TIME_UNIT_MINUTE":
		if spec.Duration >= 60 && int64(spec.Duration)%60 == 0 && spec.Duration == float64(int64(spec.Duration)) {
			return fmt.Sprintf("%gh", spec.Duration/60)
		}
		return fmt.Sprintf("%gm", spec.Duration)
	case "TIME_UNIT_HOUR":
		return fmt.Sprintf("%gh", spec.Duration)
	case "TIME_UNIT_DAY":
		return fmt.Sprintf("%gd", spec.Duration)
	default:
		return fmt.Sprintf("%g", spec.Duration)
	}
}

func kimiQuotaWindow(label string, quota *kimiQuota, windowSeconds float64, now time.Time) *Window {
	limit, err := strconv.ParseFloat(strings.TrimSpace(quota.Limit), 64)
	if err != nil || limit <= 0 {
		return nil
	}
	remaining, err := strconv.ParseFloat(strings.TrimSpace(quota.Remaining), 64)
	if err != nil {
		return nil
	}
	w := &Window{
		Label:         label,
		WindowSeconds: windowSeconds,
		UsedPct:       clampPct((limit - remaining) / limit * 100),
	}
	if quota.ResetTime != nil {
		t := quota.ResetTime.UTC()
		w.ResetsAt = &t
		w.ElapsedPct = elapsedPct(t, windowSeconds, now)
	}
	return w
}
