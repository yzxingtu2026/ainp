package aimodelruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

// MediaFailure is the only projection of an upstream failure retained in
// workflow diagnostics. It never embeds RuntimeError, Cause or response text.
type MediaFailure struct {
	Category          ErrorCategory `json:"category"`
	Stage             string        `json:"stage"`
	HTTPStatus        int           `json:"http_status,omitempty"`
	ProviderCode      string        `json:"provider_code,omitempty"`
	Parameter         string        `json:"parameter,omitempty"`
	ProviderRequestID string        `json:"provider_request_id,omitempty"`
	TraceID           string        `json:"trace_id,omitempty"`
	Model             string        `json:"model,omitempty"`
	ReasonCode        string        `json:"reason_code"`
	Reason            string        `json:"reason"`
	Suggestion        string        `json:"suggestion"`
	Size              string        `json:"size,omitempty"`
	Recommended       string        `json:"recommended,omitempty"`
}

func (f *MediaFailure) Error() string {
	prefix := ""
	if f.Parameter != "" {
		prefix = f.Parameter + " "
	}
	if f.Size != "" {
		prefix += f.Size + " "
	}
	return strings.TrimSpace(prefix + f.Reason + " " + f.Suggestion + " " + f.Recommended)
}

var mediaAliasPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
var requestIDPattern = regexp.MustCompile(`^(?:[a-fA-F0-9-]{16,64}|[0-9]{14}[a-zA-Z0-9]{8,50}|(?:req|request|trace)[_-][a-fA-F0-9-]{4,64})$`)

func safeRequestID(id string) string {
	if requestIDPattern.MatchString(id) {
		return id
	}
	return ""
}

func safeParameter(name string) string {
	switch name {
	case "temperature", "top_p", "reasoning_effort", "max_output_tokens", "tools", "size", "width", "height", "aspect_ratio", "resolution", "ratio", "duration", "n", "output_format", "background", "watermark", "image", "references", "input_references", "generate_audio", "text", "voice", "language", "sample_rate", "prompt", "model", "model_alias":
		return name
	}
	return ""
}
func safeProviderCode(code string) string {
	switch code {
	case "InvalidParameter", "InvalidParameterValue", "InvalidParameter.Size", "InvalidParameter.Resolution", "MissingParameter", "InvalidArgument", "InvalidInput", "invalid_request", "invalid_request_error", "invalid_parameter", "invalid_size", "invalid_image_size", "unsupported_size", "invalid_resolution", "rate_limit_exceeded", "RateLimitExceeded", "Throttling", "AccessDenied", "ModelNotFound", "InternalError", "ServiceUnavailable", "ark_model_not_enabled":
		return code
	}
	return ""
}

// Read only the known fields from a bounded error envelope. Some protocols
// return a top-level code, others nest it under error.
func mediaHTTPError(e *RuntimeError, resp *http.Response, data []byte) *RuntimeError {
	e.HTTPStatus = resp.StatusCode
	type fields struct {
		Code      string `json:"code"`
		Param     string `json:"param"`
		RequestID string `json:"request_id"`
	}
	var body struct {
		fields
		Error fields `json:"error"`
	}
	if len(data) <= 64<<10 {
		_ = json.Unmarshal(data, &body)
	}
	if e.ProviderCode == "" {
		e.ProviderCode = safeProviderCode(body.Error.Code)
		if e.ProviderCode == "" {
			e.ProviderCode = safeProviderCode(body.Code)
		}
	}
	e.Parameter = safeParameter(body.Error.Param)
	if e.Parameter == "" {
		e.Parameter = safeParameter(body.Param)
	}
	for _, id := range []string{resp.Header.Get("X-Request-Id"), resp.Header.Get("X-Tt-Logid"), body.RequestID, body.Error.RequestID} {
		if e.ProviderRequestID = safeRequestID(id); e.ProviderRequestID != "" {
			break
		}
	}
	return e
}

func mediaDownloadError(resp *http.Response, stage string) *RuntimeError {
	e := classifyHTTPStatus(resp.StatusCode).(*RuntimeError)
	e.Stage = stage
	return mediaHTTPError(e, resp, nil)
}

func NewMediaFailure(ctx context.Context, err error, model, trace string) *MediaFailure {
	var re *RuntimeError
	if !errors.As(err, &re) {
		re = &RuntimeError{Category: "unknown", Stage: "provider"}
		if errors.Is(err, context.DeadlineExceeded) {
			re.Category = ErrorTimeout
		}
		if errors.Is(err, context.Canceled) {
			re.Category = ErrorCancelled
		}
	}
	f := &MediaFailure{Category: re.Category, Stage: re.Stage, ProviderCode: safeProviderCode(re.ProviderCode), Parameter: safeParameter(re.Parameter), ProviderRequestID: safeRequestID(re.ProviderRequestID), TraceID: safeRequestID(trace)}
	if mediaAliasPattern.MatchString(model) {
		f.Model = model
	}
	if re.HTTPStatus >= 100 && re.HTTPStatus <= 599 {
		f.HTTPStatus = re.HTTPStatus
	}
	switch f.Stage {
	case "provider", "submit", "poll", "fetch", "resolve", "request", "response", "empty_response", "download", "lookup", "store":
	default:
		f.Stage = "unknown"
	}
	if f.Parameter == "" {
		switch f.ProviderCode {
		case "InvalidParameter.Size", "invalid_size", "invalid_image_size", "unsupported_size":
			f.Parameter = "size"
		case "InvalidParameter.Resolution", "invalid_resolution":
			f.Parameter = "resolution"
		}
	}
	reason := "unknown"
	switch f.Category {
	case ErrorRateLimited:
		reason = "limit"
	case ErrorTimeout:
		reason = "timeout"
	case ErrorCancelled:
		reason = "cancelled"
	case ErrorAuthenticationFailed, ErrorPermissionDenied, ErrorModelNotFound, ErrorModelProtocolUnsupported, ErrorProviderRegionMismatch:
		reason = "model"
	case ErrorContentFiltered:
		reason = "content"
	case ErrorResponseMismatch:
		reason = "response"
	case ErrorProviderUnavailable:
		reason = "service"
	case ErrorInvalidRequest, ErrorCapabilityNotSupported, ErrorInputTooLarge, ErrorContextLength:
		reason = "request"
		if f.Stage == "resolve" {
			reason = "model"
		}
		if f.Parameter != "" {
			reason = "parameter"
		}
	default:
		f.Category = "unknown"
	}
	if f.Stage == "fetch" || f.Stage == "download" {
		reason = "download"
	}
	f.ReasonCode = reason
	f.Localize(ctx)
	return f
}

// Localize on read as well: a worker need not share the viewer's locale.
func (f *MediaFailure) Localize(ctx context.Context) {
	if f == nil {
		return
	}
	switch f.ReasonCode {
	case "limit", "timeout", "cancelled", "model", "content", "response", "service", "request", "parameter", "size", "download":
	default:
		f.ReasonCode = "unknown"
	}
	lang := i18n.FromCtx(ctx)
	f.Reason = i18n.T(lang, "workflow.media_"+f.ReasonCode)
	f.Suggestion = i18n.T(lang, "workflow.media_"+f.ReasonCode+"_fix")
}
