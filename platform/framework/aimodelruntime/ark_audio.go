package aimodelruntime

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

type ArkAudioAdapter struct{ client HTTPClient }
type ArkSpeechAdapter struct{ client HTTPClient }

func NewArkAudioAdapter(client HTTPClient) *ArkAudioAdapter {
	return &ArkAudioAdapter{audioHTTPClient(client)}
}
func NewArkSpeechAdapter(client HTTPClient) *ArkSpeechAdapter {
	return &ArkSpeechAdapter{audioHTTPClient(client)}
}

const speakerPattern = `[a-zA-Z0-9_-]{1,255}$`

var speakerURI = regexp.MustCompile("^speaker://" + speakerPattern)
var speakerID = regexp.MustCompile("^" + speakerPattern)

func (a *ArkSpeechAdapter) Generate(ctx context.Context, in SpeechAdapterRequest) (*SpeechGenerateResponse, error) {
	r := in.Request
	if !speakerID.MatchString(r.Voice) {
		return nil, audioParameter(audioRejection(ArkVoiceList))
	}
	if r.Language != "" {
		return nil, audioParameter("方舟不支持 language 参数，请在文本中指定语言。")
	}
	return generateArkAudio(ctx, a.client, in.Model, AudioGenerateRequest{
		ModelAlias: r.ModelAlias, Prompt: r.Text, Instruction: r.Instruction, OutputFormat: r.OutputFormat, SampleRate: r.SampleRate, SpeechRate: r.SpeechRate, LoudnessRate: r.LoudnessRate, PitchRate: r.PitchRate,
	}, r.Voice)
}

func (a *ArkAudioAdapter) Generate(ctx context.Context, in AudioAdapterRequest) (*AudioGenerateResponse, error) {
	voice := ""
	if in.Request.Voice != "" {
		var ok bool
		voice, ok = strings.CutPrefix(in.Request.Voice, "speaker://")
		if !ok || !speakerID.MatchString(voice) {
			return nil, audioParameter(audioRejection(ArkVoiceList))
		}
	}
	return generateArkAudio(ctx, a.client, in.Model, in.Request, voice)
}

type arkAudioConfig struct {
	SampleRate   int `json:"sample_rate,omitempty"`
	SpeechRate   int `json:"speech_rate,omitempty"`
	LoudnessRate int `json:"loudness_rate,omitempty"`
	PitchRate    int `json:"pitch_rate,omitempty"`
}

func generateArkAudio(ctx context.Context, client HTTPClient, m *aimodel.ResolvedModel, r AudioGenerateRequest, voice string) (*AudioGenerateResponse, error) {
	if m == nil || strings.TrimSpace(m.RemoteModelID) == "" {
		return nil, audioParameter("请配置方舟音频模型。")
	}
	if strings.TrimSpace(m.Credential) == "" {
		return nil, &RuntimeError{Category: ErrorAuthenticationFailed, Stage: "resolve", Message: "请配置方舟 API Key。"}
	}
	base := strings.TrimSpace(m.BaseURL)
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, audioParameter("请配置含 /api/v3 的方舟 HTTPS 端点。")
	}
	if strings.TrimSpace(r.Prompt) == "" || !utf8.ValidString(r.Prompt) || utf8.RuneCountInString(r.Prompt) > 10000 {
		return nil, audioParameter("方舟音频文本须为 1 至 10000 个字符。")
	}
	if err := ValidateAudioInstruction(r.Instruction); err != nil {
		return nil, err
	}
	if r.OutputFormat == "" {
		r.OutputFormat = "wav"
	}
	mediaType := map[string]string{"wav": "audio/wav", "mp3": "audio/mpeg", "pcm": "audio/pcm", "ogg_opus": "audio/ogg"}[r.OutputFormat]
	if mediaType == "" || r.SampleRate < 0 || r.OutputFormat == "ogg_opus" && r.SampleRate != 0 && r.SampleRate != 48000 {
		return nil, audioParameter("输出格式支持 wav、mp3、pcm 或 ogg_opus，ogg_opus 仅支持 48000 Hz。")
	}
	if r.SpeechRate < -50 || r.SpeechRate > 100 || r.LoudnessRate < -50 || r.LoudnessRate > 100 || r.PitchRate < -12 || r.PitchRate > 12 {
		return nil, audioParameter("语速与响度范围为 -50 至 100，音调范围为 -12 至 12。")
	}
	voiceList := ""
	content := []any{map[string]string{"type": "text", "text": r.Prompt}}
	if voice != "" {
		voiceList = ArkVoiceList
		content = append(content, map[string]any{"type": "audio_url", "audio_url": map[string]string{"url": "speaker://" + voice}, "role": "reference_audio"})
	}
	payload := map[string]any{"model": m.RemoteModelID, "content": content, "output_format": r.OutputFormat}
	if r.Instruction != "" {
		payload["instructions"] = r.Instruction
	}
	cfg := arkAudioConfig{SampleRate: r.SampleRate, SpeechRate: r.SpeechRate, LoudnessRate: r.LoudnessRate, PitchRate: r.PitchRate}
	if cfg != (arkAudioConfig{}) {
		payload["audio_config"] = cfg
	}
	var result struct {
		ID      string    `json:"id"`
		Error   *struct{} `json:"error"`
		Content struct {
			Audios []struct {
				URL string `json:"url"`
			} `json:"audios"`
		} `json:"content"`
		Usage struct {
			DurationMS *int64 `json:"duration_ms"`
		} `json:"usage"`
	}
	if err := postAudio(ctx, client, endpoint(base, "/contents/generations"), m.Credential, voiceList, payload, &result); err != nil {
		return nil, err
	}
	if result.Error != nil {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "provider", Message: audioRejection(voiceList)}
	}
	if len(result.Content.Audios) == 0 {
		return nil, audioMismatch("response")
	}
	return fetchAudio(ctx, client, m, r.ModelAlias, result.Content.Audios[0].URL, mediaType, result.ID, Usage{AudioDurationMS: result.Usage.DurationMS, Reported: result.Usage.DurationMS != nil})
}
