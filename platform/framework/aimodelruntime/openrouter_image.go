package aimodelruntime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

// OpenRouterImageAdapter implements the dedicated /images API, not chat image output.
type OpenRouterImageAdapter struct{ Client HTTPClient }

func NewOpenRouterImageAdapter(client HTTPClient) *OpenRouterImageAdapter {
	if client == nil {
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &OpenRouterImageAdapter{Client: client}
}

func imageParameterError(name, detail string) error {
	return &RuntimeError{Category: ErrorCapabilityNotSupported, Stage: "request", Parameter: safeParameter(name), Message: fmt.Sprintf("image parameter %s %s; choose a supported value or another model", name, detail)}
}

func checkImageEnum(parameters map[string]aimodel.ImageParameter, name, value string) error {
	if value == "" {
		return nil
	}
	p, ok := parameters[name]
	if !ok {
		return imageParameterError(name, "is not supported by this model")
	}
	if p.Type != "enum" {
		return imageParameterError(name, "has no known allowed values")
	}
	for _, allowed := range p.Values {
		if allowed == value {
			return nil
		}
	}
	return imageParameterError(name, "must be one of "+strings.Join(p.Values, ", "))
}

func checkImageCount(parameters map[string]aimodel.ImageParameter, name string, count int) error {
	p, ok := parameters[name]
	if !ok {
		return imageParameterError(name, "is not supported by this model")
	}
	if p.Type != "range" && p.Type != "integer" {
		return imageParameterError(name, "has no known count range")
	}
	if p.Min == nil || p.Max == nil {
		return imageParameterError(name, "has no known count range")
	}
	if int64(count) < *p.Min || int64(count) > *p.Max {
		return imageParameterError(name, fmt.Sprintf("must be between %d and %d", *p.Min, *p.Max))
	}
	return nil
}

func (a *OpenRouterImageAdapter) Generate(ctx context.Context, in ImageAdapterRequest) (*ImageGenerateResponse, error) {
	if in.Model == nil {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "resolved image model is required"}
	}
	if in.Model.Credential == "" {
		return nil, &RuntimeError{Category: ErrorAuthenticationFailed, Stage: "resolve", Message: "provider credential is required"}
	}
	parameters := in.Model.Limits.ImageParameters
	if len(parameters) == 0 {
		return nil, imageParameterError("metadata", "is unavailable; refresh discovery or enter model capabilities")
	}
	if err := checkImageEnum(parameters, "resolution", in.Request.Size); err != nil {
		return nil, err
	}
	if err := checkImageEnum(parameters, "aspect_ratio", in.Request.AspectRatio); err != nil {
		return nil, err
	}
	if err := checkImageEnum(parameters, "output_format", in.Request.OutputFormat); err != nil {
		return nil, err
	}
	if _, ok := parameters["n"]; ok {
		if err := checkImageCount(parameters, "n", in.Request.N); err != nil {
			return nil, err
		}
	} else if in.Request.N != 1 {
		return nil, imageParameterError("n", "is not supported by this model")
	}
	if len(in.Request.References) > 0 {
		if err := checkImageCount(parameters, "input_references", len(in.Request.References)); err != nil {
			return nil, err
		}
	}
	base := aimodel.NormalizeEndpoint(in.Model.BaseURL)
	if base == "" {
		base = "https://openrouter.ai/api/v1"
	}
	u, err := url.ParseRequestURI(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "provider endpoint must be an HTTPS API version root"}
	}
	payload := map[string]any{"model": in.Model.RemoteModelID, "prompt": in.Request.Prompt}
	if _, ok := parameters["n"]; ok {
		payload["n"] = in.Request.N
	}
	if in.Request.Size != "" {
		payload["resolution"] = in.Request.Size
	}
	if in.Request.AspectRatio != "" {
		payload["aspect_ratio"] = in.Request.AspectRatio
	}
	if in.Request.OutputFormat != "" {
		payload["output_format"] = in.Request.OutputFormat
	}
	if len(in.Request.References) > 0 {
		refs := make([]map[string]any, 0, len(in.Request.References))
		for _, ref := range in.Request.References {
			data, mediaType, err := decodeImageReference(ref)
			if err != nil {
				return nil, err
			}
			refs = append(refs, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data)}})
		}
		payload["input_references"] = refs
	}
	resp, err := postMediaJSON(ctx, a.Client, endpoint(base, "/images"), in.Model.Credential, payload)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxImageResponseBody+1))
	if err != nil {
		return nil, &RuntimeError{Category: ErrorProviderUnavailable, Stage: "response", Message: "cannot read image response", Retryable: true}
	}
	if len(body) > maxImageResponseBody {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "image response exceeds size limit"}
	}
	var raw struct {
		ID   string `json:"id"`
		Data []struct {
			B64JSON   string `json:"b64_json"`
			MediaType string `json:"media_type"`
		} `json:"data"`
		Usage struct {
			Cost json.Number `json:"cost"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &raw) != nil {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "invalid image response or image count"}
	}
	if err := in.Request.CheckImageCount(len(raw.Data)); err != nil {
		return nil, err
	}
	out := &ImageGenerateResponse{Model: imageModelSummary(in.Request.ModelAlias, in.Model), ProviderRequestID: raw.ID}
	for _, item := range raw.Data {
		data, err := base64.StdEncoding.DecodeString(item.B64JSON)
		if err != nil || len(data) == 0 || len(data) > MaxImageBytes {
			return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "invalid image base64 data"}
		}
		mediaType := imageMediaType(data)
		if mediaType == "" || mediaType != item.MediaType {
			return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "image media_type does not match content"}
		}
		out.Images = append(out.Images, GeneratedImage{Data: data, MediaType: mediaType})
	}
	if raw.Usage.Cost != "" {
		value := raw.Usage.Cost.String()
		cost, ok := new(big.Rat).SetString(value)
		if !ok || cost.Sign() < 0 || len(value) > 64 {
			return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "invalid image usage cost"}
		}
		out.Usage.CostUSD = &value
		out.Usage.Reported = true
	}
	return out, nil
}
