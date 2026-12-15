package videogeneration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

const (
	ToolID     = "builtin:video.generate"
	TaskType   = aimodelruntime.VideoGenerationTaskType
	SettingKey = "ai.default_video_model"
)

type Reference struct {
	Role         aimodelruntime.VideoReferenceRole `json:"role" validate:"required,oneof=first_frame last_frame" description:"first_frame or last_frame; a last frame requires a first frame"`
	AttachmentID string                            `json:"attachment_id" validate:"required" description:"Image attachment from this conversation"`
	Revision     string                            `json:"revision" validate:"required" description:"Exact attachment revision"`
}

type Input struct {
	Prompt     string      `json:"prompt" validate:"required,max=16000" description:"Describe one video to generate"`
	References []Reference `json:"references,omitempty" validate:"omitempty,max=2,dive" description:"Optional first and last frame image attachment references"`
	Resolution string      `json:"resolution,omitempty" description:"Optional model-supported resolution; omit to use the configured model default"`
	Duration   int         `json:"duration,omitempty" description:"Optional duration in seconds"`
	Ratio      string      `json:"ratio,omitempty" description:"Optional aspect ratio, e.g. 16:9"`
}

type taskPayload struct {
	Input
	TimeoutSeconds int `json:"timeout_seconds"`
}

type Slot struct {
	settings       *setting.Provider
	assets         aimodelruntime.AssetResolver
	checkReference func(context.Context, string, string, string) bool
}

func New(settings *setting.Provider, assets aimodelruntime.AssetResolver, check func(context.Context, string, string, string) bool) *Slot {
	return &Slot{settings: settings, assets: assets, checkReference: check}
}

func (*Slot) Definition() aitool.Definition {
	const summary = "视频生成为分钟级长耗时任务。提交后台执行，当前对话可继续，完成后自动通知并续起对话。可使用当前会话的参考图片作为首帧和尾帧。"
	return aitool.Definition{
		ID: ToolID, Name: "video.generate", Source: aitool.SourceBuiltin, RuntimeRef: "video.generate",
		TitleForHuman: "后台生成视频", DescriptionForHuman: summary, DescriptionForLLM: summary, ResultSummary: "视频生成任务已启动",
		Capability: "ai", Tags: []string{"video", "generate", "视频", "生视频"}, InputSchema: action.SchemaFor[Input](),
		Risk: aitool.RiskMedium, SideEffect: aitool.SideEffectPaid, RequiresConfirmation: true,
		BindingMode: aitool.BindingForbidden, LoadingMode: aitool.LoadingDirect, AsyncMode: aitool.AsyncDetached,
		ClientSurfaces: []string{auth.TenantConsoleSurface}, SchemaVersion: 1, Status: "enabled",
	}
}

func (*Slot) DiscoveryMode() aitool.DiscoveryMode { return aitool.DiscoveryDirect }

func (*Slot) Metadata() aitool.RuntimeMetadata {
	return aitool.RuntimeMetadata{StepType: "tool_execute", InvocationClass: "video_generation", BudgetCategory: "video_generation", MaxCallsPerRun: 4, FailureCategories: []string{"invalid_request", "attachment_unavailable", "model_unavailable", "generation_failed", "timeout"}}
}

func (s *Slot) alias(ctx context.Context, tenant string) string {
	if s.settings == nil || tenant == "" {
		return ""
	}
	effective, err := s.settings.Get(ctx, tenant, SettingKey)
	if err != nil {
		return ""
	}
	alias, _ := effective.Values["model_alias"].(string)
	return strings.TrimSpace(alias)
}

func (s *Slot) Project(ctx context.Context, scope aitool.RuntimeScope, d aitool.Definition) (aitool.Definition, bool, error) {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	allowed := ac.Authenticated && ac.TenantID == scope.TenantID && ac.PrincipalID == scope.PrincipalID && ac.ClientSurface == auth.TenantConsoleSurface && scope.AgentRunID != "" && s.alias(ctx, ac.TenantID) != ""
	return d, allowed, nil
}

func (input Input) validate() error {
	if strings.TrimSpace(input.Prompt) == "" || len(input.Prompt) > 16000 || input.Duration < -1 || input.Duration > 60 || len(input.Ratio) > 32 || len(input.Resolution) > 32 || len(input.References) > 2 {
		return errors.New("invalid video input")
	}
	seen := map[aimodelruntime.VideoReferenceRole]bool{}
	for _, ref := range input.References {
		if (ref.Role != aimodelruntime.VideoFirstFrame && ref.Role != aimodelruntime.VideoLastFrame) || seen[ref.Role] || ref.Revision == "" || ref.AttachmentID == "" {
			return errors.New("invalid reference")
		}
		seen[ref.Role] = true
	}
	if seen[aimodelruntime.VideoLastFrame] && !seen[aimodelruntime.VideoFirstFrame] {
		return errors.New("last frame requires first frame")
	}
	return nil
}

func (s *Slot) resolve(ctx context.Context, ref Reference) (*aimodelruntime.ResolvedImage, error) {
	if s.assets != nil {
		asset, err := s.assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: ref.AttachmentID, Purpose: "image_reference"})
		if err == nil && asset != nil {
			if asset.Revision == ref.Revision {
				return asset, nil
			}
			clear(asset.Data)
		}
	}
	return nil, errors.New("reference unavailable")
}

func (s *Slot) Execute(ctx context.Context, _ aitool.LoadedTool, args json.RawMessage) (*aitool.Result, error) {
	fail := func(category string) (*aitool.Result, error) {
		return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: aimodelruntime.VideoFailureSummary(category), ErrorCategory: category}, nil
	}
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	scope := aitool.ScopeIDFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" || ac.ClientSurface != auth.TenantConsoleSurface || scope == "" {
		return fail("invalid_request")
	}
	if s.alias(ctx, ac.TenantID) == "" {
		return fail("model_unavailable")
	}
	var input Input
	if json.Unmarshal(args, &input) != nil || input.validate() != nil {
		return fail("invalid_request")
	}
	for _, ref := range input.References {
		if s.checkReference == nil || !s.checkReference(ctx, scope, ref.AttachmentID, ref.Revision) {
			return fail("attachment_unavailable")
		}
		asset, err := s.resolve(ctx, ref)
		if err != nil {
			return fail("attachment_unavailable")
		}
		clear(asset.Data)
	}
	timeout, err := aimodelruntime.VideoTaskTimeout(ctx, s.settings)
	if err != nil {
		return fail("model_unavailable")
	}
	seconds := int(timeout / time.Second)
	payload, err := json.Marshal(taskPayload{Input: input, TimeoutSeconds: seconds})
	if err != nil {
		return nil, err
	}
	return &aitool.Result{Status: aitool.ResultStatusBackgroundTaskRequested, Summary: "视频已提交后台生成", Data: aitool.BackgroundTaskRequest{TaskType: TaskType, Payload: payload, TimeoutSeconds: seconds}}, nil
}

type SaveVideo func(context.Context, string, string, string, []byte) (string, string, error)

func (s *Slot) Executor(runtime aimodelruntime.VideoRuntime, lookup aimodelruntime.VideoAttachmentLookup, save SaveVideo) job.TaskExecutor {
	return func(ctx context.Context, payload json.RawMessage, _ job.Reporter) (string, string, error) {
		return s.generate(ctx, runtime, lookup, save, payload, nil, nil, 0)
	}
}

// Generate accepts a validated workflow request. Assistant jobs always resolve their own default.
func (s *Slot) Generate(ctx context.Context, runtime aimodelruntime.VideoRuntime, lookup aimodelruntime.VideoAttachmentLookup, save SaveVideo, req aimodelruntime.VideoGenerateRequest, refs []Reference, timeout time.Duration) (string, string, error) {
	return s.generate(ctx, runtime, lookup, save, nil, &req, refs, timeout)
}

func (s *Slot) generate(ctx context.Context, runtime aimodelruntime.VideoRuntime, lookup aimodelruntime.VideoAttachmentLookup, save SaveVideo, payload json.RawMessage, workflowRequest *aimodelruntime.VideoGenerateRequest, refs []Reference, timeout time.Duration) (string, string, error) {
	fail := func(category, stage string) (string, string, error) {
		return "", "", job.ClassifiedPermanent(category, stage, aimodelruntime.VideoFailureSummary(category), nil)
	}
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	taskID := job.TaskIDFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" || taskID == "" || lookup == nil || save == nil || runtime == nil {
		return fail("generation_failed", "execute")
	}
	id := aimodelruntime.VideoAttachmentID(taskID)
	ref := "attachment:" + id
	const summary = "视频已生成，可用 attachment_id 引用。"
	existing, err := lookup(ctx, id)
	if err != nil {
		return fail("attachment_unavailable", "lookup")
	}
	if existing != nil {
		return ref, summary, nil
	}
	var req aimodelruntime.VideoGenerateRequest
	if workflowRequest != nil {
		req = *workflowRequest
	} else {
		alias := s.alias(ctx, ac.TenantID)
		if alias == "" {
			return fail("model_unavailable", "resolve")
		}
		var input taskPayload
		if json.Unmarshal(payload, &input) != nil || input.validate() != nil || input.TimeoutSeconds < 60 || input.TimeoutSeconds > 3600 {
			return fail("invalid_request", "request")
		}
		timeout = time.Duration(input.TimeoutSeconds) * time.Second
		req = aimodelruntime.VideoGenerateRequest{ModelAlias: alias, Prompt: input.Prompt, Resolution: input.Resolution, Duration: input.Duration, Ratio: input.Ratio}

		refs = input.References
	}
	for _, reference := range refs {
		asset, err := s.resolve(ctx, reference)
		if err != nil {
			return fail("attachment_unavailable", "resolve")
		}
		defer clear(asset.Data)
		req.References = append(req.References, aimodelruntime.VideoReference{Role: reference.Role, Data: asset.Data, MediaType: asset.MIME})
	}
	// Workflow references have just been resolved to bytes. Check their actual
	// format and model constraints before recording a submitting checkpoint.
	if workflowRequest != nil {
		if err := req.Validate(); err != nil {
			return "", "", err
		}
	}
	response, err := aimodelruntime.RunVideoTask(ctx, runtime, req, timeout, 5*time.Second)
	if err != nil {
		if errors.Is(err, aimodelruntime.ErrVideoCheckpoint) {
			return "", "", err
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		var re *aimodelruntime.RuntimeError
		if errors.As(err, &re) {
			if req.Target != nil {
				return "", "", err
			}
			if re.Category == aimodelruntime.ErrorCancelled {
				return "", "", context.Canceled
			}
			if re.Category == aimodelruntime.ErrorTimeout {
				return "", "", context.DeadlineExceeded
			}
			summary := aimodelruntime.VideoFailureSummary(string(re.Category))
			if re.Category == aimodelruntime.ErrorInvalidRequest || re.Category == aimodelruntime.ErrorCapabilityNotSupported {
				// 参数/能力守卫的 Message 是受控中文引导，模型据此才能改对参数。
				summary = re.Message
			}
			return "", "", job.ClassifiedPermanent(string(re.Category), re.Stage, summary, nil)
		}
		return fail("generation_failed", "execute")
	}
	if response == nil {
		return fail("generation_failed", "fetch")
	}
	defer clear(response.Data)
	if len(response.Data) == 0 || len(response.Data) > attachment.DefaultVideoSizeBytes {
		return fail("generation_failed", "fetch")
	}
	filename := "generated-video.mp4"
	switch response.MediaType {
	case "video/mp4":
	case "video/quicktime":
		filename = "generated-video.mov"
	default:
		return fail("generation_failed", "fetch")
	}
	if err := req.Observe.Record(ctx, aimodelruntime.VideoTaskEvent{Stage: aimodelruntime.StageSaving}); err != nil {
		return "", "", err
	}
	stored, revision, err := save(ctx, id, filename, response.MediaType, response.Data)
	if err != nil || stored != id || revision == "" {
		return fail("attachment_unavailable", "store")
	}
	return ref, summary, nil
}
