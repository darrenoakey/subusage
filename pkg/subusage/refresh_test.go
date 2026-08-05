package subusage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

type recordingCredentialWriter struct {
	writes     int
	credential Credential
}

func (writer *recordingCredentialWriter) WriteCredential(_ context.Context, _ string, credential Credential) error {
	writer.writes++
	writer.credential = credential
	return nil
}

func TestRefreshFormRequiresExplicitWriteOptIn(t *testing.T) {
	writer := &recordingCredentialWriter{}
	settings := settings{httpClient: http.DefaultClient, writer: writer}
	_, err := refreshForm(context.Background(), settings, "provider", "http://127.0.0.1", Credential{RefreshToken: "secret"}, url.Values{})
	if err == nil || writer.writes != 0 {
		t.Fatalf("error = %v, writes = %d", err, writer.writes)
	}
}

func TestRefreshFormPersistsOnlySuccessfulRealResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"access_token":"new","refresh_token":"rotated","expires_in":3600}`))
	}))
	t.Cleanup(server.Close)
	writer := &recordingCredentialWriter{}
	settings := settings{httpClient: server.Client(), writer: writer, allowWrites: true, now: func() time.Time { return time.Unix(1000, 0) }}
	credential, err := refreshForm(context.Background(), settings, "provider", server.URL, Credential{RefreshToken: "old"}, url.Values{"refresh_token": {"old"}})
	if err != nil {
		t.Fatal(err)
	}
	if writer.writes != 1 || credential.AccessToken != "new" || writer.credential.RefreshToken != "rotated" {
		t.Fatalf("writes = %d, credential = %+v", writer.writes, credential)
	}
}
