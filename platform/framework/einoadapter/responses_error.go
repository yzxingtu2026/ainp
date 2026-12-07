package einoadapter

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

type responsesFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var responsesCodePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
var responsesRangePattern = regexp.MustCompile(`(?i)range of ([a-z][a-z0-9_]{0,63}) should be \[([0-9]{1,12}),\s*([0-9]{1,12})\]`)

// Only allow a numeric parameter range from provider text into durable diagnostics.
// The original message remains solely in the in-process cause; arbitrary provider
// text may contain credentials, request bodies or stack traces.
func responsesSafeMessage(message string) string {
	match := responsesRangePattern.FindStringSubmatch(message)
	if len(match) == 0 {
		return ""
	}
	return fmt.Sprintf("%s range [%s, %s]", match[1], match[2], match[3])
}

func responsesRuntimeError(status int, failure responsesFailure) *aimodelruntime.RuntimeError {
	code := strings.TrimSpace(failure.Code)
	if !responsesCodePattern.MatchString(code) {
		code = ""
	}
	category, retryable := classifyResponsesFailure(status, code)
	// Bailian rejects models without Responses agent capabilities (e.g. glm-5);
	// the intent is a model/protocol mismatch, not a retryable provider fault.
	if strings.Contains(strings.ToLower(failure.Message), "agent capabilities are not enabled") {
		category, retryable = aimodelruntime.ErrorModelProtocolUnsupported, false
	}
	summary := "Responses API failed"
	if status != 0 {
		summary = fmt.Sprintf("Responses API HTTP %d", status)
	}
	if code != "" {
		summary += " (" + code + ")"
	}
	if detail := responsesSafeMessage(failure.Message); detail != "" {
		summary += ": " + detail
	}
	if len(summary) > 200 {
		summary = summary[:200]
	}
	var cause error
	if failure.Message != "" {
		cause = errors.New(failure.Message)
	}
	return &aimodelruntime.RuntimeError{Category: category, Message: summary, Retryable: retryable, ProviderCode: code, Cause: cause}
}

// Provider-specific strings are confined to the Responses adapter boundary.
func classifyResponsesFailure(status int, code string) (aimodelruntime.ErrorCategory, bool) {
	switch status {
	case httpStatusUnauthorized:
		return aimodelruntime.ErrorAuthenticationFailed, false
	case httpStatusForbidden:
		return aimodelruntime.ErrorPermissionDenied, false
	case httpStatusTooManyRequests:
		return aimodelruntime.ErrorRateLimited, true
	}
	if status >= 500 {
		return aimodelruntime.ErrorProviderUnavailable, true
	}
	switch strings.ToLower(code) {
	case "authentication_error", "invalid_api_key", "unauthorized", "authenticationfailed":
		return aimodelruntime.ErrorAuthenticationFailed, false
	case "permission_denied", "forbidden":
		return aimodelruntime.ErrorPermissionDenied, false
	case "rate_limit_exceeded", "rate_limit_error", "ratelimit", "too_many_requests":
		return aimodelruntime.ErrorRateLimited, true
	case "invalidparameter", "invalid_parameter", "invalid_request_error", "invalidrequest", "badrequest", "validation_error":
		return aimodelruntime.ErrorInvalidRequest, false
	case "server_error", "internal_error", "service_unavailable", "internalerror":
		return aimodelruntime.ErrorProviderUnavailable, true
	}
	if status >= 400 && status < 500 {
		return aimodelruntime.ErrorInvalidRequest, false
	}
	return aimodelruntime.ErrorProviderUnavailable, true
}

const (
	httpStatusUnauthorized    = 401
	httpStatusForbidden       = 403
	httpStatusTooManyRequests = 429
)
