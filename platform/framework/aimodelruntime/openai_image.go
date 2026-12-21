package aimodelruntime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

const maxImageResponseBody = 32 << 20

// OpenAIImageAdapter supports JSON /images/generations. Image edits use the
// SeedEdit-compatible image field on that endpoint, never multipart edits.
type OpenAIImageAdapter struct {
	Client         HTTPClient
	DefaultBaseURL string
}

func NewOpenAIImageAdapter(client HTTPClient) *OpenAIImageAdapter {
	return newOpenAIImageAdapter(client, "https://api.openai.com/v1")
}
func NewOpenAICompatibleImageAdapter(client HTTPClient) *OpenAIImageAdapter {
	return newOpenAIImageAdapter(client, "")
}
func newOpenAIImageAdapter(client HTTPClient, base string) *OpenAIImageAdapter {
	if client == nil {
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &OpenAIImageAdapter{Client: client, DefaultBaseURL: base}
}

func (a *OpenAIImageAdapter) Generate(ctx context.Context, in ImageAdapterRequest) (*ImageGenerateResponse, error) {
	if in.Model == nil {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "resolved image model is required"}
	}
	if strings.TrimSpace(in.Model.Credential) == "" {
		return nil, &RuntimeError{Category: ErrorAuthenticationFailed, Stage: "resolve", Message: "provider credential is required"}
	}
	if len(in.Request.References) > 0 && in.Model.Protocol == aimodel.ProtocolOpenAI {
		return nil, &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "request", Message: "OpenAI multipart /images/edits is unsupported; configure a SeedEdit-compatible generations endpoint"}
	}
	if in.Request.OutputFormat == "svg" {
		return nil, &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "request", Message: "SVG output requires a model supporting the OpenRouter Image API"}
	}
	base := aimodel.NormalizeEndpoint(in.Model.BaseURL)
	if base == "" {
		base = a.DefaultBaseURL
	}
	if base == "" {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "provider endpoint is required"}
	}
	if _, err := url.ParseRequestURI(base); err != nil {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "provider endpoint is invalid"}
	}
	if sizing := pixelSizing(in.Model); in.Request.Size != "" && (in.Request.Target != nil || in.Model.Limits.ImagePixels != nil || len(sizing.Native) > 0) && !sizing.Matches(in.Request.Size) {
		return nil, imageParameterError("size", "does not meet model limits")
	}
	intent, err := applyImageProfile(in.Request, detectImageProfile(in.Model))
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"model": in.Model.RemoteModelID, "prompt": intent.Prompt, "response_format": "b64_json"}
	if intent.N > 0 {
		payload["n"] = intent.N
	}
	if intent.Size != "" {
		payload["size"] = intent.Size
	}
	if intent.OutputFormat != "" {
		payload["output_format"] = intent.OutputFormat
	}
	if intent.Background != "" {
		payload["background"] = intent.Background
	}
	if intent.Watermark != nil {
		payload["watermark"] = *intent.Watermark
	}
	if len(intent.References) > 0 {
		refs := make([]string, 0, len(intent.References))
		for _, ref := range intent.References {
			data, mediaType, err := decodeImageReference(ref)
			if err != nil {
				return nil, err
			}
			refs = append(refs, "data:"+mediaType+";base64,"+base64.StdEncoding.EncodeToString(data))
		}
		if len(refs) == 1 {
			payload["image"] = refs[0]
		} else {
			payload["image"] = refs
		}
	}
	resp, err := postMediaJSON(ctx, a.Client, endpoint(base, "/images/generations"), in.Model.Credential, payload)
	if err != nil {
		if len(in.Request.References) > 0 {
			if runtimeErr, ok := err.(*RuntimeError); ok && (runtimeErr.Category == ErrorInvalidRequest || runtimeErr.Category == ErrorModelNotFound) {
				wrapped := *runtimeErr
				wrapped.Category, wrapped.Message, wrapped.Cause = ErrorCapabilityNotSupported, "image edit requires a SeedEdit-compatible /images/generations image field", err
				return nil, &wrapped
			}
		}
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxImageResponseBody+1))
	if err != nil {
		return nil, &RuntimeError{Category: ErrorProviderUnavailable, Stage: "response", Message: "cannot read image response", Retryable: true, Cause: err}
	}
	if len(body) > maxImageResponseBody {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "image response exceeds size limit"}
	}
	var raw struct {
		ID   string `json:"id"`
		Data []struct {
			B64JSON string `json:"b64_json"`
			URL     string `json:"url"`
		} `json:"data"`
		Usage struct {
			InputTokens  *int64 `json:"input_tokens"`
			OutputTokens *int64 `json:"output_tokens"`
			TotalTokens  *int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "invalid image response", Cause: err}
	}
	if err := in.Request.CheckImageCount(len(raw.Data)); err != nil {
		return nil, err
	}
	out := &ImageGenerateResponse{Model: imageModelSummary(in.Request.ModelAlias, in.Model), ProviderRequestID: raw.ID}
	for _, item := range raw.Data {
		var data []byte
		if item.B64JSON != "" && item.URL == "" {
			data, err = base64.StdEncoding.DecodeString(item.B64JSON)
			if err != nil {
				return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "invalid image base64 data", Cause: err}
			}
		} else if item.URL != "" && item.B64JSON == "" {
			data, err = a.download(ctx, item.URL)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "image response requires one data source"}
		}
		if len(data) > MaxImageBytes {
			return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "generated image exceeds size limit"}
		}
		mediaType := imageMediaType(data)
		if mediaType == "" {
			return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "generated image format is unsupported"}
		}
		out.Images = append(out.Images, GeneratedImage{Data: data, MediaType: mediaType})
	}
	out.Usage = Usage{InputTokens: raw.Usage.InputTokens, OutputTokens: raw.Usage.OutputTokens, TotalTokens: raw.Usage.TotalTokens}
	out.Usage.Reported = out.Usage.InputTokens != nil || out.Usage.OutputTokens != nil || out.Usage.TotalTokens != nil
	return out, nil
}

// Media requests and responses can contain bytes or signed URLs. Never route them
// through the shared provider raw-body debug logger.
func postMediaJSON(ctx context.Context, client HTTPClient, address, credential string, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "cannot encode media request", Cause: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "provider endpoint is invalid", Cause: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+credential)
	resp, err := client.Do(req)
	if err != nil {
		return nil, imageStageError(classifyTransportError(ctx, err), "provider")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
		failure := classifyHTTPStatus(resp.StatusCode).(*RuntimeError)
		failure.Stage = "provider"
		return nil, mediaHTTPError(failure, resp, body)
	}
	return resp, nil
}

func imageStageError(err error, stage string) error {
	if runtimeErr, ok := err.(*RuntimeError); ok {
		runtimeErr.Stage = stage
	}
	return err
}

func (a *OpenAIImageAdapter) download(ctx context.Context, rawURL string) ([]byte, error) {
	if _, err := aimodel.SafeEndpoint(rawURL); err != nil {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "response", Message: "provider image URL is unsafe"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "provider image URL is invalid"}
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, imageStageError(classifyTransportError(ctx, err), "response")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, mediaDownloadError(resp, "response")
	}
	// A custom client may follow redirects; reject any changed destination.
	if resp.Request != nil && resp.Request.URL.String() != rawURL {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "provider image URL redirected"}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageBytes+1))
	if err != nil {
		return nil, &RuntimeError{Category: ErrorProviderUnavailable, Stage: "response", Message: "cannot download provider image", Retryable: true, Cause: err}
	}
	if len(data) > MaxImageBytes {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "generated image exceeds size limit"}
	}
	return data, nil
}

func decodeImageReference(ref ImageReference) ([]byte, string, error) {
	data := ref.Data
	if ref.DataURL != "" {
		meta, encoded, ok := strings.Cut(ref.DataURL, ",")
		if !ok || !strings.HasPrefix(meta, "data:image/") || !strings.HasSuffix(meta, ";base64") {
			return nil, "", &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "reference must be a base64 image data URL"}
		}
		if len(encoded) > (MaxImageBytes*4/3)+8 {
			return nil, "", &RuntimeError{Category: ErrorInputTooLarge, Stage: "request", Message: "reference image exceeds size limit"}
		}
		var err error
		data, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, "", &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "reference image base64 is invalid"}
		}
		if meta != "data:"+imageMediaType(data)+";base64" {
			return nil, "", &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "reference image media type mismatch"}
		}
	}
	if len(data) == 0 || len(data) > MaxImageBytes {
		return nil, "", &RuntimeError{Category: ErrorInputTooLarge, Stage: "request", Message: "reference image size is invalid"}
	}
	mediaType := imageMediaType(data)
	if mediaType == "" {
		return nil, "", &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "reference image format is unsupported"}
	}
	return data, mediaType, nil
}

func imageMediaType(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	// SVG has no binary signature. Accept only a well-formed SVG root.
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
		decoder := xml.NewDecoder(bytes.NewReader(data))
		for {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			if start, ok := token.(xml.StartElement); ok {
				if start.Name.Local == "svg" {
					return "image/svg+xml"
				}
				break
			}
		}
	}
	if len(data) < 12 {
		return ""
	}
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	default:
		return ""
	}
}
