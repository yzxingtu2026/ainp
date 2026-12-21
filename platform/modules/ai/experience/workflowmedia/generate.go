package workflowmedia

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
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
	Speech      aimodelruntime.SpeechRuntime
	Audio       aimodelruntime.AudioRuntime
	SaveAudio   func(context.Context, string, string, string, []byte) (string, string, error)
	LookupAudio workflow.MediaInfoLookup
}

const AliasPermission = aimodelruntime.AliasPermission

func authorized(ctx context.Context) bool {
	ac := auth.MustFromContext(ctx)
	return ac.Authenticated && ac.Realm == auth.RealmTenant && ac.TenantID != "" && ac.PrincipalID != ""
}

func (s *Service) defaultAlias(ctx context.Context, kind aimodel.ModelType) string {
	key := imagegeneration.SettingKey
	switch kind {
	case aimodel.ModelTypeSpeech:
		key = aimodelruntime.DefaultSpeechModelSettingKey
	case aimodel.ModelTypeAudio:
		key = aimodelruntime.DefaultAudioModelSettingKey
	case aimodel.ModelTypeVideo:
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
		models[i] = workflowModel(m)
		models[i].Default = m.Alias == defaults[m.Kind]
	}
	return models, nil
}

type videoCheckpointFailure struct{ error }

func (videoCheckpointFailure) Unwrap() error { return aimodelruntime.ErrVideoCheckpoint }

func (s *Service) Generate(ctx context.Context, req workflow.MediaRequest) (workflow.MediaOutput, error) {
	var out workflow.MediaOutput
	ac := auth.MustFromContext(ctx)
	if !authorized(ctx) || ac.WorkflowRunID == "" || ac.WorkflowNodeRunID == "" {
		return out, errors.New("工作流身份无效")
	}
	if !req.WaiveConfirmation {
		return out, errors.New("请显式授权工作流执行付费生成")
	}
	kind, ok := workflow.MediaKindForNode(req.Kind)
	if !ok {
		return out, unavailable
	}
	args := req.Arguments
	var values map[string]any
	raw, err := json.Marshal(args)
	if err != nil || json.Unmarshal(raw, &values) != nil {
		return out, errors.New("生成参数格式无效，请检查字段类型")
	}
	alias, target, err := s.resolve(ctx, req.Kind, values, nil)
	if err != nil {
		return out, err
	}
	args.ModelAlias = alias
	req.Arguments = args
	timeout := 300 * time.Second
	if kind.OutputMedia == "audio" {
		return s.generateAudio(job.WithTaskID(ctx, ac.WorkflowNodeRunID), kind, req, target)
	}
	if kind.ID == aimodel.ModelTypeVideo {
		timeout, err = aimodelruntime.VideoTaskTimeout(ctx, s.Settings)
		if err != nil {
			return out, errors.New("视频任务超时设置不可用")
		}
	}
	ctx, cancel := context.WithTimeout(job.WithTaskID(ctx, ac.WorkflowNodeRunID), timeout)
	defer cancel()
	if kind.ID == aimodel.ModelTypeImage {
		return s.generateImages(ctx, req, target)
	}
	if kind.ID != aimodel.ModelTypeVideo {
		return out, unavailable
	}
	expected := workflow.GeneratedAttachment{MediaRef: workflow.MediaRef{AttachmentID: aimodelruntime.VideoAttachmentID(ac.WorkflowNodeRunID)}}
	if req.Resume {
		// Lookup only. Never fall through to the slot's submit path, including
		// when an interrupted legacy node has no task checkpoint.
		result, err := s.videoOutput(ctx, expected, workflow.VideoProperties{})
		if err != nil {
			return out, errors.New(i18n.T(i18n.FromCtx(ctx), "workflow.video_unknown"))
		}
		return result, nil
	}
	var video workflow.GeneratedAttachment
	var props workflow.VideoProperties
	var stage aimodelruntime.VideoStage
	request := aimodelruntime.VideoGenerateRequest{
		Observe: func(ctx context.Context, event aimodelruntime.VideoTaskEvent) error {
			stage = event.Stage
			return req.ObserveVideo.Record(ctx, event)
		},
		Target: target, ModelAlias: args.ModelAlias, Prompt: args.Prompt,
		Resolution: args.Resolution, Ratio: args.Ratio, GenerateAudio: args.GenerateAudio, Watermark: args.Watermark,
	}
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
	if errors.Is(err, aimodelruntime.ErrVideoCheckpoint) {
		return out, videoCheckpointFailure{errors.New(i18n.T(i18n.FromCtx(ctx), "workflow.video_unknown"))}
	}
	if ctx.Err() != nil {
		return out, aimodelruntime.NewMediaFailure(ctx, ctx.Err(), alias, ac.TraceID)
	}
	if err != nil {
		if _, stage, _ := job.ErrorFacts(err); stage == "store" {
			// A lost acknowledgement can leave a ready attachment. Re-read it
			// under the same principal before classifying the storage failure.
			if saved, lookupErr := s.videoOutput(ctx, expected, workflow.VideoProperties{}); lookupErr == nil {
				return saved, nil
			}
		}
		var re *aimodelruntime.RuntimeError
		if errors.As(err, &re) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return out, aimodelruntime.NewMediaFailure(ctx, err, alias, ac.TraceID)
		}
		return out, videoFailure(ctx, err, stage)
	}
	return s.videoOutput(ctx, video, props)
}

func (s *Service) videoOutput(ctx context.Context, video workflow.GeneratedAttachment, props workflow.VideoProperties) (workflow.MediaOutput, error) {
	var out workflow.MediaOutput
	if s.LookupVideo == nil {
		return out, errors.New("生成视频版本不可用")
	}
	part, err := s.LookupVideo(ctx, video.AttachmentID)
	if err != nil || part == nil && video.Revision == "" {
		return out, errors.New("生成视频版本不可用")
	}
	if part != nil {
		v := part.Video
		if v == nil || (v.MediaType != "video/mp4" && v.MediaType != "video/quicktime") || v.SizeBytes <= 0 || part.VideoAttachmentID != video.AttachmentID || part.AttachmentRevision == "" || video.Revision != "" && video.Revision != part.AttachmentRevision {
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

// Only project controlled messages. Provider errors can contain transport details.
func videoFailure(ctx context.Context, err error, last aimodelruntime.VideoStage) error {
	category, stage, _ := job.ErrorFacts(err)
	var re *aimodelruntime.RuntimeError
	if errors.As(err, &re) {
		stage = re.Stage
	}
	key := "workflow.video_check"
	// Some adapters return a generic response/transport error during Fetch.
	// The last observation identifies the operation without inspecting raw text.
	if last == aimodelruntime.StageDownloading {
		key = "workflow.video_download"
	}
	switch stage {
	case "resolve":
		key = "workflow.video_model"
		if category == "attachment_unavailable" {
			key = "workflow.video_reference"
		}
	case "lookup":
		key = "workflow.video_lookup"
	case "request":
		key = "workflow.video_parameters"
	case "fetch", "download":
		key = "workflow.video_download"
	case "store":
		key = "workflow.video_store"
	}
	return errors.New(i18n.T(i18n.FromCtx(ctx), key))
}
