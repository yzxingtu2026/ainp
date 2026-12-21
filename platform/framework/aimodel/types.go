package aimodel

import (
	"context"
	"fmt"
	"sort"
)

type ModelType string
type Modality string
type Feature string
type StructuredOutputStrategy string

const (
	ModelTypeChat                         ModelType                = "chat"
	ModelTypeEmbedding                    ModelType                = "embedding"
	ModelTypeRerank                       ModelType                = "rerank"
	ModelTypeImage                        ModelType                = "image"
	ModelTypeVideo                        ModelType                = "video"
	ModelTypeAudio                        ModelType                = "audio"
	ModelTypeSpeech                       ModelType                = "speech"
	ModelTypeTranscription                ModelType                = "transcription"
	ModalityText                          Modality                 = "text"
	ModalityImage                         Modality                 = "image"
	ModalityAudio                         Modality                 = "audio"
	ModalityVideo                         Modality                 = "video"
	ModalityFile                          Modality                 = "file"
	FeatureStreaming                      Feature                  = "streaming"
	FeatureToolCalling                    Feature                  = "tool_calling"
	FeatureParallelToolCalls              Feature                  = "parallel_tool_calls"
	FeatureStructuredOutput               Feature                  = "structured_output"
	FeatureVision                         Feature                  = "vision"
	FeatureReasoning                      Feature                  = "reasoning"
	FeatureEmbeddings                     Feature                  = "embeddings"
	FeatureImageGeneration                Feature                  = "image_generation"
	FeatureVideoGeneration                Feature                  = "video_generation"
	FeatureSpeechSynthesis                Feature                  = "speech_synthesis"
	FeatureAudioGeneration                Feature                  = "audio_generation"
	FeatureAudioInput                     Feature                  = "audio_input"
	FeatureAudioOutput                    Feature                  = "audio_output"
	StructuredOutputOpenAIJSONSchema      StructuredOutputStrategy = "openai_json_schema"
	StructuredOutputAnthropicOutputConfig StructuredOutputStrategy = "anthropic_output_config"
	StructuredOutputConstrainedDecoding   StructuredOutputStrategy = "constrained_decoding"
	StructuredOutputResponseOnlyFunction  StructuredOutputStrategy = "response_only_function"
	StructuredOutputJSONMode              StructuredOutputStrategy = "json_mode"
	StructuredOutputTextJSON              StructuredOutputStrategy = "text_json"
)

var validModelTypes = set(ModelTypeChat, ModelTypeEmbedding, ModelTypeRerank, ModelTypeImage, ModelTypeVideo, ModelTypeSpeech, ModelTypeAudio, ModelTypeTranscription)
var validModalities = set(ModalityText, ModalityImage, ModalityAudio, ModalityVideo, ModalityFile)
var validFeatures = set(FeatureStreaming, FeatureToolCalling, FeatureParallelToolCalls, FeatureStructuredOutput, FeatureVision, FeatureReasoning, FeatureEmbeddings, FeatureImageGeneration, FeatureVideoGeneration, FeatureSpeechSynthesis, FeatureAudioGeneration, FeatureAudioInput, FeatureAudioOutput)
var validStructuredOutputStrategies = set(StructuredOutputOpenAIJSONSchema, StructuredOutputAnthropicOutputConfig, StructuredOutputConstrainedDecoding, StructuredOutputResponseOnlyFunction, StructuredOutputJSONMode, StructuredOutputTextJSON)

func set[T comparable](values ...T) map[T]struct{} {
	out := make(map[T]struct{}, len(values))
	for _, v := range values {
		out[v] = struct{}{}
	}
	return out
}
func (v ModelType) Valid() bool { _, ok := validModelTypes[v]; return ok }
func (v Modality) Valid() bool  { _, ok := validModalities[v]; return ok }
func (v Feature) Valid() bool   { _, ok := validFeatures[v]; return ok }
func (v StructuredOutputStrategy) Valid() bool {
	_, ok := validStructuredOutputStrategies[v]
	return ok
}

type Capabilities struct {
	InputModalities            []Modality                 `json:"input_modalities" title:"输入模态"`
	OutputModalities           []Modality                 `json:"output_modalities" title:"输出模态"`
	Features                   []Feature                  `json:"features" title:"支持的功能"`
	StructuredOutputStrategies []StructuredOutputStrategy `json:"structured_output_strategies,omitempty" title:"结构化输出策略"`
}

type Limits struct {
	ContextWindow   int64 `json:"context_window,omitempty" title:"上下文窗口"`
	MaxOutputTokens int64 `json:"max_output_tokens,omitempty" title:"最大输出词元数"`
	// Dimensions is the declared default/native embedding output size.
	Dimensions int64 `json:"dimensions,omitempty" title:"向量维度"`
	// MaxDimensions caps optional request-time dimensions overrides.
	MaxDimensions  int64             `json:"max_dimensions,omitempty" title:"最大向量维度"`
	MaxInputImages int64             `json:"max_input_images,omitempty" title:"最大输入图片数"`
	ImagePixels    *ImagePixelLimits `json:"image_pixels,omitempty" title:"图片像素限制"`
	// ImageParameters is the model-specific OpenRouter Image API contract.
	ImageParameters map[string]ImageParameter `json:"image_parameters,omitempty" title:"图像参数"`
}

type ImageParameter struct {
	Type   string   `json:"type" title:"类型"`
	Values []string `json:"values,omitempty" title:"可选值"`
	Min    *int64   `json:"min,omitempty" title:"最小值"`
	Max    *int64   `json:"max,omitempty" title:"最大值"`
}

const ContextBudgetInvalid = "model.context_budget_invalid"

type LimitsValidationError struct {
	Code    string
	Field   string
	Message string
}

func (e *LimitsValidationError) Error() string { return e.Message }

type ContextBudget struct {
	ContextWindow        int
	ReservedOutputTokens int
	SafetyMarginTokens   int
	AvailableTokens      int
}

func (c Capabilities) Validate() error {
	for _, v := range c.InputModalities {
		if !v.Valid() {
			return fmt.Errorf("unknown input modality: %s", v)
		}
	}
	for _, v := range c.OutputModalities {
		if !v.Valid() {
			return fmt.Errorf("unknown output modality: %s", v)
		}
	}
	for _, v := range c.Features {
		if !v.Valid() {
			return fmt.Errorf("unknown feature: %s", v)
		}
	}
	seenStrategies := map[StructuredOutputStrategy]bool{}
	for _, v := range c.StructuredOutputStrategies {
		if !v.Valid() || seenStrategies[v] {
			return fmt.Errorf("invalid structured output strategy: %s", v)
		}
		seenStrategies[v] = true
	}
	return nil
}
func (l Limits) Validate() error {
	if l.ContextWindow < 0 || l.MaxOutputTokens < 0 || l.Dimensions < 0 || l.MaxDimensions < 0 || l.MaxInputImages < 0 {
		return fmt.Errorf("limits must be non-negative")
	}
	if l.MaxDimensions > 0 && l.Dimensions > l.MaxDimensions {
		return fmt.Errorf("dimensions cannot exceed max_dimensions")
	}
	if l.ImagePixels != nil {
		if err := l.ImagePixels.Validate(); err != nil {
			return err
		}
	}
	for key, p := range l.ImageParameters {
		if key != "resolution" && key != "aspect_ratio" && key != "n" && key != "input_references" && key != "output_format" {
			return fmt.Errorf("unsupported image parameter: %s", key)
		}
		if p.Type != "enum" && p.Type != "range" && p.Type != "integer" {
			return fmt.Errorf("invalid image parameter type: %s", key)
		}
		if p.Min != nil && *p.Min < 0 || p.Max != nil && *p.Max < 0 || p.Min != nil && p.Max != nil && *p.Min > *p.Max {
			return fmt.Errorf("invalid image parameter range: %s", key)
		}
		if p.Type == "enum" && len(p.Values) == 0 {
			return fmt.Errorf("empty image parameter values: %s", key)
		}
	}
	return nil
}

// ResolveContextBudget is the authoritative per-request Chat token budget.
// max_output_tokens is part of context_window and both values are required.
func ResolveContextBudget(l Limits) (ContextBudget, error) {
	if l.ContextWindow <= 0 {
		return ContextBudget{}, &LimitsValidationError{Code: ContextBudgetInvalid, Field: "limits.context_window", Message: "context_window must be a positive integer for enabled chat models"}
	}
	if l.MaxOutputTokens <= 0 {
		return ContextBudget{}, &LimitsValidationError{Code: ContextBudgetInvalid, Field: "limits.max_output_tokens", Message: "max_output_tokens must be a positive integer for enabled chat models"}
	}
	if l.MaxOutputTokens >= l.ContextWindow {
		return ContextBudget{}, &LimitsValidationError{Code: ContextBudgetInvalid, Field: "limits.max_output_tokens", Message: "max_output_tokens must be less than context_window"}
	}
	margin := l.ContextWindow / 10
	available := l.ContextWindow - l.MaxOutputTokens - margin
	if available <= 0 {
		return ContextBudget{}, &LimitsValidationError{Code: ContextBudgetInvalid, Field: "limits.max_output_tokens", Message: "context_window must leave positive input capacity after output reservation and safety margin"}
	}
	return ContextBudget{ContextWindow: int(l.ContextWindow), ReservedOutputTokens: int(l.MaxOutputTokens), SafetyMarginTokens: int(margin), AvailableTokens: int(available)}, nil
}

func ValidateDeploymentLimits(modelType ModelType, status string, limits Limits) error {
	if modelType == ModelTypeChat && status == "enabled" {
		if _, err := ResolveContextBudget(limits); err != nil {
			return err
		}
	}
	return limits.Validate()
}

type CapabilityRequirements struct {
	ModelType        ModelType  `json:"model_type"`
	InputModalities  []Modality `json:"input_modalities"`
	OutputModalities []Modality `json:"output_modalities"`
	Features         []Feature  `json:"features"`
}

func (r CapabilityRequirements) Validate() error {
	if !r.ModelType.Valid() {
		return fmt.Errorf("invalid model type: %s", r.ModelType)
	}
	return (Capabilities{InputModalities: r.InputModalities, OutputModalities: r.OutputModalities, Features: r.Features}).Validate()
}

func Intersect(left, right Capabilities) Capabilities {
	return Capabilities{InputModalities: intersect(left.InputModalities, right.InputModalities), OutputModalities: intersect(left.OutputModalities, right.OutputModalities), Features: intersect(left.Features, right.Features), StructuredOutputStrategies: append([]StructuredOutputStrategy(nil), right.StructuredOutputStrategies...)}
}
func Satisfies(have Capabilities, req CapabilityRequirements) bool {
	return contains(have.InputModalities, req.InputModalities) && contains(have.OutputModalities, req.OutputModalities) && contains(have.Features, req.Features)
}

func EmbeddingRequirements() CapabilityRequirements {
	return CapabilityRequirements{ModelType: ModelTypeEmbedding, InputModalities: []Modality{ModalityText}, Features: []Feature{FeatureEmbeddings}}
}

func ImageRequirements(withReferences bool) CapabilityRequirements {
	inputs := []Modality{ModalityText}
	if withReferences {
		inputs = append(inputs, ModalityImage)
	}
	return CapabilityRequirements{ModelType: ModelTypeImage, InputModalities: inputs, OutputModalities: []Modality{ModalityImage}, Features: []Feature{FeatureImageGeneration}}
}

func SpeechRequirements() CapabilityRequirements {
	return CapabilityRequirements{ModelType: ModelTypeSpeech, InputModalities: []Modality{ModalityText}, OutputModalities: []Modality{ModalityAudio}, Features: []Feature{FeatureSpeechSynthesis}}
}

func AudioRequirements() CapabilityRequirements {
	return CapabilityRequirements{ModelType: ModelTypeAudio, InputModalities: []Modality{ModalityText}, OutputModalities: []Modality{ModalityAudio}, Features: []Feature{FeatureAudioGeneration}}
}

func VideoRequirements(withReferences bool) CapabilityRequirements {
	inputs := []Modality{ModalityText}
	if withReferences {
		inputs = append(inputs, ModalityImage)
	}
	return CapabilityRequirements{ModelType: ModelTypeVideo, InputModalities: inputs, OutputModalities: []Modality{ModalityVideo}, Features: []Feature{FeatureVideoGeneration}}
}

func ValidateEmbeddingDeployment(modelType ModelType, capabilities Capabilities, limits Limits, adapterSupported bool) error {
	if modelType != ModelTypeEmbedding {
		return fmt.Errorf("embedding deployment must use model_type embedding")
	}
	if !Satisfies(capabilities, EmbeddingRequirements()) {
		return fmt.Errorf("embedding deployment must support text input and embeddings feature")
	}
	if !adapterSupported {
		return fmt.Errorf("embedding adapter is unavailable for provider protocol")
	}
	if err := limits.Validate(); err != nil {
		return err
	}
	return nil
}
func intersect[T ~string](a, b []T) []T {
	s := map[T]bool{}
	for _, v := range a {
		s[v] = true
	}
	out := []T{}
	for _, v := range b {
		if s[v] {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
func contains[T comparable](have, need []T) bool {
	s := map[T]bool{}
	for _, v := range have {
		s[v] = true
	}
	for _, v := range need {
		if !s[v] {
			return false
		}
	}
	return true
}

type ResolvedModel struct {
	ProviderID    string
	Protocol      string
	BaseURL       string
	Credential    string `json:"-"`
	DeploymentID  string
	RemoteModelID string
	ModelType     ModelType
	Capabilities  Capabilities
	Limits        Limits
	Config        map[string]any
}
type Resolver interface {
	Resolve(context.Context, string, CapabilityRequirements) (*ResolvedModel, error)
}
