package audiogeneration

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/internal/audiooutput"
)

const (
	ToolID     = "builtin:audio.generate"
	TaskType   = rt.AudioGenerationTaskType
	SettingKey = rt.DefaultAudioModelSettingKey
	ActionID   = "ai.audio_generate"
)

type Parameters struct {
	Instruction  string `json:"instruction,omitempty" validate:"omitempty,max=600" description:"自然语言控制情感、语速、风格或方言，平台最多 600 个 Unicode 字符。百炼 Qwen-Audio-TTS 与方舟支持；旧百炼 Qwen3-TTS 忽略并正常生成。"`
	Prompt       string `json:"prompt" validate:"required" description:"描述声音场景、台词或音乐，最多 10000 个字符。"`
	Voice        string `json:"voice,omitempty" validate:"omitempty" description:"可选方舟豆包 TTS 2.0 预置音色（speaker:// ID）https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1 百炼系统音色请改用语音合成 https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u"`
	OutputFormat string `json:"output_format,omitempty" validate:"omitempty,oneof=wav mp3 ogg_opus" description:"wav、mp3 或 ogg_opus。"`
	SampleRate   int    `json:"sample_rate,omitempty" validate:"omitempty,min=1" description:"采样率 Hz，ogg_opus 仅支持 48000。"`
}
type Input struct {
	Parameters
	Async bool `json:"async,omitempty" description:"默认等待，长音频建议传 true。"`
}
type Request struct {
	Parameters
	WaiveConfirmation bool `json:"waive_confirmation" validate:"required" description:"必须显式传 true，授权本次付费调用。"`
}

func (in Input) Detached() bool { return in.Async }
func (in Input) ValidationMessage() string {
	if err := rt.ValidateAudioInstruction(in.Instruction); err != nil {
		return err.Error()
	}
	if strings.TrimSpace(in.Prompt) == "" || utf8.RuneCountInString(in.Prompt) > 10000 {
		return "音频生成须输入 1 至 10000 个字符，请精简声音描述。"
	}
	if in.OutputFormat != "" && in.OutputFormat != "wav" && in.OutputFormat != "mp3" && in.OutputFormat != "ogg_opus" {
		return "音频附件仅支持 wav、mp3 或 ogg_opus。"
	}
	if in.SampleRate < 0 || in.OutputFormat == "ogg_opus" && in.SampleRate != 0 && in.SampleRate != 48000 {
		return "采样率须为正数，ogg_opus 仅支持 48000 Hz。"
	}
	return ""
}

type Slot struct{ audiooutput.Slot[Input] }

func New(settings *setting.Provider, runtime rt.AudioRuntime) *Slot {
	s := &Slot{audiooutput.Slot[Input]{Settings: settings, SettingKey: SettingKey, TaskType: TaskType, Name: strings.TrimPrefix(ToolID, "builtin:"), Title: "音频生成", Label: "音频", Description: "根据声音场景、台词或音乐描述生成音频，可用 instruction 控制情感、语速、风格或方言。长音频（分钟级）建议 async=true 后台生成。"}}
	if runtime != nil {
		s.Generate = func(ctx context.Context, alias string, in Input) (*rt.AudioGenerateResponse, error) {
			return runtime.GenerateAudio(ctx, rt.AudioGenerateRequest{ModelAlias: alias, Prompt: in.Prompt, Voice: in.Voice, Instruction: in.Instruction, OutputFormat: in.OutputFormat, SampleRate: in.SampleRate})
		}
	}
	return s
}
func (s *Slot) Action(save audiooutput.Save) action.Action {
	return audiooutput.Action(&s.Slot, ActionID, "/api/v1/ai/audio/generate", save, func(r Request) Input { return Input{Parameters: r.Parameters} })
}
