package aimodel

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	ProtocolOpenAI              = "openai"
	ProtocolAnthropic           = "anthropic"
	ProtocolOpenAICompatible    = "openai_compatible"
	ProtocolOpenRouterImage     = "openrouter_image"
	ProtocolBailianTTS          = "bailian_tts"
	ProtocolBailianQwenAudioTTS = "bailian_qwen_audio_tts"
	ProtocolArkAudio            = "ark_audio"
	ProtocolArkVideo            = "ark_video"
	ProtocolDashScopeVideo      = "dashscope_video"
)

var protocolPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

type ConfigField struct {
	Key      string `json:"key" title:"键"`
	Type     string `json:"type" title:"类型"`
	Required bool   `json:"required" title:"必需"`
}
type ProviderType struct {
	ModelTypes     []ModelType   `json:"model_types" title:"可用模型类型"`
	Protocol       string        `json:"protocol" title:"协议"`
	Name           string        `json:"name" title:"名称"`
	ConfigSchema   []ConfigField `json:"config_schema" title:"配置字段" nullable:"true"`
	ModelDiscovery bool          `json:"model_discovery" title:"支持模型发现"`
	Capabilities   Capabilities  `json:"capabilities" title:"能力"`
}
type ProviderTypeRegistry struct {
	mu     sync.RWMutex
	values map[string]ProviderType
}

func NewProviderTypeRegistry() *ProviderTypeRegistry {
	return &ProviderTypeRegistry{values: map[string]ProviderType{}}
}
func (r *ProviderTypeRegistry) Register(v ProviderType) error {
	v.Protocol = strings.TrimSpace(v.Protocol)
	v.Name = strings.TrimSpace(v.Name)
	if !protocolPattern.MatchString(v.Protocol) || v.Name == "" {
		return fmt.Errorf("invalid provider type")
	}
	if err := v.Capabilities.Validate(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, f := range v.ConfigSchema {
		if !protocolPattern.MatchString(f.Key) || (f.Type != "string" && f.Type != "boolean" && f.Type != "number") || seen[f.Key] {
			return fmt.Errorf("invalid config schema field: %s", f.Key)
		}
		seen[f.Key] = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.values[v.Protocol]; ok {
		return fmt.Errorf("provider type already registered: %s", v.Protocol)
	}
	v.ModelTypes = deploymentTypes(v)
	r.values[v.Protocol] = v
	return nil
}
func (r *ProviderTypeRegistry) Get(protocol string) (ProviderType, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.values[protocol]
	return v, ok
}
func (r *ProviderTypeRegistry) List() []ProviderType {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ProviderType, 0, len(r.values))
	for _, v := range r.values {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Protocol < out[j].Protocol })
	return out
}

func RegisterBuiltinProviderTypes(r *ProviderTypeRegistry) error {
	chat := Capabilities{InputModalities: []Modality{ModalityText, ModalityImage, ModalityAudio, ModalityFile}, OutputModalities: []Modality{ModalityText, ModalityImage, ModalityAudio}, Features: []Feature{FeatureStreaming, FeatureToolCalling, FeatureParallelToolCalls, FeatureStructuredOutput, FeatureVision, FeatureReasoning, FeatureEmbeddings, FeatureImageGeneration, FeatureAudioInput, FeatureAudioOutput}}
	compatible := Capabilities{InputModalities: []Modality{ModalityText, ModalityImage}, OutputModalities: []Modality{ModalityText, ModalityImage}, Features: []Feature{FeatureStreaming, FeatureToolCalling, FeatureStructuredOutput, FeatureVision, FeatureReasoning, FeatureEmbeddings, FeatureImageGeneration}}
	image := Capabilities{InputModalities: []Modality{ModalityText, ModalityImage}, OutputModalities: []Modality{ModalityImage}, Features: []Feature{FeatureImageGeneration}}
	video := Capabilities{InputModalities: []Modality{ModalityText, ModalityImage}, OutputModalities: []Modality{ModalityVideo}, Features: []Feature{FeatureVideoGeneration}}
	arkVideo := ProviderType{Protocol: ProtocolArkVideo, Name: "Ark Seedance Video", ConfigSchema: []ConfigField{{Key: "video_profile", Type: "string"}, {Key: "video_model_family", Type: "string"}}, Capabilities: video}
	for _, v := range []ProviderType{
		{Protocol: ProtocolOpenAI, Name: "OpenAI", ModelDiscovery: true, Capabilities: chat},
		{Protocol: ProtocolAnthropic, Name: "Anthropic", ModelDiscovery: true, Capabilities: Capabilities{InputModalities: []Modality{ModalityText, ModalityImage}, OutputModalities: []Modality{ModalityText}, Features: []Feature{FeatureStreaming, FeatureToolCalling, FeatureStructuredOutput, FeatureVision, FeatureReasoning}}},
		{Protocol: ProtocolOpenAICompatible, Name: "OpenAI Compatible", ConfigSchema: []ConfigField{{Key: "models_path", Type: "string"}}, ModelDiscovery: true, Capabilities: compatible},
		{Protocol: ProtocolOpenRouterImage, Name: "OpenRouter Image API", ModelDiscovery: true, Capabilities: image},
		{Protocol: ProtocolDashScopeVideo, Name: "DashScope Video (wan2.7)", Capabilities: video},
		arkVideo,
		{Protocol: ProtocolBailianTTS, Name: "百炼 Qwen-TTS", Capabilities: Capabilities{InputModalities: []Modality{ModalityText}, OutputModalities: []Modality{ModalityAudio}, Features: []Feature{FeatureSpeechSynthesis}}},
		// 百炼官方推荐的新一代语音合成契约（SpeechSynthesizer 端点），与 Qwen-TTS 的 multimodal-generation 端点互不兼容。
		{Protocol: ProtocolBailianQwenAudioTTS, Name: "百炼 Qwen-Audio-TTS（推荐）", Capabilities: Capabilities{InputModalities: []Modality{ModalityText}, OutputModalities: []Modality{ModalityAudio}, Features: []Feature{FeatureSpeechSynthesis}}},
		{Protocol: ProtocolArkAudio, Name: "Ark Seed-Audio", Capabilities: Capabilities{InputModalities: []Modality{ModalityText, ModalityAudio}, OutputModalities: []Modality{ModalityAudio}, Features: []Feature{FeatureSpeechSynthesis, FeatureAudioGeneration}}},
	} {
		if err := r.Register(v); err != nil {
			return err
		}
	}
	return nil
}
