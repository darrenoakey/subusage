package subusage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPerformRequestReturnsRealResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Test", "yes")
		_, _ = writer.Write([]byte("ok"))
	}))
	t.Cleanup(server.Close)
	request, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, headers, status, err := performRequest(context.Background(), server.Client(), request)
	if err != nil || status != http.StatusOK || string(body) != "ok" || headers.Get("X-Test") != "yes" {
		t.Fatalf("response = %q %d %q, error %v", body, status, headers.Get("X-Test"), err)
	}
}
