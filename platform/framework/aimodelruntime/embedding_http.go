package aimodelruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/logging"
)

const maxProviderBody = 4 << 20
const maxProviderDebugBody = 64 << 10

type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

func endpoint(base, path string) string { return strings.TrimRight(base, "/") + path }
func postJSON(ctx context.Context, client HTTPClient, url string, headers map[string]string, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyTransportError(ctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody))
		debugProviderBody(ctx, "model provider error body", resp.StatusCode, resp.Header.Get("Content-Type"), body)
		return nil, classifyHTTPStatus(resp.StatusCode)
	}
	return resp, nil
}
func decodeBody(resp *http.Response, target any) error {
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody))
	if err != nil {
		return &RuntimeError{Category: ErrorProviderUnavailable, Message: "cannot read provider response", Retryable: false, Cause: err}
	}
	debugProviderBody(resp.Request.Context(), "model provider response body", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	if err := json.Unmarshal(body, target); err != nil {
		return &RuntimeError{Category: ErrorProviderUnavailable, Message: "invalid provider response", Retryable: false, Cause: err}
	}
	return nil
}

func debugProviderBody(ctx context.Context, message string, status int, contentType string, body []byte) {
	if !providerRawDebugEnabled() {
		return
	}
	truncated := len(body) > maxProviderDebugBody
	if truncated {
		body = body[:maxProviderDebugBody]
	}
	logging.Debug(ctx, message, "status", status, "content_type", contentType, "truncated", truncated, "provider_body", string(body))
}

func providerRawDebugEnabled() bool {
	value := strings.TrimSpace(os.Getenv("AINP_AI_PROVIDER_DEBUG_RAW"))
	return value == "1" || strings.EqualFold(value, "true")
}
func classifyTransportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return &RuntimeError{Category: ErrorTimeout, Message: "model request timed out", Retryable: true, Cause: err}
		}
		return &RuntimeError{Category: ErrorCancelled, Message: "model request cancelled", Retryable: false, Cause: err}
	}
	return &RuntimeError{Category: ErrorProviderUnavailable, Message: "model provider unavailable", Retryable: true, Cause: err}
}
func classifyHTTPStatus(status int) error {
	e := &RuntimeError{Category: ErrorProviderUnavailable, Message: fmt.Sprintf("model provider returned status %d", status), Retryable: status >= 500}
	switch status {
	case 400:
		e.Category = ErrorInvalidRequest
		e.Retryable = false
	case 401:
		e.Category = ErrorAuthenticationFailed
		e.Retryable = false
	case 403:
		e.Category = ErrorPermissionDenied
		e.Retryable = false
	case 404:
		e.Category = ErrorModelNotFound
		e.Retryable = false
	case 408:
		e.Category = ErrorTimeout
		e.Retryable = true
	case 413:
		e.Category = ErrorContextLength
		e.Retryable = false
	case 429:
		e.Category = ErrorRateLimited
		e.Retryable = true
	}
	return e
}
func int64ptr(v int64) *int64 { return &v }
