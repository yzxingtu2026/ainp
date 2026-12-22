package aimodelruntime

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

const (
	BailianVoiceList             = "https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u"
	BailianQwenAudioVoiceList    = "https://help.aliyun.com/zh/model-studio/qwen-audio-tts-voice-list"
	ArkVoiceList                 = "https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1"
	BailianSpeechTagDoc          = "https://docs.bailian.console.aliyun.com/zh/model-studio/realtime-tts-user-guide.md"
	ArkSpeechTagDoc              = "https://docs.volcengine.com/docs/zh/doubao-voice/audio-emotion-tag-inline-best-practices.md"
	DefaultSpeechModelSettingKey = "ai.default_speech_model"
	DefaultAudioModelSettingKey  = "ai.default_audio_model"
	AudioTimeoutSettingKey       = "ai.audio_request_timeout_seconds"
	DefaultAudioTimeoutMS        = 300000
	MinAudioTimeoutSeconds       = 30
	MaxAudioTimeoutSeconds       = 1800
	// MaxAudioInstructionCharacters is a platform bound, not a provider-advertised limit.
	MaxAudioInstructionCharacters = 600
)

func AudioTimeoutMS(ctx context.Context, provider *setting.Provider, tenant string) int64 {
	if provider != nil && tenant != "" {
		if effective, err := provider.Get(ctx, tenant, AudioTimeoutSettingKey); err == nil {
			seconds, ok := effective.Values["timeout_seconds"].(float64)
			if ok && seconds >= MinAudioTimeoutSeconds && seconds <= MaxAudioTimeoutSeconds && seconds == float64(int(seconds)) {
				return int64(seconds) * 1000
			}
		}
	}
	return DefaultAudioTimeoutMS
}

type SpeechGenerateRequest struct {
	ModelAlias string `json:"model_alias"`
	Text       string `json:"text"`
	// Voice is the provider's preset name or ID, without speaker://.
	// 百炼 https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u
	// 百炼 Qwen-Audio-TTS https://help.aliyun.com/zh/model-studio/qwen-audio-tts-voice-list
	// 方舟 https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1
	Voice        string            `json:"voice" description:"预置音色名或 ID。百炼 https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u 百炼 Qwen-Audio-TTS https://help.aliyun.com/zh/model-studio/qwen-audio-tts-voice-list 方舟 https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1"`
	Language     string            `json:"language,omitempty"`
	Instruction  string            `json:"instruction,omitempty" description:"自然语言控制情感、语速、风格或方言，平台最多 600 个 Unicode 字符；旧百炼 Qwen3-TTS 忽略。"`
	OutputFormat string            `json:"output_format,omitempty"`
	SampleRate   int               `json:"sample_rate,omitempty"`
	SpeechRate   int               `json:"speech_rate,omitempty"`
	LoudnessRate int               `json:"loudness_rate,omitempty"`
	PitchRate    int               `json:"pitch_rate,omitempty"`
	TimeoutMS    int64             `json:"timeout_ms,omitempty"`
	Target       *GenerationTarget `json:"-"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// AudioGenerateRequest accepts a text prompt and an optional preset speaker URI, never an attachment.
type AudioGenerateRequest struct {
	// Voice is an optional Ark speaker://ID. 方舟 https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1
	// 百炼 https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u
	Voice        string            `json:"voice,omitempty" description:"方舟 speaker://ID https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1 百炼语音合成 https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u"`
	ModelAlias   string            `json:"model_alias"`
	Prompt       string            `json:"prompt"`
	Instruction  string            `json:"instruction,omitempty" description:"自然语言控制情感、语速、风格或方言，平台最多 600 个 Unicode 字符；旧百炼 Qwen3-TTS 忽略。"`
	OutputFormat string            `json:"output_format,omitempty"`
	SampleRate   int               `json:"sample_rate,omitempty"`
	SpeechRate   int               `json:"speech_rate,omitempty"`
	LoudnessRate int               `json:"loudness_rate,omitempty"`
	PitchRate    int               `json:"pitch_rate,omitempty"`
	TimeoutMS    int64             `json:"timeout_ms,omitempty"`
	Target       *GenerationTarget `json:"-"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

type GeneratedAudio struct {
	Data              []byte `json:"-"`
	MediaType         string `json:"media_type"`
	DurationMS        int64  `json:"duration_ms,omitempty"`
	Characters        int64  `json:"characters,omitempty"`
	ProviderRequestID string `json:"-"`
}

type AudioGenerateResponse struct {
	GeneratedAudio
	Model        ModelSummary `json:"model"`
	Usage        Usage        `json:"usage"`
	InvocationID string       `json:"invocation_id,omitempty"`
}
type SpeechGenerateResponse = AudioGenerateResponse

type SpeechRuntime interface {
	GenerateSpeech(context.Context, SpeechGenerateRequest) (*SpeechGenerateResponse, error)
}
type AudioRuntime interface {
	GenerateAudio(context.Context, AudioGenerateRequest) (*AudioGenerateResponse, error)
}

type SpeechAdapterRequest struct {
	Request SpeechGenerateRequest
	Model   *aimodel.ResolvedModel
}
type AudioAdapterRequest struct {
	Request AudioGenerateRequest
	Model   *aimodel.ResolvedModel
}

type audioAdapter[R any] interface {
	Generate(context.Context, R) (*AudioGenerateResponse, error)
}
type SpeechAdapter = audioAdapter[SpeechAdapterRequest]
type AudioAdapter = audioAdapter[AudioAdapterRequest]
type audioRegistry[R any] struct {
	mu    sync.RWMutex
	items map[string]audioAdapter[R]
}
type SpeechAdapterRegistry = audioRegistry[SpeechAdapterRequest]
type AudioAdapterRegistry = audioRegistry[AudioAdapterRequest]

func NewSpeechAdapterRegistry() *SpeechAdapterRegistry {
	return &SpeechAdapterRegistry{items: map[string]SpeechAdapter{}}
}
func NewAudioAdapterRegistry() *AudioAdapterRegistry {
	return &AudioAdapterRegistry{items: map[string]AudioAdapter{}}
}
func (r *audioRegistry[R]) Register(protocol string, adapter audioAdapter[R]) error {
	if protocol == "" || adapter == nil {
		return fmt.Errorf("protocol and adapter are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[protocol]; ok {
		return fmt.Errorf("adapter already registered: %s", protocol)
	}
	r.items[protocol] = adapter
	return nil
}
func (r *audioRegistry[R]) Get(protocol string) (audioAdapter[R], bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.items[protocol]
	return a, ok
}

// ValidateAudioInstruction validates optional user content without echoing it.
// Legacy Qwen3-TTS deliberately does not call this: it ignores the field.
func ValidateAudioInstruction(value string) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > MaxAudioInstructionCharacters {
		return audioParameter("instruction：自然语言指令须为有效 UTF-8，平台最多 600 个 Unicode 字符。")
	}
	return nil
}

func audioInstructionParameter() GenerationParameter {
	return GenerationParameter{Title: "情感、语速、风格或方言指令（平台最多 600 个 Unicode 字符）", Type: "string", MaxLength: MaxAudioInstructionCharacters}
}

// Inline emotion/language tags are provider-specific lexical hints. The
// platform never parses or validates them; they travel inside text/prompt.
func speechTagParameter(doc string) GenerationParameter {
	return GenerationParameter{Type: "string", Title: "朗读文本，可在 text 内联供应商情绪/富语言标签（如 [excited]、[sad]、[laughing]），标签随 text 原样透传、平台不解析不校验，用错或不支持的标签供应商可能忽略或原样朗读；标签表 " + doc}
}
func audioTagParameter(doc string) GenerationParameter {
	return GenerationParameter{Type: "string", Title: "生成提示词，可在 prompt 内联方舟豆包语音标签（如 [excited]、[sad]、[laughing]），标签随 prompt 原样透传、平台不解析不校验，用错或不支持的标签供应商可能忽略或原样朗读；标签表 " + doc}
}

// AudioSpeakerParameter describes the optional preset reference for workflows.
func AudioSpeakerParameter() GenerationParameter {
	return GenerationParameter{Title: "方舟预置音色", Type: "string", Pattern: speakerURI.String()}
}

func (g *GenerationModel) audio(m *aimodel.ResolvedModel) bool {
	p := g.Parameters
	if m.ModelType == aimodel.ModelTypeSpeech {
		if !aimodel.Satisfies(m.Capabilities, aimodel.SpeechRequirements()) {
			return false
		}
		g.Modes = []GenerationMode{{Title: "语音合成"}}
		if m.Protocol == aimodel.ProtocolBailianTTS || m.Protocol == aimodel.ProtocolBailianQwenAudioTTS {
			if m.Protocol == aimodel.ProtocolBailianQwenAudioTTS || strings.HasPrefix(m.RemoteModelID, "qwen-audio-") {
				p["instruction"] = audioInstructionParameter()
				p["voice"] = GenerationParameter{Title: "百炼音色 " + BailianQwenAudioVoiceList, Type: "string", Pattern: presetName.String(), Default: "longanhuan_v3.1"}
			} else {
				p["voice"] = GenerationParameter{Title: "百炼音色 " + BailianVoiceList, Type: "string", Pattern: presetName.String(), Default: "Cherry"}
			}
			p["language"] = GenerationParameter{Title: "语言", Type: "string", Pattern: presetName.String(), Default: "Auto"}
			p["output_format"] = choice("输出格式", "wav")
			p["text"] = speechTagParameter(BailianSpeechTagDoc)
			return true
		}
		p["voice"] = GenerationParameter{Title: "方舟音色 ID " + ArkVoiceList, Type: "string", Pattern: speakerID.String()}
	} else {
		if !aimodel.Satisfies(m.Capabilities, aimodel.AudioRequirements()) {
			return false
		}
		g.Modes = []GenerationMode{{Title: "文生音频"}}
	}
	if m.Protocol != aimodel.ProtocolArkAudio {
		return false
	}
	if m.ModelType == aimodel.ModelTypeSpeech {
		p["text"] = speechTagParameter(ArkSpeechTagDoc)
	} else {
		p["prompt"] = audioTagParameter(ArkSpeechTagDoc)
	}
	p["instruction"] = audioInstructionParameter()
	p["output_format"] = choice("输出格式", "wav", "mp3", "pcm", "ogg_opus")
	p["sample_rate"] = GenerationParameter{Title: "采样率（Hz）", Type: "integer", Minimum: 1}
	p["speech_rate"] = count("语速", -50, 100)
	p["loudness_rate"] = count("响度", -50, 100)
	p["pitch_rate"] = count("音调", -12, 12)
	return true
}
