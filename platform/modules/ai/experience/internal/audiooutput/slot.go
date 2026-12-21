// Package audiooutput shares delivery and storage between speech and audio generation.
package audiooutput

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

type Save func(context.Context, string, string, string, []byte) (string, string, error)
type Persist func(context.Context, string, *aitool.Result) error
type Output struct {
	AttachmentID string `json:"attachment_id"`
	Revision     string `json:"revision"`
	MediaType    string `json:"media_type"`
	SizeBytes    int64  `json:"size_bytes"`
	DurationMS   int64  `json:"duration_ms,omitempty"`
	Characters   int64  `json:"characters,omitempty"`
}

type Input interface {
	ValidationMessage() string
	Detached() bool
}

type Slot[T Input] struct {
	Settings                                              *setting.Provider
	SettingKey, TaskType, Name, Title, Description, Label string
	Generate                                              func(context.Context, string, T) (*rt.AudioGenerateResponse, error)
}

func (s *Slot[T]) Definition() aitool.Definition {
	summary := s.Description + " 默认 async=false，等待生成并返回附件 ID，供后续业务工具使用。用户要求后台或异步生成、不想等待或希望继续对话时设 async=true，提交后对话立即继续，完成后发送通知和音频消息并续起会话。"
	return aitool.Definition{
		ID: "builtin:" + s.Name, Name: s.Name, Source: aitool.SourceBuiltin, RuntimeRef: s.Name,
		TitleForHuman: s.Title, DescriptionForHuman: summary, DescriptionForLLM: summary, ResultSummary: s.Title + "任务已启动",
		Capability: "ai", Tags: []string{s.Title, s.Label, "audio"}, InputSchema: action.SchemaFor[T](),
		Risk: aitool.RiskMedium, SideEffect: aitool.SideEffectPaid, RequiresConfirmation: true,
		BindingMode: aitool.BindingForbidden, LoadingMode: aitool.LoadingDirect, AsyncMode: aitool.AsyncWait,
		ClientSurfaces: []string{auth.TenantConsoleSurface}, SchemaVersion: 1, Status: "enabled",
	}
}
func (*Slot[T]) DiscoveryMode() aitool.DiscoveryMode { return aitool.DiscoveryDirect }
func (s *Slot[T]) Metadata() aitool.RuntimeMetadata {
	class := strings.TrimPrefix(s.TaskType, "ai.")
	return aitool.RuntimeMetadata{StepType: "tool_execute", InvocationClass: class, BudgetCategory: class, MaxCallsPerRun: 4, FailureCategories: []string{"invalid_request", "attachment_unavailable", "model_unavailable", "generation_failed"}}
}
func (s *Slot[T]) alias(ctx context.Context) string {
	ac := auth.MustFromContext(ctx)
	if s.Settings == nil || !ac.Authenticated || ac.Realm != auth.RealmTenant || ac.TenantID == "" || ac.PrincipalID == "" {
		return ""
	}
	value, err := s.Settings.Get(ctx, ac.TenantID, s.SettingKey)
	if err != nil {
		return ""
	}
	alias, _ := value.Values["model_alias"].(string)
	return strings.TrimSpace(alias)
}
func (s *Slot[T]) Project(ctx context.Context, scope aitool.RuntimeScope, d aitool.Definition) (aitool.Definition, bool, error) {
	ac := auth.MustFromContext(ctx)
	return d, ac.TenantID == scope.TenantID && ac.PrincipalID == scope.PrincipalID && ac.ClientSurface == auth.TenantConsoleSurface && scope.AgentRunID != "" && s.alias(ctx) != "", nil
}
func (s *Slot[T]) unavailable() string {
	return "请在租户设置中配置可用的默认" + s.Title + "模型。"
}

func decode[T Input](raw json.RawMessage) (T, string) {
	var input T
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !json.Valid(raw) || decoder.Decode(&input) != nil {
		return input, "请检查生成参数的名称和类型。"
	}
	return input, input.ValidationMessage()
}
func (s *Slot[T]) Execute(ctx context.Context, _ aitool.LoadedTool, raw json.RawMessage) (*aitool.Result, error) {
	ac := auth.MustFromContext(ctx)
	fail := func(category, summary string) (*aitool.Result, error) {
		return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: summary, ErrorCategory: category}, nil
	}
	if !ac.Authenticated || ac.Realm != auth.RealmTenant || ac.TenantID == "" || ac.PrincipalID == "" || ac.ClientSurface != auth.TenantConsoleSurface || aitool.ScopeIDFromContext(ctx) == "" {
		return fail("invalid_request", "请在活跃的租户会话中生成音频。")
	}
	input, msg := decode[T](raw)
	if msg != "" {
		return fail("invalid_request", msg)
	}
	if s.alias(ctx) == "" {
		return fail("model_unavailable", s.unavailable())
	}
	mode := aitool.AsyncWait
	if input.Detached() {
		mode = aitool.AsyncDetached
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	return &aitool.Result{Status: aitool.ResultStatusBackgroundTaskRequested, Summary: s.Title + "任务已请求", Data: aitool.BackgroundTaskRequest{Mode: mode, TaskType: s.TaskType, Payload: payload, TimeoutSeconds: int(rt.AudioTimeoutMS(ctx, s.Settings, ac.TenantID) / 1000)}}, nil
}

func failure(category, summary string) error {
	return job.ClassifiedPermanent(category, "execute", summary, nil)
}

const partial = "音频可能已计费，附件保存或交付未确认，请核对结果。"

func (s *Slot[T]) generate(ctx context.Context, id string, input T, save Save) (Output, error) {
	alias := s.alias(ctx)
	if alias == "" || s.Generate == nil {
		return Output{}, failure("model_unavailable", s.unavailable())
	}
	if save == nil {
		return Output{}, failure("attachment_unavailable", "附件服务不可用，请稍后重试。")
	}
	result, err := s.Generate(ctx, alias, input)
	if result != nil {
		defer clear(result.Data)
	}
	if err != nil {
		var re *rt.RuntimeError
		if errors.As(err, &re) {
			switch {
			case re.Category == rt.ErrorCancelled:
				return Output{}, context.Canceled
			case re.Stage == "resolve":
				return Output{}, failure("model_unavailable", s.unavailable())
			case re.Stage == "download" || re.Stage == "response":
				return Output{}, failure("generation_failed", partial)
			case re.Category == rt.ErrorInvalidRequest && re.Message != "":
				// Audio adapters replace upstream parameter errors with controlled guidance.
				return Output{}, failure("invalid_request", re.Message)
			case re.Category == rt.ErrorTimeout:
				return Output{}, context.DeadlineExceeded
			}
		}
		return Output{}, failure("generation_failed", s.Title+"未完成，请核对结果后再试。")
	}
	if result == nil || len(result.Data) == 0 {
		return Output{}, failure("generation_failed", partial)
	}
	name := rt.GeneratedAudioName(s.TaskType, result.MediaType)
	if name == "" {
		return Output{}, failure("attachment_unavailable", partial)
	}
	saved, revision, err := save(ctx, id, name, result.MediaType, result.Data)
	if err != nil || saved != id || revision == "" {
		return Output{}, failure("attachment_unavailable", partial)
	}
	return Output{AttachmentID: id, Revision: revision, MediaType: result.MediaType, SizeBytes: int64(len(result.Data)), DurationMS: result.DurationMS, Characters: result.Characters}, nil
}

func (s *Slot[T]) Executor(lookup rt.AudioAttachmentLookup, save Save, persist Persist) job.TaskExecutor {
	return func(ctx context.Context, raw json.RawMessage, _ job.Reporter) (string, string, error) {
		ac := auth.MustFromContext(ctx)
		taskID := job.TaskIDFromContext(ctx)
		if taskID == "" || !ac.Authenticated || ac.Realm != auth.RealmTenant || ac.TenantID == "" || ac.PrincipalID == "" || lookup == nil {
			return "", "", failure("attachment_unavailable", "无法核对音频任务或附件。")
		}
		id := rt.AudioAttachmentID(s.TaskType, taskID)
		ref, summary := "attachment:"+id, s.Label+"已生成，可用 attachment_id 引用。"
		existing, err := lookup(ctx, id)
		if err != nil {
			return "", "", failure("attachment_unavailable", "无法核对已有音频附件，请核对结果。")
		}
		if existing != nil {
			if _, err := existing.ProjectOutputAudio(); err != nil || existing.AudioAttachmentID != id {
				return "", "", failure("attachment_unavailable", partial)
			}
			return ref, summary, nil
		}
		// An interrupted paid call may already have reached the provider. Only
		// a ready attachment proves completion, so never submit it a second time.
		if job.TaskAttemptFromContext(ctx) > 1 {
			return "", partial, failure("generation_failed", partial)
		}
		input, msg := decode[T](raw)
		if msg != "" {
			return "", "", failure("invalid_request", msg)
		}
		output, err := s.generate(ctx, id, input, save)
		if err != nil {
			_, _, msg = job.ErrorFacts(err)
			return "", msg, err
		}
		if persist != nil {
			result := &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: summary, ResourceRefs: []string{ref}, Data: map[string]any{"task_id": taskID, "status": "completed", "result_ref": ref, "attachment_id": id, "revision": output.Revision, "duration_ms": output.DurationMS}}
			if err := persist(ctx, taskID, result); err != nil {
				return ref, "", failure("attachment_unavailable", partial)
			}
		}
		return ref, summary, nil
	}
}

// Action exposes a synchronous tenant endpoint. Only the built-in slot may be
// projected to the assistant, which must never supply its own payment waiver.
func Action[T Input, R any](s *Slot[T], id, path string, save Save, convert func(R) T) action.Action {
	ai := action.ExcludeFromAI(action.AIExcludeInternalRuntime)
	ai.Risk, ai.SideEffect, ai.RequiresConfirmation = "medium", "paid", true
	ai.InputSchema, ai.OutputSchema = action.InputSchemaFor[R](), action.SchemaFor[Output]()
	return action.Action{ID: id, Meta: action.Metadata{
		Capability: "ai", Access: action.AccessPermission, Surface: auth.RealmTenant, Permission: id,
		PermissionGroup: "ai.audio_generation", PermissionGroupName: "语音与音频生成", PermissionGroupNameKey: "permission_group.ai.audio_generation",
		Name: s.Title, NameKey: "action." + id + ".name", Description: s.Description, DescriptionKey: "action." + id + ".description",
		AI: ai, WorkflowExcluded: true, HTTP: &action.HTTPMeta{Method: "POST", Path: path},
		Idempotency: &action.IdempotencyMeta{Mode: "required", InProgressTimeout: (rt.MaxAudioTimeoutSeconds + 60) * time.Second, CacheBusinessErrors: true},
	}, Handler: action.JSON(func(ctx context.Context, r R) (any, error) {
		input := convert(r)
		if msg := input.ValidationMessage(); msg != "" {
			return nil, errs.Validation(msg, errs.FieldError{Field: "arguments", MessageKey: "validation.invalid"})
		}
		out, err := s.generate(ctx, uuid.NewString(), input, save)
		if err != nil {
			category, _, msg := job.ErrorFacts(err)
			if category == "invalid_request" {
				return nil, errs.Validation(msg, errs.FieldError{Field: "arguments", MessageKey: "validation.invalid"})
			}
			if category == "model_unavailable" {
				return nil, errs.NewKey(errs.CodeConflict, "ai.audio.model_unavailable", msg)
			}
			return nil, errs.NewKey(errs.CodeConflict, "ai.audio.check_result", msg)
		}
		return out, nil
	})}
}
