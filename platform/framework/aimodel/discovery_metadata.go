package aimodel

import (
	"encoding/json"
	"strings"
)

// CatalogVersion changes whenever the conservative, built-in discovery hints change.
const CatalogVersion = "2026-12-06"
const (
	MetadataProviderAPI    = "provider_api"
	MetadataBuiltinCatalog = "builtin_catalog"
	MetadataDefault        = "default"
	MetadataManual         = "manual"
)

func modelTypeFromName(id string) ModelType {
	name := strings.ToLower(id)
	switch {
	case strings.Contains(name, "rerank"):
		return ModelTypeRerank
	case strings.Contains(name, "embedding"), strings.Contains(name, "embed"):
		return ModelTypeEmbedding
	case strings.Contains(name, "tts"), strings.Contains(name, "cosyvoice"):
		return ModelTypeSpeech
	case strings.Contains(name, "whisper"), strings.Contains(name, "asr"), strings.Contains(name, "paraformer"), strings.Contains(name, "transcri"):
		return ModelTypeTranscription
	case strings.Contains(name, "t2i"), strings.Contains(name, "image-gen"), strings.Contains(name, "dall-e"):
		return ModelTypeImage
	default:
		return ModelTypeChat
	}
}
func defaults(t ModelType) (Capabilities, Limits) {
	c := Capabilities{InputModalities: []Modality{ModalityText}, OutputModalities: []Modality{ModalityText}}
	switch t {
	case ModelTypeChat:
		c.Features = []Feature{FeatureStreaming}
		return c, Limits{ContextWindow: 4096, MaxOutputTokens: 512}
	case ModelTypeEmbedding:
		c.Features = []Feature{FeatureEmbeddings}
	case ModelTypeImage:
		c.OutputModalities = []Modality{ModalityImage}
		c.Features = []Feature{FeatureImageGeneration}
	case ModelTypeSpeech:
		c.OutputModalities = []Modality{ModalityAudio}
		c.Features = []Feature{FeatureAudioOutput}
	case ModelTypeTranscription:
		c.InputModalities = []Modality{ModalityAudio}
		c.Features = []Feature{FeatureAudioInput}
	}
	return c, Limits{}
}
func catalog(id string, t ModelType) (Capabilities, Limits, bool) {
	name := strings.ToLower(id)
	if !strings.Contains(name, "qwen") && !strings.Contains(name, "glm") && !strings.Contains(name, "claude") {
		return Capabilities{}, Limits{}, false
	}
	c, l := defaults(t)
	if t == ModelTypeChat {
		l = Limits{ContextWindow: 8192, MaxOutputTokens: 1024}
	}
	if strings.Contains(name, "qwen3.7-plus") {
		l = Limits{ContextWindow: 1000000, MaxOutputTokens: 131072}
		c.InputModalities = []Modality{ModalityText, ModalityImage}
		c.Features = []Feature{FeatureStreaming, FeatureVision}
	}
	return c, l, true
}
func stringsField(m map[string]json.RawMessage, key string) []string {
	var out []string
	if b, ok := m[key]; ok {
		_ = json.Unmarshal(b, &out)
	}
	return out
}
func objectField(m map[string]json.RawMessage, key string) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	_ = json.Unmarshal(m[key], &out)
	return out
}
func intField(m map[string]json.RawMessage, keys ...string) int64 {
	for _, key := range keys {
		var v int64
		if json.Unmarshal(m[key], &v) == nil && v > 0 {
			return v
		}
	}
	return 0
}
func addModality(dst *[]Modality, raw string) {
	var v Modality
	switch strings.ToLower(raw) {
	case "text":
		v = ModalityText
	case "image":
		v = ModalityImage
	case "audio":
		v = ModalityAudio
	case "video":
		v = ModalityVideo
	case "file":
		v = ModalityFile
	default:
		return
	}
	for _, old := range *dst {
		if old == v {
			return
		}
	}
	*dst = append(*dst, v)
}
func addFeature(dst *[]Feature, v Feature) {
	for _, old := range *dst {
		if old == v {
			return
		}
	}
	*dst = append(*dst, v)
}
func inferType(id string, codes []string) ModelType {
	for _, raw := range codes {
		switch strings.ToLower(raw) {
		case "tg":
			return ModelTypeChat
		case "ig":
			return ModelTypeImage
		case "tts", "realtime-text-to-speech":
			return ModelTypeSpeech
		case "asr", "realtime-asr":
			return ModelTypeTranscription
		case "me":
			return ModelTypeEmbedding
		case "tr":
			if strings.Contains(strings.ToLower(id), "rerank") {
				return ModelTypeRerank
			}
			return ModelTypeEmbedding
		}
	}
	if len(codes) > 0 {
		return ""
	}
	return modelTypeFromName(id)
}

// ParseDiscoveryMetadata maps protocol metadata into a conservative deployment suggestion.
func ParseDiscoveryMetadata(id, protocol string, raw json.RawMessage) RemoteModel {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	var name string
	_ = json.Unmarshal(m["display_name"], &name)
	if name == "" {
		name = id
	}
	info := objectField(m, "model_info")
	arch := objectField(m, "architecture")
	inference := objectField(m, "inference_metadata")
	codes := stringsField(m, "capabilities")
	// Anthropic exposes a capability object; accepted true flags are feature names.
	if len(codes) == 0 {
		for key, val := range objectField(m, "capabilities") {
			var enabled bool
			if json.Unmarshal(val, &enabled) == nil && enabled {
				codes = append(codes, key)
			} else {
				var detail struct {
					Enabled bool `json:"enabled"`
				}
				if json.Unmarshal(val, &detail) == nil && detail.Enabled {
					codes = append(codes, key)
				}
			}
		}
	}
	t := inferType(id, codes)
	if protocol == ProtocolAnthropic {
		t = ModelTypeChat
	}
	if t == "" {
		return RemoteModel{ID: id, DisplayName: name, MetadataSource: MetadataDefault}
	}
	c, l, known := catalog(id, t)
	source := MetadataBuiltinCatalog
	if !known {
		c, l = defaults(t)
		source = MetadataDefault
	}
	provider := false
	context := intField(info, "context_window", "max_input_tokens")
	if context == 0 {
		context = intField(m, "context_length", "max_input_tokens", "context_window")
	}
	output := intField(info, "max_output_tokens")
	if output == 0 {
		output = intField(m, "max_tokens", "max_output_tokens")
	}
	if context > 0 {
		l.ContextWindow = context
		provider = true
	}
	if output > 0 {
		l.MaxOutputTokens = output
		provider = true
	}
	if l.ContextWindow > 0 && l.MaxOutputTokens >= l.ContextWindow {
		l.MaxOutputTokens = l.ContextWindow / 4
	}
	if len(codes) > 0 {
		provider = true
		c, _ = defaults(t)
		c.Features = nil
		for _, raw := range codes {
			switch strings.ToLower(raw) {
			case "reasoning", "thinking":
				addFeature(&c.Features, FeatureReasoning)
			case "vu", "vision":
				addModality(&c.InputModalities, "image")
				addFeature(&c.Features, FeatureVision)
			case "ig":
				addFeature(&c.Features, FeatureImageGeneration)
			case "tts", "realtime-text-to-speech":
				addFeature(&c.Features, FeatureAudioOutput)
			case "asr", "realtime-asr":
				addFeature(&c.Features, FeatureAudioInput)
			case "function-calling", "tool_use", "tools":
				addFeature(&c.Features, FeatureToolCalling)
			case "structured-outputs", "structured_outputs":
				addFeature(&c.Features, FeatureStructuredOutput)
			case "me", "tr":
				if t == ModelTypeEmbedding {
					addFeature(&c.Features, FeatureEmbeddings)
				}
			}
		}
		if t == ModelTypeChat {
			addFeature(&c.Features, FeatureStreaming)
		}
	}
	features := stringsField(m, "features")
	params := stringsField(m, "supported_parameters")
	for _, v := range append(features, params...) {
		switch strings.ToLower(v) {
		case "function-calling", "tools", "tool_choice":
			addFeature(&c.Features, FeatureToolCalling)
			provider = true
		case "structured-outputs", "response_format":
			addFeature(&c.Features, FeatureStructuredOutput)
			if protocol == ProtocolAnthropic {
				c.StructuredOutputStrategies = []StructuredOutputStrategy{StructuredOutputAnthropicOutputConfig}
			} else {
				c.StructuredOutputStrategies = []StructuredOutputStrategy{StructuredOutputOpenAIJSONSchema}
			}
			provider = true
		}
	}
	request := stringsField(inference, "request_modality")
	response := stringsField(inference, "response_modality")
	if len(request) == 0 {
		request = stringsField(arch, "input_modalities")
	}
	if len(response) == 0 {
		response = stringsField(arch, "output_modalities")
	}
	if len(request) > 0 {
		c.InputModalities = nil
		for _, v := range request {
			addModality(&c.InputModalities, v)
		}
		provider = true
	}
	if len(response) > 0 {
		c.OutputModalities = nil
		for _, v := range response {
			addModality(&c.OutputModalities, v)
		}
		provider = true
	}
	for _, modality := range c.InputModalities {
		if modality == ModalityImage {
			addFeature(&c.Features, FeatureVision)
		}
	}
	if len(c.InputModalities) == 0 {
		c.InputModalities = []Modality{ModalityText}
	}
	if len(c.OutputModalities) == 0 {
		c.OutputModalities = []Modality{ModalityText}
	}
	if t == ModelTypeChat {
		if len(c.Features) == 0 {
			c.Features = []Feature{FeatureStreaming}
		}
		if len(c.StructuredOutputStrategies) == 0 {
			for _, v := range c.Features {
				if v == FeatureStructuredOutput {
					if protocol == ProtocolAnthropic {
						c.StructuredOutputStrategies = []StructuredOutputStrategy{StructuredOutputAnthropicOutputConfig}
					} else {
						c.StructuredOutputStrategies = []StructuredOutputStrategy{StructuredOutputOpenAIJSONSchema}
					}
				}
			}
		}
	}
	if provider {
		source = MetadataProviderAPI
	}
	return RemoteModel{ID: id, DisplayName: name, SuggestedType: t, SuggestedCapabilities: c, SuggestedLimits: l, MetadataConfirmed: provider, MetadataSource: source}
}
