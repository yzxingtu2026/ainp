package aimodelruntime

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

const (
	MaxImageReferences    = 16
	MaxImageBytes         = 20 << 20
	DefaultImageTimeoutMS = 240000
)

// ImageReference accepts either raw image bytes or a data URL. The media type
// is verified against the image signature before the request is sent.
type ImageReference struct {
	Data      []byte `json:"data,omitempty"`
	DataURL   string `json:"data_url,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

type ImageGenerateRequest struct {
	// AllowFewer is an execution policy, never a provider or user-supplied field.
	AllowFewer   bool              `json:"-"`
	Target       *GenerationTarget `json:"-"`
	ModelAlias   string            `json:"model_alias"`
	Prompt       string            `json:"prompt"`
	References   []ImageReference  `json:"references,omitempty"`
	Size         string            `json:"size,omitempty"`
	AspectRatio  string            `json:"aspect_ratio,omitempty"`
	N            int               `json:"n,omitempty"`
	OutputFormat string            `json:"output_format,omitempty"`
	Background   string            `json:"background,omitempty"`
	Watermark    *bool             `json:"watermark,omitempty"`
	TimeoutMS    int64             `json:"timeout_ms,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// CheckImageCount keeps exact-count semantics for callers without a partial-result policy.
func (r ImageGenerateRequest) CheckImageCount(count int) error {
	if count > 0 && (count == r.N || r.AllowFewer && count < r.N) {
		return nil
	}
	stage := "response"
	if count == 0 && r.AllowFewer {
		stage = "empty_response"
	}
	return &RuntimeError{Category: ErrorResponseMismatch, Stage: stage, Message: "image response count mismatch"}
}

type GeneratedImage struct {
	Data      []byte `json:"data"`
	MediaType string `json:"media_type"`
}

type ImageGenerateResponse struct {
	Model             ModelSummary     `json:"model"`
	Images            []GeneratedImage `json:"images"`
	Usage             Usage            `json:"usage"`
	InvocationID      string           `json:"invocation_id,omitempty"`
	ProviderRequestID string           `json:"-"`
}

type ImageRuntime interface {
	Generate(context.Context, ImageGenerateRequest) (*ImageGenerateResponse, error)
}

type ImageAdapterRequest struct {
	Request ImageGenerateRequest
	Model   *aimodel.ResolvedModel
}

func imageModelSummary(alias string, model *aimodel.ResolvedModel) ModelSummary {
	return ModelSummary{Alias: alias, DeploymentID: model.DeploymentID, Protocol: model.Protocol, RemoteModelID: model.RemoteModelID}
}

type ImageAdapter interface {
	Generate(context.Context, ImageAdapterRequest) (*ImageGenerateResponse, error)
}

type ImageAdapterRegistry struct {
	mu    sync.RWMutex
	items map[string]ImageAdapter
}

func NewImageAdapterRegistry() *ImageAdapterRegistry {
	return &ImageAdapterRegistry{items: map[string]ImageAdapter{}}
}

func (r *ImageAdapterRegistry) Register(protocol string, adapter ImageAdapter) error {
	if protocol == "" || adapter == nil {
		return fmt.Errorf("protocol and adapter are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.items[protocol]; exists {
		return fmt.Errorf("image adapter already registered: %s", protocol)
	}
	r.items[protocol] = adapter
	return nil
}

func (r *ImageAdapterRegistry) Get(protocol string) (ImageAdapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	adapter, ok := r.items[protocol]
	return adapter, ok
}

func (r *ImageGenerateRequest) Normalize() {
	if r.N == 0 {
		r.N = 1
	}
	if r.TimeoutMS == 0 {
		r.TimeoutMS = DefaultImageTimeoutMS
	}
}

func (r ImageGenerateRequest) Validate(context.Context) error {
	if strings.TrimSpace(r.ModelAlias) == "" || strings.TrimSpace(r.Prompt) == "" {
		return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "model_alias and prompt are required"}
	}
	if len(r.Prompt) > 16000 || r.N < 1 || r.N > 16 || r.TimeoutMS < 1000 || r.TimeoutMS > 300000 {
		return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "image request exceeds supported limits"}
	}
	if len(r.References) > MaxImageReferences {
		return &RuntimeError{Category: ErrorInputTooLarge, Stage: "request", Message: "too many reference images"}
	}
	if r.OutputFormat != "" && r.OutputFormat != "png" && r.OutputFormat != "jpeg" && r.OutputFormat != "webp" && r.OutputFormat != "svg" {
		return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "unsupported output format"}
	}
	if r.Background != "" && r.Background != "auto" && r.Background != "transparent" && r.Background != "opaque" {
		return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "unsupported background mode"}
	}
	if len(r.Size) > 32 || len(r.AspectRatio) > 32 {
		return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "image size or aspect ratio is invalid"}
	}
	total := 0
	for _, ref := range r.References {
		if (len(ref.Data) == 0) == (ref.DataURL == "") {
			return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "reference image requires exactly one data source"}
		}
		data, mediaType, err := decodeImageReference(ref)
		if err != nil {
			return err
		}
		if ref.MediaType != "" && ref.MediaType != mediaType {
			return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "reference image media type mismatch"}
		}
		total += len(data)
		if total > MaxImageBytes {
			return &RuntimeError{Category: ErrorInputTooLarge, Stage: "request", Message: "reference images exceed size limit"}
		}
	}
	return nil
}

const ImageGenerationTaskType = "ai.image_generation"
