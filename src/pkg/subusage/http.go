package subusage

import (
	"context"
	"fmt"
	"io"
	"net/http"
)

const maxProviderResponseBytes = 1 << 20

func performRequest(context context.Context, client *http.Client, request *http.Request) ([]byte, http.Header, int, error) {
	response, err := client.Do(request.WithContext(context))
	if err != nil {
		return nil, nil, 0, fmt.Errorf("provider request failed: %w", err)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxProviderResponseBytes+1))
	closeError := response.Body.Close()
	if err != nil {
		return nil, nil, response.StatusCode, fmt.Errorf("read provider response: %w", err)
	}
	if closeError != nil {
		return nil, nil, response.StatusCode, fmt.Errorf("close provider response: %w", closeError)
	}
	if len(body) > maxProviderResponseBytes {
		return nil, nil, response.StatusCode, fmt.Errorf("provider response exceeds %d bytes", maxProviderResponseBytes)
	}
	return body, response.Header.Clone(), response.StatusCode, nil
}
