package aimodelruntime

import (
	"context"
	"strings"
	"unicode/utf8"
)

// Qwen-Audio-TTS（qwen-audio-* 系列）走 SpeechSynthesizer 端点，
// 与 Qwen-TTS 的 multimodal-generation 契约互不兼容；format 默认 mp3，必须显式 wav。
type BailianQwenAudioTTSAdapter struct{ client HTTPClient }

func NewBailianQwenAudioTTSAdapter(client HTTPClient) *BailianQwenAudioTTSAdapter {
	return &BailianQwenAudioTTSAdapter{audioHTTPClient(client)}
}

var qwenAudioLanguageHints = map[string]string{
	"chinese": "zh", "english": "en", "japanese": "ja", "korean": "ko",
	"french": "fr", "german": "de", "russian": "ru", "spanish": "es",
	"italian": "it", "portuguese": "pt", "thai": "th", "indonesian": "id",
	"vietnamese": "vi", "malay": "ms", "filipino": "fil", "arabic": "ar",
}

func (a *BailianQwenAudioTTSAdapter) Generate(ctx context.Context, in SpeechAdapterRequest) (*SpeechGenerateResponse, error) {
	address, err := dashScopeEndpoint(in.Model, "/api/v1/services/audio/tts/SpeechSynthesizer")
	if err != nil {
		return nil, err
	}
	r := in.Request
	if strings.TrimSpace(in.Model.RemoteModelID) == "" || strings.TrimSpace(r.Text) == "" || !utf8.ValidString(r.Text) || utf8.RuneCountInString(r.Text) > 600 {
		return nil, audioParameter("请配置百炼语音模型并输入 1 至 600 个字符。")
	}
	if r.OutputFormat != "" && r.OutputFormat != "wav" || r.SampleRate != 0 || r.SpeechRate != 0 || r.LoudnessRate != 0 || r.PitchRate != 0 {
		return nil, audioParameter("百炼语音仅支持默认 WAV 输出，请移除自定义音频配置。")
	}
	if err := ValidateAudioInstruction(r.Instruction); err != nil {
		return nil, err
	}
	voice := strings.TrimSpace(r.Voice)
	if voice == "" {
		voice = "longanhuan_v3.1"
	}
	if !presetName.MatchString(voice) {
		return nil, audioParameter(audioRejection(BailianQwenAudioVoiceList))
	}
	input := map[string]any{"text": r.Text, "voice": voice, "format": "wav", "sample_rate": 24000}
	if r.Instruction != "" {
		input["instruction"] = r.Instruction
	}
	if hint := qwenAudioLanguageHint(r.Language); hint != "" {
		input["language_hints"] = []string{hint}
	}
	payload := map[string]any{"model": in.Model.RemoteModelID, "input": input}
	var result struct {
		RequestID string `json:"request_id"`
		Code      string `json:"code"`
		Output    struct {
			Audio struct {
				URL string `json:"url"`
			} `json:"audio"`
		} `json:"output"`
		Usage struct {
			Characters *int64 `json:"characters"`
		} `json:"usage"`
	}
	if err := postAudio(ctx, a.client, address, in.Model.Credential, BailianQwenAudioVoiceList, payload, &result); err != nil {
		return nil, err
	}
	if result.Code != "" {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "provider", Message: audioRejection(BailianQwenAudioVoiceList)}
	}
	return fetchAudio(ctx, a.client, in.Model, r.ModelAlias, result.Output.Audio.URL, "audio/wav", result.RequestID, Usage{InputCharacters: result.Usage.Characters, Reported: result.Usage.Characters != nil})
}

// 语言名或语言代码统一映射为 language_hints 代码；Auto 与未知值交给模型自动判断。
func qwenAudioLanguageHint(language string) string {
	value := strings.ToLower(strings.TrimSpace(language))
	if value == "" || value == "auto" {
		return ""
	}
	if code, ok := qwenAudioLanguageHints[value]; ok {
		return code
	}
	for _, code := range qwenAudioLanguageHints {
		if value == code {
			return code
		}
	}
	return ""
}
