// Package sandboxexec projects the sandbox shell tool only while the tenant
// has an online runner, and dispatches confirmed commands through the job channel.
package sandboxexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/validation"
)

const (
	ToolID   = "builtin:sandbox_exec"
	TaskType = protocol.ExecTaskType
)

type Input struct {
	Labels         []string `json:"labels,omitempty" validate:"max=32,dive,required,max=64" description:"Optional runs-on labels. One online runner must declare ALL requested labels (case-sensitive). Omit or leave empty for any online runner."`
	Async          bool     `json:"async,omitempty" description:"Run in the background and report the result in a new turn. By default, wait in this turn with streaming output."`
	Command        string   `json:"command" validate:"required,max=65536" description:"Shell command to run inside the tenant sandbox runner"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty" description:"Optional execution timeout in seconds; defaults to the platform configuration and is bounded by its maximum"`
	Workdir        string   `json:"workdir,omitempty" validate:"omitempty,max=512" description:"Optional working directory relative to your sandbox home directory; absolute paths and .. segments are rejected"`
}

type taskPayload struct {
	JobID          string `json:"job_id"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type Slot struct {
	actions        *action.Registry
	directory      protocol.Directory
	jobs           protocol.Dispatcher
	defaultTimeout time.Duration
	maxTimeout     time.Duration
}

func New(directory protocol.Directory, jobs protocol.Dispatcher, defaultTimeout, maxTimeout time.Duration) *Slot {
	if defaultTimeout <= 0 {
		defaultTimeout = time.Minute
	}
	if maxTimeout <= 0 {
		maxTimeout = 10 * time.Minute
	}
	if defaultTimeout > maxTimeout {
		defaultTimeout = maxTimeout
	}
	return &Slot{directory: directory, jobs: jobs, defaultTimeout: defaultTimeout, maxTimeout: maxTimeout}
}

// WithActions binds the live registry, including downstream Actions registered
// after the slot. No user projection is retained on the shared slot.
func (s *Slot) WithActions(actions *action.Registry) *Slot {
	s.actions = actions
	return s
}

func (*Slot) Definition() aitool.Definition {
	const summary = "在租户沙箱运行器中执行 shell 命令并返回 stdout/stderr。仅当租户有在线运行器时可见；命令在节点隔离环境中运行，可使用预装工具链（python/node/pip/pnpm 等）与网络。默认在本轮等待并实时显示输出。长命令可设 async=true 后台执行，对话可立即继续，结束后自动唤醒新一轮汇报结果。超时或断线不会自动重试。"
	return aitool.Definition{
		ID: ToolID, Name: "sandbox.exec", Source: aitool.SourceBuiltin, RuntimeRef: "sandbox.exec",
		TitleForHuman: "沙箱执行命令", DescriptionForHuman: summary, DescriptionForLLM: summary, ResultSummary: "沙箱命令执行完成",
		Capability: "ai", Tags: []string{"shell", "sandbox", "exec", "沙箱", "命令", "终端"}, InputSchema: protocol.WithLabelLimits(action.SchemaFor[Input]()),
		Risk: aitool.RiskMedium, SideEffect: aitool.SideEffectExternal, RequiresConfirmation: true,
		BindingMode: aitool.BindingForbidden, LoadingMode: aitool.LoadingDirect, AsyncMode: aitool.AsyncWait,
		ClientSurfaces: []string{auth.TenantConsoleSurface}, SchemaVersion: 1, Status: "enabled",
	}
}

func (*Slot) DiscoveryMode() aitool.DiscoveryMode { return aitool.DiscoveryDirect }

func (*Slot) Metadata() aitool.RuntimeMetadata {
	return aitool.RuntimeMetadata{StepType: "tool_execute", InvocationClass: "sandbox_exec", BudgetCategory: "sandbox_exec", MaxCallsPerRun: 20,
		FailureCategories: []string{"invalid_request", "runner_unavailable", "dispatch_failed", "execution_failed", "timeout", "cancelled", "output_limit", "env_unavailable", "runner_disconnected"}}
}

func (s *Slot) online(ctx context.Context, tenantID string) []protocol.OnlineRunner {
	if s.directory == nil || tenantID == "" {
		return nil
	}
	runners, err := s.directory.OnlineRunners(ctx, tenantID)
	if err != nil {
		return nil
	}
	return runners
}

func (s *Slot) Project(ctx context.Context, scope aitool.RuntimeScope, d aitool.Definition) (aitool.Definition, bool, error) {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	allowed := ac.Authenticated && ac.TenantID == scope.TenantID && ac.PrincipalID == scope.PrincipalID && ac.ClientSurface == auth.TenantConsoleSurface && scope.AgentRunID != ""
	if !allowed {
		return d, false, nil
	}
	online := s.online(ctx, ac.TenantID)
	if len(online) == 0 {
		return d, false, nil
	}
	labels := []string{}
	for _, runner := range online {
		labels = append(labels, runner.Labels...)
	}
	slices.Sort(labels)
	data, _ := json.Marshal(slices.Compact(labels))
	const summaryKey = "runner.exec_summary"
	if summary := i18n.T(ac.Language, summaryKey); summary != summaryKey {
		d.DescriptionForLLM = summary
	}
	d.DescriptionForLLM += runGuide(ac, action.ProjectRunActions(s.actions, ac), data)
	return d, true, nil
}

func fail(category, summary string) (*aitool.Result, error) {
	return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: summary, ErrorCategory: category}, nil
}

func (s *Slot) Execute(ctx context.Context, _ aitool.LoadedTool, args json.RawMessage) (*aitool.Result, error) {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	scope := aitool.ScopeIDFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" || ac.ClientSurface != auth.TenantConsoleSurface || scope == "" || ac.AgentRunID == "" || ac.ToolInvocationID == "" {
		return fail("invalid_request", "沙箱执行需要在活跃的租户会话中进行")
	}
	var input Input
	if json.Unmarshal(args, &input) != nil || strings.TrimSpace(input.Command) == "" || len(input.Command) > 65536 || !protocol.ValidWorkdir(input.Workdir) {
		return fail("invalid_request", "命令不能为空且不超过 65536 字节；工作目录只能是相对路径，不允许绝对路径或 .. 穿越")
	}
	if validation.Struct(input) != nil {
		return fail("invalid_request", "最多指定 32 个运行器标签，每个标签须为 1 至 64 个字符")
	}
	timeout := s.defaultTimeout
	if input.TimeoutSeconds != 0 {
		if input.TimeoutSeconds < 0 || time.Duration(input.TimeoutSeconds)*time.Second > s.maxTimeout {
			return fail("invalid_request", fmt.Sprintf("超时秒数无效，允许范围 1 到 %d 秒", int(s.maxTimeout/time.Second)))
		}
		timeout = time.Duration(input.TimeoutSeconds) * time.Second
	}
	runnerID := protocol.SelectRunner(s.online(ctx, ac.TenantID), "", input.Labels)
	if runnerID == "" {
		if len(input.Labels) > 0 {
			return fail("runner_unavailable", fmt.Sprintf("没有满足标签 %v 的在线运行器，命令未派发", input.Labels))
		}
		return fail("runner_unavailable", "当前租户没有在线的沙箱运行器，命令未派发。请在后台「AI运行器」页面部署并确认节点在线后重试")
	}
	if s.jobs == nil {
		return fail("dispatch_failed", "沙箱作业通道不可用，命令未派发，请稍后重试")
	}
	receipt, err := s.jobs.Create(ctx, protocol.Submit{
		RunnerID: runnerID, RunID: ac.AgentRunID, InvocationID: ac.ToolInvocationID,
		Command: input.Command, Workdir: input.Workdir, Timeout: timeout,
	})
	if err != nil {
		summary := "沙箱作业派发失败，命令未执行，未自动重试"
		var appErr *errs.AppError
		if errors.As(err, &appErr) && appErr.Message != "" {
			summary = appErr.Message
		}
		return fail("dispatch_failed", summary)
	}
	seconds := int(timeout / time.Second)
	payload, err := json.Marshal(taskPayload{JobID: receipt.ID, TimeoutSeconds: seconds})
	if err != nil {
		return nil, err
	}
	mode := aitool.AsyncWait
	if input.Async {
		mode = aitool.AsyncDetached
	}
	// Leave time for the job timeout to settle before the task deadline.
	return &aitool.Result{Status: aitool.ResultStatusBackgroundTaskRequested, Summary: "沙箱命令已派发",
		Data: aitool.BackgroundTaskRequest{Mode: mode, TaskType: TaskType, Payload: payload, TimeoutSeconds: seconds + 60}}, nil
}

func failureCategory(receipt protocol.Receipt) string {
	switch receipt.FailureCategory {
	case protocol.JobTimeout:
		return "timeout"
	case protocol.JobCancelled:
		return "cancelled"
	case protocol.OutputLimit:
		return "output_limit"
	case protocol.EnvUnavailable:
		return "env_unavailable"
	case protocol.RunnerDisconnected, protocol.LeaseExpired:
		return "runner_disconnected"
	default:
		return "execution_failed"
	}
}

// Executor waits for the dispatched job and persists the full bounded result on
// the task so the wake path can deliver stdout/stderr to the model. Execution is
// never retried: side effects are not idempotent.
func Executor(jobs protocol.Dispatcher, persist func(context.Context, string, *aitool.Result) error) job.TaskExecutor {
	return func(ctx context.Context, payload json.RawMessage, _ job.Reporter) (string, string, error) {
		ac := action.NormalizeActor(auth.MustFromContext(ctx))
		taskID := job.TaskIDFromContext(ctx)
		if !ac.Authenticated || ac.TenantID == "" || taskID == "" || jobs == nil || persist == nil {
			return "", "", job.ClassifiedPermanent("execution_failed", "execute", "沙箱执行依赖不可用，未自动重试", nil)
		}
		var input taskPayload
		if json.Unmarshal(payload, &input) != nil || input.JobID == "" {
			return "", "", job.ClassifiedPermanent("invalid_request", "request", "沙箱任务载荷无效，未自动重试", nil)
		}
		receipt, err := jobs.Wait(ctx, input.JobID)
		if err != nil {
			if ctx.Err() == nil {
				return "", "", job.ClassifiedPermanent("execution_failed", "wait", "沙箱作业状态不可读，执行结果不确定，未自动重试", nil)
			}
			// Wait already cancelled the job on context loss; persist the
			// fail-closed outcome with a detached context so the wake carries it.
			category, summary := "cancelled", "沙箱作业已取消，执行结果不确定，未自动重试"
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				category, summary = "timeout", "沙箱作业已超时，执行结果不确定，未自动重试"
			}
			result := &aitool.Result{Status: aitool.ResultStatusFailed, Summary: summary, ErrorCategory: category, Data: map[string]any{"job_id": input.JobID, "status": protocol.Cancelled}}
			_ = persist(context.WithoutCancel(ctx), taskID, result)
			return "", "", ctx.Err()
		}
		data := map[string]any{"job_id": receipt.ID, "status": receipt.Status, "stdout": receipt.Stdout, "stderr": receipt.Stderr, "failure_category": receipt.FailureCategory}
		if receipt.ExitCode != nil {
			data["exit_code"] = *receipt.ExitCode
		}
		bounded, truncation := aitool.SanitizeData(data, aitool.DefaultResultBudgetBytes)
		result := &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: receipt.Summary, Data: bounded, Truncated: truncation != nil, Truncation: truncation}
		if receipt.Status != protocol.Completed {
			result.Status = aitool.ResultStatusFailed
			result.ErrorCategory = failureCategory(receipt)
		}
		if err := persist(context.WithoutCancel(ctx), taskID, result); err != nil {
			return "", "", job.Retryable(err)
		}
		if receipt.Status == protocol.Completed {
			return "", receipt.Summary, nil
		}
		if receipt.Status == protocol.Cancelled {
			return "", receipt.Summary, job.Cancelled(errors.New("sandbox job cancelled"))
		}
		return "", receipt.Summary, job.ClassifiedPermanent(result.ErrorCategory, "execute", receipt.Summary, nil)
	}
}
