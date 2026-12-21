package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/notification"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
)

const BackgroundTaskJobType = "ai.background_task.execute"

type backgroundTaskJobPayload struct {
	TaskID string `json:"task_id"`
}

func registerBackgroundTaskRuntime(a *app.App, runtime *AgentRuntimeService) error {
	if err := a.RegisterNotification(notification.Definition{Key: "ai.background_task_finished", Category: "ai", Surface: notification.SurfaceTenant,
		NameKey: "notification.ai.background_task_finished.name", DescriptionKey: "notification.ai.background_task_finished.description", Priority: notification.PriorityNormal,
		AllowedChannels: []notification.Channel{notification.ChannelInApp}, DefaultChannels: []notification.Channel{notification.ChannelInApp},
		Variables: notification.VariableSchema{Fields: []notification.VariableField{{Name: "task_id", Type: "string", Required: true}, {Name: "status", Type: "string", Required: true}}},
		Templates: &notification.TemplateDefinition{Version: 1, Variants: map[string]notification.ChannelTemplate{
			"in_app:zh-CN": {Channel: notification.ChannelInApp, Locale: "zh-CN", InApp: &notification.InAppTemplate{Title: "后台任务已结束", Body: "任务 {{.task_id}} 状态：{{.status}}。", Icon: "mdi:check-circle-outline"}},
			"in_app:en":    {Channel: notification.ChannelInApp, Locale: "en", InApp: &notification.InAppTemplate{Title: "Background task finished", Body: "Task {{.task_id}}: {{.status}}.", Icon: "mdi:check-circle-outline"}},
		}},
	}); err != nil {
		return err
	}
	if err := a.RegisterNotification(notification.Definition{Key: "ai.audio_generated", Category: "ai", Surface: notification.SurfaceTenant,
		NameKey: "notification.ai.audio_generated.name", DescriptionKey: "notification.ai.audio_generated.description", Priority: notification.PriorityNormal,
		AllowedChannels: []notification.Channel{notification.ChannelInApp}, DefaultChannels: []notification.Channel{notification.ChannelInApp},
		Variables: notification.VariableSchema{Fields: []notification.VariableField{{Name: "message", Type: "string", Required: true}}},
		Templates: &notification.TemplateDefinition{Version: 1, Variants: map[string]notification.ChannelTemplate{
			"in_app:zh-CN": {Channel: notification.ChannelInApp, Locale: "zh-CN", InApp: &notification.InAppTemplate{Title: "助手音频", Body: "{{.message}}", Icon: "mdi:music-note"}},
			"in_app:en":    {Channel: notification.ChannelInApp, Locale: "en", InApp: &notification.InAppTemplate{Title: "Assistant audio", Body: "Audio is ready to play in the conversation.", Icon: "mdi:music-note"}},
		}},
	}); err != nil {
		return err
	}
	if a.Outbox != nil {
		if err := a.Outbox.RegisterDefinition(outbox.Definition{EventType: backgroundTaskRequestedEvent, SchemaVersion: 1, Description: "Background task requested"}); err != nil {
			return err
		}
		if err := a.Outbox.RegisterDefinition(outbox.Definition{EventType: backgroundTaskTerminalEvent, SchemaVersion: 1, Description: "Background task terminal"}); err != nil {
			return err
		}
		if err := a.Outbox.RegisterHandler(outbox.HandlerFunc{HandlerName: "ai.enqueue_background_task", Types: []string{backgroundTaskRequestedEvent}, Fn: func(ctx context.Context, env outbox.Envelope) error {
			if a.Jobs == nil || !a.Jobs.Enabled {
				return job.ErrUnavailable
			}
			// Identity here is from the committed Outbox envelope. The worker will
			// subsequently use its trusted JobRun and task row.
			ctx = auth.WithContext(ctx, &auth.Context{TenantID: env.TenantID, Realm: auth.NormalizeRealm(auth.Realm(env.Realm)), PrincipalID: env.ActorID, Principal: env.Principal, ClientSurface: env.ClientSurface, Audience: env.Audience, RequestID: env.CorrelationID, Authenticated: true, Client: "outbox"})
			var request struct {
				Observe bool `json:"observe"`
			}
			if err := json.Unmarshal(env.Payload, &request); err != nil {
				return err
			}
			var delay time.Duration
			if request.Observe {
				delay = 5 * time.Second
			}
			_, err := a.Jobs.Enqueuer.Enqueue(ctx, job.EnqueueInput{ProcessIn: delay, Type: BackgroundTaskJobType, IdempotencyKey: env.ID + ":" + BackgroundTaskJobType, CausationID: env.ID, Payload: backgroundTaskJobPayload{TaskID: env.AggregateID}})
			return err
		}}); err != nil {
			return err
		}
		if err := a.Outbox.RegisterHandler(outbox.HandlerFunc{HandlerName: "ai.deliver_background_task", Types: []string{backgroundTaskTerminalEvent}, Fn: func(ctx context.Context, env outbox.Envelope) error {
			return runtime.DeliverDetachedTask(taskContextFromEnvelope(ctx, env), env.AggregateID)
		}}); err != nil {
			return err
		}
	}
	if a.Jobs != nil {
		return a.Jobs.Register(job.Definition{Type: BackgroundTaskJobType, SchemaVersion: 1, Queue: job.QueueAI, MaxAttempts: 3, Timeout: 24 * time.Hour, Description: "Execute one durable AI background task"}, job.HandlerFunc{JobType: BackgroundTaskJobType, Fn: func(ctx context.Context, env job.Envelope, payload json.RawMessage, reporter job.Reporter) error {
			var p backgroundTaskJobPayload
			if err := json.Unmarshal(payload, &p); err != nil || p.TaskID == "" {
				if err == nil {
					err = errors.New("task id required")
				}
				return job.Permanent(err)
			}
			// Worker envelope originates from the trusted JobRun, not Redis data.
			ctx = auth.WithContext(ctx, &auth.Context{TenantID: env.TenantID, Realm: auth.NormalizeRealm(env.Realm), PrincipalID: env.ActorID, Principal: env.Principal, ClientSurface: env.ClientSurface, Audience: env.Audience, RequestID: env.CorrelationID, Authenticated: true, Client: "job"})
			if err := runtime.executeBackgroundTask(ctx, p.TaskID, reporter); err != nil {
				return err
			}
			return reporter.SetResultRef(ctx, "ai_background_task:"+p.TaskID)
		}})
	}
	return nil
}

func backgroundTaskActionMeta(id, name, path string, mutate bool) action.Metadata {
	audit := mutate
	var ai *action.AIMeta
	var completion action.CompletionFields
	if mutate {
		completion = action.CompletionFields{Output: []string{"kind", "status"}, Resource: true}
		ai = &action.AIMeta{ExposeTool: true, ToolTitle: name, Summary: "Cancel one of the current user's background tasks by ID", HumanDescription: name, ResultSummary: "Background task cancelled", Risk: "high", SideEffect: "write", RequiresConfirmation: true, InputSchema: action.InputSchemaFor[BackgroundTaskIDRequest](), OutputSchema: action.SchemaFor[BackgroundTask](), Tags: []string{"task", "cancel"}}
	} else if id == ActionBackgroundTaskList {
		ai = &action.AIMeta{ExposeTool: true, ToolTitle: name, Summary: "List the current user's background tasks, optionally filtered by conversation or status", HumanDescription: name, ResultSummary: "Background tasks listed", Risk: "low", SideEffect: "read", InputSchema: action.InputSchemaFor[BackgroundTaskListRequest](), OutputSchema: action.SchemaFor[[]BackgroundTask](), Tags: []string{"task", "list"}}
	} else {
		ai = &action.AIMeta{ExposeTool: true, ToolTitle: name, Summary: "Get one of the current user's background tasks by ID", HumanDescription: name, ResultSummary: "Background task returned", Risk: "low", SideEffect: "read", InputSchema: action.InputSchemaFor[BackgroundTaskIDRequest](), OutputSchema: action.SchemaFor[BackgroundTask](), Tags: []string{"task", "detail"}}
	}
	return action.Metadata{Capability: "ai", Access: action.AccessAuthenticated, Name: name, Description: name, PermissionGroup: "ai.agent_runtime", PermissionGroupName: "Agent Runtime", Audit: &audit, AI: ai, CompletionFields: completion, WorkflowExcluded: mutate, HTTP: &action.HTTPMeta{Method: "POST", Path: path}}
}
