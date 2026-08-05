package subusage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type refreshResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

func refreshJson(context context.Context, settings settings, provider, endpoint string, credential Credential, payload map[string]string) (Credential, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Credential{}, fmt.Errorf("encode %s refresh request: %w", provider, err)
	}
	request, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return Credential{}, fmt.Errorf("build %s refresh request: %w", provider, err)
	}
	request.Header.Set("Content-Type", "application/json")
	return performRefresh(context, settings, provider, credential, request)
}

func refreshForm(context context.Context, settings settings, provider, endpoint string, credential Credential, values url.Values) (Credential, error) {
	request, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return Credential{}, fmt.Errorf("build %s refresh request: %w", provider, err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return performRefresh(context, settings, provider, credential, request)
}

func performRefresh(context context.Context, settings settings, provider string, credential Credential, request *http.Request) (Credential, error) {
	if !settings.allowWrites || settings.writer == nil {
		return Credential{}, fmt.Errorf("%s credential refresh requires AllowCredentialWrites and CredentialWriter", provider)
	}
	body, _, status, err := performRequest(context, settings.httpClient, request)
	if err != nil {
		return Credential{}, fmt.Errorf("%s credential refresh: %w", provider, err)
	}
	if status != http.StatusOK {
		return Credential{}, fmt.Errorf("%s credential refresh status %d", provider, status)
	}
	var response refreshResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return Credential{}, fmt.Errorf("parse %s credential refresh response: %w", provider, err)
	}
	if strings.TrimSpace(response.AccessToken) == "" {
		return Credential{}, fmt.Errorf("%s credential refresh response missing access token", provider)
	}
	credential.AccessToken = strings.TrimSpace(response.AccessToken)
	if response.RefreshToken != "" {
		credential.RefreshToken = response.RefreshToken
	}
	if response.ExpiresIn > 0 {
		credential.ExpiresAt = settings.now().Add(time.Duration(response.ExpiresIn) * time.Second).UTC()
	}
	if err := settings.writer.WriteCredential(context, provider, credential); err != nil {
		return Credential{}, fmt.Errorf("persist %s refreshed credential failed", provider)
	}
	return credential, nil
}
