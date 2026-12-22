package speechsynthesis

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
	ToolID     = "builtin:speech.synthesize"
	TaskType   = rt.SpeechGenerationTaskType
	SettingKey = rt.DefaultSpeechModelSettingKey
	ActionID   = "ai.speech_synthesize"
)

type Parameters struct {
	Instruction  string `json:"instruction,omitempty" validate:"omitempty,max=600" description:"自然语言控制情感、语速、风格或方言，平台最多 600 个 Unicode 字符。百炼 Qwen-Audio-TTS 与方舟支持；旧百炼 Qwen3-TTS 忽略并正常生成。"`
	Text         string `json:"text" validate:"required" description:"要朗读的文本，最多 600 个字符，超长请分段。可在 text 内联供应商情绪/富语言标签（如 [excited]、[sad]、[laughing]），标签随 text 原样透传、平台不解析不校验，用错或不支持的标签供应商可能忽略或原样朗读。百炼标签表 https://docs.bailian.console.aliyun.com/zh/model-studio/realtime-tts-user-guide.md 方舟标签表 https://docs.volcengine.com/docs/zh/doubao-voice/audio-emotion-tag-inline-best-practices.md"`
	Voice        string `json:"voice" validate:"required" description:"供应商预置音色名或裸 ID。百炼系统音色 https://help.aliyun.com/zh/model-studio/non-realtime-tts-user-guide#bac280ddf5a1u 方舟豆包 TTS 2.0 音色（speaker:// ID，只填 ID）https://docs.volcengine.com/docs/DoubaoVoice/Tonelist-1"`
	Language     string `json:"language,omitempty" validate:"omitempty" description:"百炼语言名称，方舟请省略。"`
	OutputFormat string `json:"output_format,omitempty" validate:"omitempty,oneof=wav mp3" description:"wav 或 mp3，百炼仅支持 wav。"`
}
type Input struct {
	Parameters
	Async bool `json:"async,omitempty" description:"默认等待，后台合成时传 true。"`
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
	if strings.TrimSpace(in.Text) == "" || utf8.RuneCountInString(in.Text) > 600 {
		return "语音合成须输入 1 至 600 个字符，超长请分段合成。"
	}
	if strings.TrimSpace(in.Voice) == "" {
		return "请选择预置音色。百炼 " + rt.BailianVoiceList + " 方舟 " + rt.ArkVoiceList
	}
	if in.OutputFormat != "" && in.OutputFormat != "wav" && in.OutputFormat != "mp3" {
		return "语音合成格式仅支持 wav 或 mp3。"
	}
	return ""
}

type Slot struct{ audiooutput.Slot[Input] }

func New(settings *setting.Provider, runtime rt.SpeechRuntime) *Slot {
	s := &Slot{audiooutput.Slot[Input]{Settings: settings, SettingKey: SettingKey, TaskType: TaskType, Name: strings.TrimPrefix(ToolID, "builtin:"), Title: "语音合成", Label: "语音", Description: "按预置音色朗读指定文本，每次最多 600 个字符；可用 instruction 控制情感、语速、风格或方言（旧百炼 Qwen3-TTS 忽略）；也可在 text 内联供应商情绪/富语言标签（如 [excited]），平台不解析、原样透传。"}}
	if runtime != nil {
		s.Generate = func(ctx context.Context, alias string, in Input) (*rt.AudioGenerateResponse, error) {
			return runtime.GenerateSpeech(ctx, rt.SpeechGenerateRequest{ModelAlias: alias, Text: in.Text, Voice: in.Voice, Instruction: in.Instruction, Language: in.Language, OutputFormat: in.OutputFormat})
		}
	}
	return s
}
func (s *Slot) Action(save audiooutput.Save) action.Action {
	return audiooutput.Action(&s.Slot, ActionID, "/api/v1/ai/speech/synthesize", save, func(r Request) Input { return Input{Parameters: r.Parameters} })
}
