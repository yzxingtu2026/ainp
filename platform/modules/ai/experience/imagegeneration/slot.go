package imagegeneration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	imagepkg "image"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	_ "golang.org/x/image/webp"
)

const (
	TaskType          = aimodelruntime.ImageGenerationTaskType
	SettingKey        = "ai.default_image_model"
	ToolID            = "builtin:image.generate"
	DetachedToolID    = "builtin:image.generate_background"
	TimeoutSettingKey = "ai.image_request_timeout_seconds"
)

type Reference struct {
	AttachmentID string `json:"attachment_id" validate:"required" description:"Reference image attachment ID from this conversation"`
	Revision     string `json:"revision" validate:"required" description:"Exact attachment revision"`
}

type Input struct {
	Async        bool        `json:"async,omitempty" description:"Default false: wait for attachment IDs. Set true for background generation: continue the conversation immediately; completion sends a notification and image message and resumes the conversation."`
	Prompt       string      `json:"prompt" validate:"required,max=16000" description:"Describe the image to create"`
	References   []Reference `json:"references,omitempty" description:"Optional reference images, including exact revisions"`
	Size         string      `json:"size,omitempty" description:"Optional size as WIDTHxHEIGHT, for example 1328x1328; prefer this over aspect_ratio"`
	AspectRatio  string      `json:"aspect_ratio,omitempty" description:"Optional aspect ratio; only the OpenRouter image protocol accepts it"`
	OutputFormat string      `json:"output_format,omitempty" description:"png, jpeg, or webp; the provider decides when unsupported"`
	Background   string      `json:"background,omitempty" description:"auto, transparent, or opaque; only some providers accept it"`
	Watermark    *bool       `json:"watermark,omitempty" description:"Add an AI-generated watermark; defaults to false"`
}

type Slot struct {
	settings       *setting.Provider
	assets         aimodelruntime.AssetResolver
	checkReference func(context.Context, string, string, string) bool
}

func New(settings *setting.Provider, assets aimodelruntime.AssetResolver, checkReference ...func(context.Context, string, string, string) bool) *Slot {
	slot := &Slot{settings: settings, assets: assets}
	if len(checkReference) > 0 {
		slot.checkReference = checkReference[0]
	}
	return slot
}

func (s *Slot) Definition() aitool.Definition {
	const summary = "生成图片。默认 async=false：等待完成并返回附件 ID，供后续业务工具使用。用户要求后台/异步生成、不想等待或希望继续对话时设 async=true：提交后对话立即继续，完成后自动发送通知和图片消息并续起会话。"
	return aitool.Definition{ID: ToolID, Source: aitool.SourceBuiltin, Name: "image.generate", TitleForHuman: "生成图片", DescriptionForLLM: summary, DescriptionForHuman: summary, ResultSummary: "图片生成任务已启动", Capability: "ai", Tags: []string{"image", "generate", "图片", "生图"}, InputSchema: action.SchemaFor[Input](), Risk: aitool.RiskMedium, SideEffect: aitool.SideEffectPaid, RequiresConfirmation: true, BindingMode: aitool.BindingForbidden, LoadingMode: aitool.LoadingDirect, AsyncMode: aitool.AsyncWait, ClientSurfaces: []string{auth.TenantConsoleSurface}, RuntimeRef: "image.generate", SchemaVersion: 2, Status: "enabled"}
}

// CompatibilityAliases are lookup-only definitions for persisted scopes and calls.
// They never enter the catalog or new Contract-required tool projection.
func (s *Slot) CompatibilityAliases() []aitool.Definition {
	d := s.Definition()
	d.ID, d.Name, d.RuntimeRef = DetachedToolID, "image.generate_background", "image.generate_background"
	d.AsyncMode = aitool.AsyncDetached
	d.DescriptionForLLM = "后台生成图片，完成后自动发送通知和图片消息并续起会话。"
	return []aitool.Definition{d}
}

func (*Slot) DiscoveryMode() aitool.DiscoveryMode { return aitool.DiscoveryDirect }
func (*Slot) Metadata() aitool.RuntimeMetadata {
	return aitool.RuntimeMetadata{StepType: "tool_execute", InvocationClass: "image_generation", BudgetCategory: "image_generation", MaxCallsPerRun: 4, FailureCategories: []string{"invalid_request", "attachment_unavailable", "model_unavailable", "generation_failed"}}
}

func (s *Slot) configured(ctx context.Context, tenant string) bool {
	if s.settings == nil || tenant == "" {
		return false
	}
	effective, err := s.settings.Get(ctx, tenant, SettingKey)
	if err != nil {
		return false
	}
	alias, _ := effective.Values["model_alias"].(string)
	return strings.TrimSpace(alias) != ""
}

func (s *Slot) Project(ctx context.Context, scope aitool.RuntimeScope, definition aitool.Definition) (aitool.Definition, bool, error) {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	if !ac.Authenticated || ac.TenantID != scope.TenantID || ac.PrincipalID != scope.PrincipalID || ac.ClientSurface != auth.TenantConsoleSurface || scope.AgentRunID == "" {
		return definition, false, nil
	}
	return definition, s.configured(ctx, ac.TenantID), nil
}

func (s *Slot) Execute(ctx context.Context, loaded aitool.LoadedTool, arguments json.RawMessage) (*aitool.Result, error) {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" || ac.ClientSurface != auth.TenantConsoleSurface || aitool.ScopeIDFromContext(ctx) == "" {
		return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: "生图需要在活跃的租户会话中进行", ErrorCategory: "invalid_request"}, nil
	}
	if !s.configured(ctx, ac.TenantID) {
		return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: FailureSummary("model_unavailable", 0), ErrorCategory: "model_unavailable"}, nil
	}
	var input Input
	if err := json.Unmarshal(arguments, &input); err != nil || strings.TrimSpace(input.Prompt) == "" || len(input.Prompt) > 16000 || len(input.References) > 4 || len(input.Size) > 32 || len(input.AspectRatio) > 32 || (input.OutputFormat != "" && input.OutputFormat != "png" && input.OutputFormat != "jpeg" && input.OutputFormat != "webp") || (input.Background != "" && input.Background != "auto" && input.Background != "transparent" && input.Background != "opaque") {
		return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: FailureSummary("invalid_request", len(input.References)), ErrorCategory: "invalid_request"}, nil
	}
	for _, ref := range input.References {
		if s.assets == nil || s.checkReference == nil || !s.checkReference(ctx, aitool.ScopeIDFromContext(ctx), ref.AttachmentID, ref.Revision) {
			return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: FailureSummary("attachment_unavailable", len(input.References)), ErrorCategory: "attachment_unavailable"}, nil
		}
		asset, err := s.assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: ref.AttachmentID, Purpose: "image_reference"})
		if err != nil || asset.Revision != ref.Revision {
			return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: FailureSummary("attachment_unavailable", len(input.References)), ErrorCategory: "attachment_unavailable"}, nil
		}
		clear(asset.Data)
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	mode := aitool.AsyncWait
	if input.Async || loaded.Definition.ID == DetachedToolID {
		mode = aitool.AsyncDetached
	}
	return &aitool.Result{Status: aitool.ResultStatusBackgroundTaskRequested, Summary: "image generation requested", Data: aitool.BackgroundTaskRequest{Mode: mode, TaskType: TaskType, Payload: payload, TimeoutSeconds: 300}}, nil
}

// Image request timeout bounds keep the provider call inside the 300s task deadline.
const (
	MinImageTimeoutSeconds = 30
	MaxImageTimeoutSeconds = 290
)

func ImageTimeoutMS(ctx context.Context, settings *setting.Provider, tenant string) int64 {
	if settings != nil && tenant != "" {
		if effective, err := settings.Get(ctx, tenant, TimeoutSettingKey); err == nil {
			if seconds, ok := effective.Values["timeout_seconds"].(float64); ok {
				if seconds >= MinImageTimeoutSeconds && seconds <= MaxImageTimeoutSeconds {
					return int64(seconds * 1000)
				}
			}
		}
	}
	return aimodelruntime.DefaultImageTimeoutMS
}

// FailureSummary maps a runtime error category to actionable Chinese guidance.
// Reference-image capability rejections tell the model/user how to recover
// (drop references or switch to an edit-capable model) instead of a generic failure.
func FailureSummary(category string, references int) string {
	switch category {
	case "capability_not_supported", "model_protocol_unsupported":
		if references > 0 {
			return "当前默认图像模型不支持参考图（图生图）。请去掉参考图重试，或在设置中更换支持图生图的图像模型。"
		}
		return "当前图像模型不支持该请求，请更换模型或调整参数后重试。"
	case "model_not_found", "model_unavailable":
		return "图像模型不可用或未找到，请检查设置中的默认图像模型。"
	case "provider_unavailable":
		return "图像服务暂时不可用，自动重试未成功，请稍后再试。"
	case "attachment_unavailable":
		return "参考图片不可用或已更新，请重新选择参考图。"
	case "invalid_request":
		return "生成请求参数无效，请调整提示词或尺寸后重试。"
	}
	return "图片生成失败，请稍后重试。"
}

type SaveImage func(context.Context, string, string, string, []byte) (string, string, error)

func Executor(settings *setting.Provider, assets aimodelruntime.AssetResolver, runtime aimodelruntime.ImageRuntime, save SaveImage, taskIDLookup ...func(context.Context) string) job.TaskExecutor {
	lookup := job.TaskIDFromContext
	if len(taskIDLookup) > 0 && taskIDLookup[0] != nil {
		lookup = taskIDLookup[0]
	}
	return func(ctx context.Context, payload json.RawMessage, reporter job.Reporter) (string, string, error) {
		ac := action.NormalizeActor(auth.MustFromContext(ctx))
		if !ac.Authenticated || ac.TenantID == "" || settings == nil || runtime == nil || save == nil {
			return "", "", job.Permanent(fmt.Errorf("image generation dependencies unavailable"))
		}
		var input Input
		if err := json.Unmarshal(payload, &input); err != nil {
			return "", "", job.Permanent(err)
		}
		effective, err := settings.Get(ctx, ac.TenantID, SettingKey)
		if err != nil {
			return "", "", job.Permanent(err)
		}
		alias, _ := effective.Values["model_alias"].(string)
		if strings.TrimSpace(alias) == "" {
			return "", "", job.Permanent(fmt.Errorf("default image model is not configured"))
		}
		request := aimodelruntime.ImageGenerateRequest{ModelAlias: alias, Prompt: input.Prompt, Size: input.Size, AspectRatio: input.AspectRatio, OutputFormat: input.OutputFormat, Background: input.Background, Watermark: input.Watermark, N: 1}
		ids, err := Generate(ctx, settings, assets, runtime, save, lookup(ctx), request, input.References)
		if err != nil {
			return "", "", err
		}
		return "attachment:" + ids[0], "图片已生成，可用 attachment_id 引用", nil
	}
}

// Generate shares attachment validation and storage without extending the assistant tool input.
func Generate(ctx context.Context, settings *setting.Provider, assets aimodelruntime.AssetResolver, runtime aimodelruntime.ImageRuntime, save SaveImage, taskID string, request aimodelruntime.ImageGenerateRequest, references []Reference) ([]string, error) {
	items, err := GenerateMeasured(ctx, settings, assets, runtime, save, taskID, request, references)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	return ids, nil
}

type SavedImage struct {
	ID, Revision, MIME string
	Size               int64
	Width, Height      int
}

// GenerateMeasured returns original image facts before the runtime buffer is cleared.
func GenerateMeasured(ctx context.Context, settings *setting.Provider, assets aimodelruntime.AssetResolver, runtime aimodelruntime.ImageRuntime, save SaveImage, taskID string, request aimodelruntime.ImageGenerateRequest, references []Reference) ([]SavedImage, error) {
	if taskID == "" || runtime == nil || save == nil || request.N < 1 || request.N > 16 {
		return nil, errors.New("图片生成设置无效")
	}
	request.TimeoutMS = ImageTimeoutMS(ctx, settings, auth.MustFromContext(ctx).TenantID)
	items := make([]SavedImage, request.N)
	found := 0
	for i := range items {
		id := AttachmentID(taskID, i)
		items[i].ID = id
		if assets != nil {
			purpose := "model_input"
			if request.Target != nil {
				purpose = "image_reference" // model_input may select a smaller preview.
			}
			if existing, err := assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: id, Purpose: purpose}); err == nil && existing != nil {
				items[i] = SavedImage{id, existing.Revision, existing.MIME, existing.Size, existing.Width, existing.Height}
				clear(existing.Data)
				found++
			}
		}
	}
	if found == len(items) {
		return items, nil
	}
	if found > 0 {
		return nil, job.Permanent(errors.New("部分图片已保存，请核对结果"))
	}
	for _, ref := range references {
		if assets == nil {
			return nil, job.Permanent(fmt.Errorf("reference image resolver unavailable"))
		}
		asset, err := assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: ref.AttachmentID, Purpose: "image_reference"})
		if err != nil || asset == nil || asset.Revision != ref.Revision {
			return nil, job.Permanent(fmt.Errorf("reference image unavailable or revision changed"))
		}
		defer clear(asset.Data)
		request.References = append(request.References, aimodelruntime.ImageReference{Data: asset.Data, MediaType: asset.MIME})
	}
	response, err := runtime.Generate(ctx, request)
	if err != nil {
		var runtimeErr *aimodelruntime.RuntimeError
		if errors.As(err, &runtimeErr) {
			if request.Target != nil {
				return nil, err
			}
			summary := FailureSummary(string(runtimeErr.Category), len(references))
			if runtimeErr.Retryable {
				return nil, job.ClassifiedRetryable(string(runtimeErr.Category), runtimeErr.Stage, summary, errors.New("image runtime error"))
			}
			return nil, job.ClassifiedPermanent(string(runtimeErr.Category), runtimeErr.Stage, summary, errors.New("image runtime error"))
		}
		return nil, job.ClassifiedRetryable("generation_failed", "execute", FailureSummary("generation_failed", len(references)), errors.New("image runtime error"))
	}

	if response == nil || len(response.Images) != len(items) {
		return nil, job.Permanent(errors.New("image response count mismatch"))
	}
	for i, img := range response.Images {
		stored, err := StoreImage(ctx, save, items[i].ID, img)
		clear(img.Data)
		if err != nil {
			return nil, err
		}
		items[i] = stored
	}
	return items, nil
}

// AttachmentID keeps the historical single-image identity at index zero.
func AttachmentID(taskID string, index int) string {
	key := TaskType + ":" + taskID
	if index > 0 {
		key += fmt.Sprintf(":%d", index)
	}
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(key)).String()
}

func MeasureImage(image aimodelruntime.GeneratedImage) (SavedImage, error) {
	if len(image.Data) == 0 || len(image.Data) > 10<<20 || !strings.HasPrefix(image.MediaType, "image/") {
		return SavedImage{}, job.Permanent(fmt.Errorf("invalid image response"))
	}
	config, format, decodeErr := imagepkg.DecodeConfig(bytes.NewReader(image.Data))
	if decodeErr != nil || config.Width < 1 || config.Height < 1 || config.Width > 8192 || config.Height > 8192 || int64(config.Width)*int64(config.Height) > 25_000_000 || !((format == "png" && image.MediaType == "image/png") || (format == "jpeg" && image.MediaType == "image/jpeg") || (format == "webp" && image.MediaType == "image/webp")) {
		return SavedImage{}, job.Permanent(fmt.Errorf("generated image cannot be used as an attachment"))
	}
	return SavedImage{MIME: image.MediaType, Size: int64(len(image.Data)), Width: config.Width, Height: config.Height}, nil
}

func StoreImage(ctx context.Context, save SaveImage, id string, image aimodelruntime.GeneratedImage) (SavedImage, error) {
	item, err := MeasureImage(image)
	if err != nil {
		return SavedImage{}, err
	}
	filename := "generated-image"
	switch image.MediaType {
	case "image/png":
		filename += ".png"
	case "image/jpeg":
		filename += ".jpg"
	case "image/webp":
		filename += ".webp"
	default:
		return SavedImage{}, job.Permanent(fmt.Errorf("unsupported generated image media type"))
	}
	storedID, revision, err := save(ctx, id, filename, image.MediaType, image.Data)
	if err != nil {
		return SavedImage{}, job.ClassifiedRetryable("attachment_unavailable", "store", "Generated image could not be saved", errors.New("attachment store error"))
	}
	item.ID, item.Revision = storedID, revision
	return item, nil
}
