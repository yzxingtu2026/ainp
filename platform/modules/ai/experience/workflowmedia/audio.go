package workflowmedia

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// Limit the editor and admission to the workflow contract. Raw PCM has no
// container signature and cannot be stored by CreateGeneratedAudio.
func workflowModel(model rt.GenerationModel) rt.GenerationModel {
	kind, ok := workflow.MediaKindForModel(model.Kind)
	if !ok || kind.OutputMedia != "audio" {
		return model
	}
	model.Parameters = maps.Clone(model.Parameters)
	maps.DeleteFunc(model.Parameters, func(name string, _ rt.GenerationParameter) bool { return !kind.AllowsArgument(name) })
	if model.Kind == aimodel.ModelTypeAudio {
		model.Parameters["voice"] = rt.AudioSpeakerParameter()
	}
	format := model.Parameters["output_format"]
	format.Enum = slices.DeleteFunc(slices.Clone(format.Enum), func(v string) bool { return v == "pcm" })
	model.Parameters["output_format"] = format
	return model
}

func (s *Service) generateAudio(ctx context.Context, kind workflow.MediaKind, req workflow.MediaRequest, target *rt.GenerationTarget) (workflow.MediaOutput, error) {
	var empty workflow.MediaOutput
	ac := auth.MustFromContext(ctx)
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("workflow-audio:"+ac.TenantID+":"+ac.WorkflowNodeRunID)).String()
	// A worker restart cannot distinguish a lost reply from a paid request.
	// Only recover a saved, authorized attachment. Never submit again.
	if req.Resume {
		if s.LookupAudio != nil {
			info, err := s.LookupAudio(ctx, id)
			if err == nil && info.AttachmentID == id && info.MediaType == "audio" && info.Size > 0 && info.Revision != "" {
				return audioOutput(info, 0), nil
			}
		}
		return empty, errors.New("上次音频生成结果未知，请核对附件与扣费记录后再运行")
	}
	if s.SaveAudio == nil {
		return empty, errors.New("音频附件服务不可用")
	}
	a := req.Arguments
	var result *rt.AudioGenerateResponse
	var err error
	switch kind.ID {
	case aimodel.ModelTypeSpeech:
		if s.Speech == nil {
			return empty, unavailable
		}
		result, err = s.Speech.GenerateSpeech(ctx, rt.SpeechGenerateRequest{Target: target, ModelAlias: a.ModelAlias, Text: a.Text, Voice: a.Voice, Instruction: a.Instruction, Language: a.Language, OutputFormat: a.OutputFormat})
	case aimodel.ModelTypeAudio:
		if s.Audio == nil {
			return empty, unavailable
		}
		input := rt.AudioGenerateRequest{Target: target, ModelAlias: a.ModelAlias, Prompt: a.Prompt, Voice: a.Voice, Instruction: a.Instruction, OutputFormat: a.OutputFormat}
		if a.SampleRate != nil {
			input.SampleRate = *a.SampleRate
		}
		result, err = s.Audio.GenerateAudio(ctx, input)
	default:
		return empty, unavailable
	}
	if err != nil {
		return empty, rt.NewMediaFailure(ctx, err, a.ModelAlias, ac.TraceID)
	}
	if result == nil || len(result.Data) == 0 {
		return empty, errors.New("未返回音频")
	}
	ext := map[string]string{"audio/wav": "wav", "audio/mpeg": "mp3", "audio/ogg": "ogg"}[result.MediaType]
	if ext == "" {
		return empty, errors.New("音频格式不可用")
	}
	stored, revision, err := s.SaveAudio(ctx, id, "audio."+ext, result.MediaType, result.Data)
	if err != nil || stored != id || revision == "" {
		return empty, errors.New("音频附件保存失败，请核对附件与扣费记录")
	}
	info := workflow.MediaInfo{MediaRef: workflow.MediaRef{AttachmentID: id, Revision: revision, MediaType: "audio", MIME: result.MediaType}, Size: int64(len(result.Data))}
	return audioOutput(info, result.DurationMS), nil
}

func audioOutput(info workflow.MediaInfo, duration int64) workflow.MediaOutput {
	file := workflow.GeneratedAttachment{MediaRef: info.MediaRef, MIMEType: info.MIME, FileSize: info.Size}
	return workflow.MediaOutput{GeneratedAttachment: file, Media: &file, DurationMS: duration}
}
