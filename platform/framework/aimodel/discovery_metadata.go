package aimodel

import (
	"context"
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	MetadataOpenRouter = "openrouter"
	MetadataLiteLLM    = "litellm"
	MetadataManual     = "manual"
)

//go:embed catalog/litellm.json
var liteLLMFiles embed.FS

type catalogModel struct {
	ID            string `json:"id"`
	ContextLength int64  `json:"context_length"`
	TopProvider   struct {
		MaxCompletionTokens int64 `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Architecture struct {
		Input  []string `json:"input_modalities"`
		Output []string `json:"output_modalities"`
	} `json:"architecture"`
	Parameters []string `json:"supported_parameters"`
}

type liteLLMModel struct {
	Mode                    string `json:"mode"`
	MaxInputTokens          int64  `json:"max_input_tokens"`
	MaxTokens               int64  `json:"max_tokens"`
	MaxOutputTokens         int64  `json:"max_output_tokens"`
	SupportsVision          bool   `json:"supports_vision"`
	SupportsVideoInput      bool   `json:"supports_video_input"`
	SupportsFunctionCalling bool   `json:"supports_function_calling"`
	SupportsToolChoice      bool   `json:"supports_tool_choice"`
	SupportsResponseSchema  bool   `json:"supports_response_schema"`
	SupportsReasoning       bool   `json:"supports_reasoning"`
}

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
	case strings.Contains(name, "seedance"), strings.Contains(name, "wan2.7"), strings.Contains(name, "-t2v"), strings.Contains(name, "-i2v"):
		return ModelTypeVideo
	case strings.Contains(name, "t2i"), strings.Contains(name, "image-gen"), strings.Contains(name, "dall-e"):
		return ModelTypeImage
	default:
		return ModelTypeChat
	}
}

func normalizeModelID(id string) string {
	return strings.NewReplacer(".", "-", "_", "-").Replace(strings.ToLower(strings.TrimSpace(id)))
}
func modelSuffix(id string) string {
	parts := strings.Split(id, "/")
	return normalizeModelID(parts[len(parts)-1])
}

func providerFamilies(code, endpoint string) []string {
	host := ""
	if u, err := url.Parse(endpoint); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	identity := strings.ToLower(code + " " + host)
	switch {
	case strings.Contains(identity, "dashscope"), strings.Contains(identity, "aliyun"), strings.Contains(identity, "bailian"), strings.Contains(identity, "qwen"):
		return []string{"qwen", "dashscope"}
	case strings.Contains(identity, "zhipu"), strings.Contains(identity, "bigmodel"), strings.Contains(identity, "z-ai"), strings.Contains(identity, "zai"):
		return []string{"z-ai", "zai"}
	case strings.Contains(identity, "moonshot"), strings.Contains(identity, "kimi"):
		return []string{"moonshotai", "moonshot"}
	case strings.Contains(identity, "anthropic"):
		return []string{"anthropic"}
	case strings.Contains(identity, "openai"):
		return []string{"openai"}
	default:
		return nil
	}
}

func selectOpenRouter(id string, families []string, models []catalogModel) (catalogModel, bool) {
	normalized := modelSuffix(id)
	var candidates []catalogModel
	for _, model := range models {
		if modelSuffix(model.ID) == normalized {
			candidates = append(candidates, model)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	if len(candidates) > 1 {
		for _, family := range families {
			var matching []catalogModel
			for _, model := range candidates {
				if strings.EqualFold(strings.Split(model.ID, "/")[0], family) {
					matching = append(matching, model)
				}
			}
			if len(matching) == 1 {
				return matching[0], true
			}
			if len(matching) > 1 {
				return catalogModel{}, false
			}
		}
	}
	return catalogModel{}, false
}

func (a *HTTPDiscoveryAdapter) openRouterCatalog(ctx context.Context) []catalogModel {
	a.catalogMu.Lock()
	defer a.catalogMu.Unlock()
	if time.Since(a.catalogAt) < 5*time.Minute {
		return a.catalog
	}
	a.catalogAt = time.Now()
	requestCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(requestCtx, http.MethodGet, "https://openrouter.ai/api/v1/models", nil)
	resp, err := a.Client.Do(req)
	if err != nil {
		return a.catalog
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return a.catalog
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil || len(body) > 8<<20 {
		return a.catalog
	}
	var page struct {
		Data []catalogModel `json:"data"`
	}
	if json.Unmarshal(body, &page) != nil || len(page.Data) == 0 || len(page.Data) > 10000 {
		return a.catalog
	}
	a.catalog = page.Data
	return a.catalog
}

var liteLLMOnce sync.Once
var liteLLMCache map[string]liteLLMModel

func liteLLMSnapshot() map[string]liteLLMModel {
	liteLLMOnce.Do(func() {
		data, err := liteLLMFiles.ReadFile("catalog/litellm.json")
		if err != nil {
			return
		}
		var entries map[string]json.RawMessage
		if json.Unmarshal(data, &entries) != nil {
			return
		}
		models := make(map[string]liteLLMModel, len(entries))
		for key, raw := range entries {
			var model liteLLMModel
			if json.Unmarshal(raw, &model) == nil {
				models[key] = model
			}
		}
		liteLLMCache = models
	})
	return liteLLMCache
}

func selectLiteLLM(id string, families []string, models map[string]liteLLMModel) (liteLLMModel, bool) {
	normalized := modelSuffix(id)
	for _, family := range families {
		var found liteLLMModel
		count := 0
		for key, value := range models {
			if strings.EqualFold(strings.Split(key, "/")[0], family) && modelSuffix(key) == normalized {
				found = value
				count++
			}
		}
		if count == 1 {
			return found, true
		}
		if count > 1 {
			return liteLLMModel{}, false
		}
	}
	if value, ok := models[id]; ok {
		return value, true
	}
	var found liteLLMModel
	count := 0
	for key, value := range models {
		if !strings.Contains(key, "/") && normalizeModelID(key) == normalized {
			found = value
			count++
		}
	}
	return found, count == 1
}

func addModality(dst *[]Modality, raw string) {
	var value Modality
	switch strings.ToLower(raw) {
	case "text":
		value = ModalityText
	case "image":
		value = ModalityImage
	case "audio":
		value = ModalityAudio
	case "video":
		value = ModalityVideo
	case "file":
		value = ModalityFile
	default:
		return
	}
	for _, old := range *dst {
		if old == value {
			return
		}
	}
	*dst = append(*dst, value)
}
func addFeature(dst *[]Feature, value Feature) {
	for _, old := range *dst {
		if old == value {
			return
		}
	}
	*dst = append(*dst, value)
}
func baseCapabilities(t ModelType) Capabilities {
	c := Capabilities{InputModalities: []Modality{ModalityText}, OutputModalities: []Modality{ModalityText}, Features: []Feature{}}
	switch t {
	case ModelTypeChat:
		addFeature(&c.Features, FeatureStreaming)
	case ModelTypeEmbedding:
		addFeature(&c.Features, FeatureEmbeddings)
	case ModelTypeImage:
		c.OutputModalities = []Modality{ModalityImage}
		addFeature(&c.Features, FeatureImageGeneration)
	case ModelTypeVideo:
		c.OutputModalities = []Modality{ModalityVideo}
		addFeature(&c.Features, FeatureVideoGeneration)
	case ModelTypeSpeech:
		c.OutputModalities = []Modality{ModalityAudio}
		addFeature(&c.Features, FeatureSpeechSynthesis)
	case ModelTypeAudio:
		c.OutputModalities = []Modality{ModalityAudio}
		addFeature(&c.Features, FeatureAudioGeneration)
	case ModelTypeTranscription:
		c.InputModalities = []Modality{ModalityAudio}
		addFeature(&c.Features, FeatureAudioInput)
	}
	return c
}
func setStructured(c *Capabilities, protocol string) {
	addFeature(&c.Features, FeatureStructuredOutput)
	if protocol == ProtocolAnthropic {
		c.StructuredOutputStrategies = []StructuredOutputStrategy{StructuredOutputAnthropicOutputConfig}
	} else {
		c.StructuredOutputStrategies = []StructuredOutputStrategy{StructuredOutputOpenAIJSONSchema}
	}
}
func fromOpenRouter(id, protocol string, model catalogModel) RemoteModel {
	t := modelTypeFromName(id)
	c := baseCapabilities(t)
	if len(model.Architecture.Input) > 0 {
		c.InputModalities = nil
		for _, raw := range model.Architecture.Input {
			addModality(&c.InputModalities, raw)
		}
	}
	if len(model.Architecture.Output) > 0 {
		c.OutputModalities = nil
		for _, raw := range model.Architecture.Output {
			addModality(&c.OutputModalities, raw)
		}
	}
	for _, modality := range c.InputModalities {
		if modality == ModalityImage {
			addFeature(&c.Features, FeatureVision)
		}
	}
	for _, parameter := range model.Parameters {
		switch parameter {
		case "tools", "tool_choice":
			addFeature(&c.Features, FeatureToolCalling)
		case "structured_outputs", "response_format":
			setStructured(&c, protocol)
		case "reasoning", "include_reasoning":
			addFeature(&c.Features, FeatureReasoning)
		}
	}
	return RemoteModel{ID: id, DisplayName: id, SuggestedType: t, SuggestedCapabilities: c,
		SuggestedLimits: Limits{ContextWindow: model.ContextLength, MaxOutputTokens: model.TopProvider.MaxCompletionTokens},
		MetadataSource:  MetadataOpenRouter, MetadataConfirmed: true}
}
func fromLiteLLM(id, protocol string, model liteLLMModel) RemoteModel {
	t := modelTypeFromName(id)
	switch model.Mode {
	case "chat":
		t = ModelTypeChat
	case "embedding":
		t = ModelTypeEmbedding
	case "rerank":
		t = ModelTypeRerank
	case "image_generation":
		t = ModelTypeImage
	case "audio_speech", "audio_generation", "text_to_speech":
		t = ModelTypeSpeech
	case "audio_transcription", "speech_to_text":
		t = ModelTypeTranscription
	}
	c := baseCapabilities(t)
	if model.SupportsVision {
		addModality(&c.InputModalities, "image")
		addFeature(&c.Features, FeatureVision)
	}
	if model.SupportsVideoInput {
		addModality(&c.InputModalities, "video")
	}
	if model.SupportsFunctionCalling || model.SupportsToolChoice {
		addFeature(&c.Features, FeatureToolCalling)
	}
	if model.SupportsResponseSchema {
		setStructured(&c, protocol)
	}
	if model.SupportsReasoning {
		addFeature(&c.Features, FeatureReasoning)
	}
	context := model.MaxInputTokens
	if context == 0 {
		context = model.MaxTokens
	}
	return RemoteModel{ID: id, DisplayName: id, SuggestedType: t, SuggestedCapabilities: c,
		SuggestedLimits: Limits{ContextWindow: context, MaxOutputTokens: model.MaxOutputTokens},
		MetadataSource:  MetadataLiteLLM, MetadataConfirmed: true}
}
func usableMetadata(model RemoteModel) bool {
	if model.SuggestedType == ModelTypeChat {
		_, err := ResolveContextBudget(model.SuggestedLimits)
		return err == nil
	}
	return model.SuggestedType != ""
}
func resolveCatalogModel(id, protocol, code, endpoint string, live []catalogModel, snapshot map[string]liteLLMModel) RemoteModel {
	families := providerFamilies(code, endpoint)
	if model, ok := selectOpenRouter(id, families, live); ok {
		result := fromOpenRouter(id, protocol, model)
		if usableMetadata(result) {
			return result
		}
	}
	if model, ok := selectLiteLLM(id, families, snapshot); ok {
		// The snapshot has no video output field. Do not infer confirmed
		// generation capabilities from a name or input-video flag.
		if modelTypeFromName(id) != ModelTypeVideo {
			result := fromLiteLLM(id, protocol, model)
			if usableMetadata(result) {
				return result
			}
		}
	}
	return RemoteModel{ID: id, DisplayName: id, SuggestedType: modelTypeFromName(id),
		SuggestedCapabilities: Capabilities{InputModalities: []Modality{}, OutputModalities: []Modality{}, Features: []Feature{}},
		MetadataSource:        "", MetadataConfirmed: false}
}
