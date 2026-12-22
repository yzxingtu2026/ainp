package aimodelruntime

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"
)

var presetName = regexp.MustCompile(`^[^\x00-\x1f\x7f:/]{1,255}$`)

type BailianTTSAdapter struct{ client HTTPClient }

func NewBailianTTSAdapter(client HTTPClient) *BailianTTSAdapter {
	return &BailianTTSAdapter{audioHTTPClient(client)}
}

func (a *BailianTTSAdapter) Generate(ctx context.Context, in SpeechAdapterRequest) (*SpeechGenerateResponse, error) {
	// 暂时按 qwen-audio- 前缀分流：旧协议下部署的 Qwen-Audio-TTS 模型也走新契约。
	if strings.HasPrefix(strings.TrimSpace(in.Model.RemoteModelID), "qwen-audio-") {
		return (&BailianQwenAudioTTSAdapter{client: a.client}).Generate(ctx, in)
	}
	address, err := dashScopeEndpoint(in.Model, "/api/v1/services/aigc/multimodal-generation/generation")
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
	voice := strings.TrimSpace(r.Voice)
	if voice == "" {
		voice = "Cherry"
	}
	if !presetName.MatchString(voice) {
		return nil, audioParameter(audioRejection(BailianVoiceList))
	}
	language := strings.TrimSpace(r.Language)
	if language == "" {
		language = "Auto"
	}
	if !presetName.MatchString(language) {
		return nil, audioParameter("请填写有效的百炼语言名称。")
	}
	payload := map[string]any{"model": in.Model.RemoteModelID, "input": map[string]string{"text": r.Text, "voice": voice, "language_type": language}}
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
	if err := postAudio(ctx, a.client, address, in.Model.Credential, BailianVoiceList, payload, &result); err != nil {
		return nil, err
	}
	if result.Code != "" {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "provider", Message: audioRejection(BailianVoiceList)}
	}
	return fetchAudio(ctx, a.client, in.Model, r.ModelAlias, result.Output.Audio.URL, "audio/wav", result.RequestID, Usage{InputCharacters: result.Usage.Characters, Reported: result.Usage.Characters != nil})
}
