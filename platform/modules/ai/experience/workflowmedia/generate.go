package workflowmedia

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/imagegeneration"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/videogeneration"
)

type Models interface {
	aimodel.Resolver
	GenerationModels(context.Context) ([]aimodelruntime.GenerationModel, error)
}

type Service struct {
	Models      Models
	LookupMedia workflow.MediaLookup
	Settings    *setting.Provider
	Assets      aimodelruntime.AssetResolver
	Image       aimodelruntime.ImageRuntime
	SaveImage   imagegeneration.SaveImage
	Video       aimodelruntime.VideoRuntime
	LookupVideo aimodelruntime.VideoAttachmentLookup
	SaveVideo   videogeneration.SaveVideo
}

const AliasPermission = aimodelruntime.AliasPermission

func authorized(ctx context.Context) bool {
	ac := auth.MustFromContext(ctx)
	return ac.Authenticated && ac.Realm == auth.RealmTenant && ac.TenantID != "" && ac.PrincipalID != ""
}

func (s *Service) defaultAlias(ctx context.Context, kind aimodel.ModelType) string {
	key := imagegeneration.SettingKey
	if kind == aimodel.ModelTypeVideo {
		key = videogeneration.SettingKey
	}
	if s.Settings == nil {
		return ""
	}
	value, err := s.Settings.GetFresh(ctx, auth.MustFromContext(ctx).TenantID, key)
	if err != nil {
		return ""
	}
	alias, _ := value.Values["model_alias"].(string)
	return strings.TrimSpace(alias)
}

func (s *Service) Catalog(ctx context.Context) ([]aimodelruntime.GenerationModel, error) {
	if !authorized(ctx) || !auth.MustFromContext(ctx).HasPermission(AliasPermission) {
		return []aimodelruntime.GenerationModel{}, nil
	}
	models, err := s.Models.GenerationModels(ctx)
	if err != nil {
		return nil, err
	}
	defaults := map[aimodel.ModelType]string{}
	for i, m := range models {
		if _, ok := defaults[m.Kind]; !ok {
			defaults[m.Kind] = s.defaultAlias(ctx, m.Kind)
		}
		models[i].Default = m.Alias == defaults[m.Kind]
	}
	return models, nil
}

func (s *Service) Generate(ctx context.Context, kind string, raw json.RawMessage) (workflow.MediaOutput, error) {
	var out workflow.MediaOutput
	ac := auth.MustFromContext(ctx)
	if !authorized(ctx) || ac.WorkflowRunID == "" || ac.WorkflowNodeRunID == "" {
		return out, errors.New("工作流身份无效")
	}
	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&values) != nil {
		return out, errors.New("生成参数格式无效，请检查字段类型")
	}
	args, target, err := s.prepare(ctx, kind, values, nil)
	if err != nil {
		return out, err
	}
	timeout := 300 * time.Second
	if kind == "video.generate" {
		timeout, err = aimodelruntime.VideoTaskTimeout(ctx, s.Settings)
		if err != nil {
			return out, errors.New("视频任务超时设置不可用")
		}
	}
	ctx, cancel := context.WithTimeout(job.WithTaskID(ctx, ac.WorkflowNodeRunID), timeout)
	defer cancel()
	var images []imagegeneration.SavedImage
	var video workflow.GeneratedAttachment
	var props workflow.VideoProperties
	if kind == "image.generate" {
		request := aimodelruntime.ImageGenerateRequest{Target: target, ModelAlias: args.ModelAlias, Prompt: args.Prompt, Size: args.Size, AspectRatio: args.AspectRatio, N: 1, OutputFormat: args.OutputFormat, Background: args.Background, Watermark: args.Watermark}
		if args.N != nil {
			request.N = *args.N
		}
		refs := make([]imagegeneration.Reference, 0, len(args.References))
		for _, r := range args.References {
			refs = append(refs, imagegeneration.Reference{AttachmentID: r.AttachmentID, Revision: r.Revision})
		}
		images, err = imagegeneration.GenerateMeasured(ctx, s.Settings, s.Assets, s.Image, s.SaveImage, ac.WorkflowNodeRunID, request, refs)
	} else {
		request := aimodelruntime.VideoGenerateRequest{Target: target, ModelAlias: args.ModelAlias, Prompt: args.Prompt, Resolution: args.Resolution, Ratio: args.Ratio, GenerateAudio: args.GenerateAudio, Watermark: args.Watermark}
		if args.Duration != nil {
			request.Duration = *args.Duration
		}
		refs := make([]videogeneration.Reference, 0, len(args.References))
		for _, r := range args.References {
			refs = append(refs, videogeneration.Reference{AttachmentID: r.AttachmentID, Revision: r.Revision, Role: r.Role})
		}
		slot := videogeneration.New(s.Settings, s.Assets, nil)
		save := s.SaveVideo
		if save != nil {
			save = func(ctx context.Context, id, name, mime string, data []byte) (string, string, error) {
				stored, revision, err := s.SaveVideo(ctx, id, name, mime, data)
				if err == nil {
					video.MediaRef = workflow.MediaRef{AttachmentID: stored, Revision: revision, MediaType: "video", MIME: mime}
					video.FileSize = int64(len(data))
					props = videoTracks(data)
				}
				return stored, revision, err
			}
		}
		var ref string
		ref, _, err = slot.Generate(ctx, s.Video, s.LookupVideo, save, request, refs, timeout)
		video.AttachmentID, _ = strings.CutPrefix(ref, "attachment:")
	}
	if ctx.Err() != nil {
		return workflow.MediaOutput{}, errors.New("媒体生成已超时或取消")
	}
	if err != nil {
		var re *aimodelruntime.RuntimeError
		if errors.As(err, &re) && re.Stage == "resolve" {
			return workflow.MediaOutput{}, errors.New("model_alias：模型或授权已变更，请刷新后重新选择")
		}
		if len(args.References) > 0 {
			return workflow.MediaOutput{}, errors.New("媒体生成失败，请核对 references 图片的访问权限、版本、格式和尺寸及任务状态")
		}
		return workflow.MediaOutput{}, errors.New("媒体生成失败，请检查模型设置及任务状态")
	}
	if kind == "image.generate" {
		items := make([]workflow.GeneratedAttachment, len(images))
		for i, img := range images {
			ref := workflow.MediaRef{AttachmentID: img.ID, Revision: img.Revision, MediaType: "image", MIME: img.MIME}
			if s.LookupMedia != nil {
				ref, err = s.LookupMedia(ctx, img.ID)
				if err != nil || ref.AttachmentID != img.ID || ref.MediaType != "image" || ref.MIME != img.MIME || ref.Revision == "" {
					return out, errors.New("生成图片版本不可用")
				}
			}
			items[i] = workflow.GeneratedAttachment{MediaRef: ref, Width: img.Width, Height: img.Height, FileSize: img.Size}
		}
		return workflow.ImageOutput(items)
	}
	part, err := s.LookupVideo(ctx, video.AttachmentID)
	if err != nil || part == nil && video.Revision == "" {
		return out, errors.New("生成视频版本不可用")
	}
	if part != nil {
		v := part.Video
		if v == nil || part.VideoAttachmentID != video.AttachmentID || part.AttachmentRevision == "" || video.Revision != "" && video.Revision != part.AttachmentRevision {
			return out, errors.New("生成视频元数据不可用")
		}
		video.MediaType, video.MIME, video.Revision = "video", v.MediaType, part.AttachmentRevision
		video.Width, video.Height, video.FileSize = v.Width, v.Height, v.SizeBytes
		if v.ThumbReady {
			props.Cover = &workflow.VideoCover{ID: video.AttachmentID, Variant: "thumb"}
		}
		if v.DurationMS > 0 {
			seconds := float64(v.DurationMS) / 1000
			props.Duration = &seconds
		}
	}
	return workflow.VideoOutput(video, props)
}
