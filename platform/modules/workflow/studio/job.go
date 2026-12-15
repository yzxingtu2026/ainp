package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/codeset"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/statemachine"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

const RunJobType = "workflow.execute"
const jobAttempts = 5

func (s *Service) registerRuntime() error {
	const key = "workflow.run_status"
	set := codeset.CodeSet{Key: key, NameKey: "codeset." + key}
	for i, st := range []string{Queued, Running, Succeeded, Failed, Cancelled} {
		set.Items = append(set.Items, codeset.CodeItem{Value: st, LabelKey: "codeset." + key + "." + st, Semantic: codeset.SemanticDefault, Order: i + 1})
	}
	if err := s.app.RegisterCodeSet(set); err != nil {
		return err
	}
	const videoKey = "workflow.video_stage"
	stages := codeset.CodeSet{Key: videoKey, NameKey: "codeset." + videoKey}
	for i, stage := range []aimodelruntime.VideoStage{
		aimodelruntime.StageSubmitting, aimodelruntime.StageSubmitted, aimodelruntime.StageQueued, aimodelruntime.StageGenerating,
		aimodelruntime.StageDownloading, aimodelruntime.StageSaving, aimodelruntime.StageCompleted, aimodelruntime.StageFailed,
		aimodelruntime.StageCancelled, aimodelruntime.StageExpired, aimodelruntime.StageUnknown,
	} {
		stages.Items = append(stages.Items, codeset.CodeItem{Value: string(stage), LabelKey: "codeset." + videoKey + "." + string(stage), Semantic: codeset.SemanticDefault, Order: i + 1})
	}
	if err := s.app.RegisterCodeSet(stages); err != nil {
		return err
	}
	m := statemachine.StateMachine{Key: key, CodeSetKey: key, Terminal: []string{Succeeded, Failed, Cancelled}}
	m.Transitions = []statemachine.Transition{
		{From: Queued, To: Running, Action: "workflow.run"},
		{From: Running, To: Succeeded, Action: "workflow.run"},
		{From: Running, To: Failed, Action: "workflow.run"},
		{From: Queued, To: Cancelled, Action: "workflow.run_cancel"},
		{From: Running, To: Cancelled, Action: "workflow.run_cancel"},
	}
	if err := s.app.RegisterStateMachine(m); err != nil {
		return err
	}
	if s.app.Jobs == nil || s.app.Outbox == nil {
		return nil
	}
	if err := s.registerActionEvents(); err != nil {
		return err
	}
	for _, t := range []string{runRequested, runChanged, sandboxEvent} {
		if err := s.app.Outbox.RegisterDefinition(outbox.Definition{EventType: t, SchemaVersion: 1, Description: "工作流运行状态事件"}); err != nil {
			return err
		}
	}
	if err := s.app.Jobs.Register(job.Definition{Type: RunJobType, Queue: job.QueueDefault, SchemaVersion: 1, Timeout: time.Hour, MaxAttempts: jobAttempts, Description: "执行工作流并从检查点恢复"}, job.HandlerFunc{JobType: RunJobType, Fn: s.handle}); err != nil {
		return err
	}
	return s.app.Outbox.RegisterHandler(outbox.HandlerFunc{HandlerName: "workflow.enqueue_run", Types: []string{runRequested}, Fn: func(ctx context.Context, e outbox.Envelope) error {
		_, err := s.app.Jobs.Enqueuer.Enqueue(ctx, job.EnqueueInput{Type: RunJobType, CausationID: e.ID, IdempotencyKey: e.AggregateID, Payload: RunRequest{e.AggregateID}})
		return err
	}})
}

func (s *Service) handle(ctx context.Context, env job.Envelope, body json.RawMessage, _ job.Reporter) error {
	var req RunRequest
	if err := json.Unmarshal(body, &req); err != nil || req.RunID == "" {
		return job.Permanent(fmt.Errorf("运行标识无效"))
	}
	id := req.RunID
	r, err := s.getRun(ctx, id)
	if err != nil {
		return err
	}
	if r.TriggeredBy != env.ActorID || r.TenantID != env.TenantID {
		return job.Permanent(fmt.Errorf("工作流运行主体不匹配"))
	}
	switch r.Status {
	case Cancelled:
		return job.Cancelled(nil)
	case Failed:
		return job.Permanent(errors.New(r.Error))
	case Succeeded:
		return nil
	}
	// The queue retries the same trusted JobRun with an increasing attempt.
	// Fence stale deliveries without holding a connection during an Action.
	claim := s.db.WithContext(ctx).Model(&WorkflowRun{}).Where("id = ? AND status IN ? AND (worker_job_id = '' OR worker_job_id = ?) AND worker_attempt < ?", id, []string{Queued, Running}, env.ID, env.Attempt).Updates(map[string]any{"worker_job_id": env.ID, "worker_attempt": env.Attempt})
	if claim.Error != nil {
		return claim.Error
	}
	if claim.RowsAffected == 0 {
		return job.Retryable(fmt.Errorf("运行已被其他任务接手"))
	}
	r.WorkerAttempt = env.Attempt
	if err := s.transition(ctx, id, Running, "", nil, env.Attempt); err != nil {
		return err
	}
	var v WorkflowVersion
	if err := s.db.WithContext(ctx).First(&v, "id = ? AND workflow_id = ?", r.VersionID, r.WorkflowID).Error; err != nil {
		return err
	}
	if isDebugSource(r.TriggerSource) {
		if r.GraphSnapshot == nil {
			message := "草稿运行缺少图快照"
			if err := s.transition(ctx, id, Failed, message, nil, env.Attempt); err != nil {
				return err
			}
			return job.Permanent(fmt.Errorf("%s", message))
		}
		v.GraphJSON = *r.GraphSnapshot
	}
	fullGraph := v.GraphJSON
	v.GraphJSON = nodeDebugGraph(v.GraphJSON, r.NodeDebugSnapshot)
	scoped, err := s.db.Tenant(ctx)
	if err != nil {
		return err
	}
	if err := checkConnectors(scoped, v.GraphJSON); err != nil {
		if _, ok := errs.AsAppError(err); !ok {
			return err
		}
		if finishErr := s.transition(ctx, id, Failed, err.Error(), nil, env.Attempt); finishErr != nil {
			return finishErr
		}
		return job.Permanent(err)
	}
	if v.GraphJSON.Sandbox != nil {
		grant, err := s.ValidateJob(ctx, id, "")
		if err == nil {
			var token string
			token, err = s.app.Tokens.IssueRun(r.TenantID, r.ID, auth.RunBinding{Type: auth.WorkflowRun, Owner: grant.Principal}, grant.AuthVersion, time.Now().Add(time.Hour))
			if err == nil {
				ctx = auth.WithWorkflowCredential(ctx, token)
				err = s.auditRoot(ctx, r, grant.UserID, "operations.run_token_issued")
			}
		}
		if err != nil {
			if e := s.transition(ctx, id, Failed, "工作流脚本执行授权已失效", nil, env.Attempt); e != nil {
				return e
			}
			return job.Permanent(err)
		}
	}
	engine := nodeRunner{service: s, run: r, mediaGraph: fullGraph.UsesMedia()}
	var execute func(context.Context) (map[string]json.RawMessage, error)
	if r.TriggerSource == NodeDebug {
		if r.NodeDebugSnapshot == nil || len(v.GraphJSON.Nodes) != 1 {
			message := "节点调试快照无效"
			if err := s.transition(ctx, id, Failed, message, nil, env.Attempt); err != nil {
				return err
			}
			return job.Permanent(fmt.Errorf("%s", message))
		}
		execute = func(ctx context.Context) (map[string]json.RawMessage, error) {
			n := v.GraphJSON.Nodes[0]
			if n.Type == "aggregate" {
				engine.outputs = workflow.NewRunOutputs(fullGraph)
			}
			var out json.RawMessage
			var err error
			if n.Type == "iteration" {
				loop, e := workflowgraph.CompileIteration(ctx, fullGraph, n, s.nodes, &engine, s.actionOutputSchema)
				if e != nil {
					return nil, e
				}
				out, err = engine.ExecuteIteration(ctx, n, r.NodeDebugSnapshot.Upstream, loop)
			} else {
				out, err = engine.ExecuteNode(ctx, n, r.NodeDebugSnapshot.Upstream)
			}
			return map[string]json.RawMessage{n.ID: out}, err
		}
	} else {
		engine.outputs = workflow.NewRunOutputs(v.GraphJSON)
		if env.Attempt > 1 {
			var completed []WorkflowNodeRun
			err := s.db.WithContext(ctx).Select("node_id", "output_json").
				Where("run_id = ? AND status = ? AND parent_run_id IS NULL", id, Succeeded).Find(&completed).Error
			if err != nil {
				return err
			}
			for _, row := range completed {
				engine.outputs.Record(row.NodeID, string(row.OutputJSON))
			}
		}
		program, compileErr := workflowgraph.Compile(ctx, v.GraphJSON, s.nodes, &engine, checkpoints{s, id, env.Attempt}, s.actionOutputSchema)
		err = compileErr
		if err == nil {
			execute = func(ctx context.Context) (map[string]json.RawMessage, error) { return program.Run(ctx, id) }
		}
	}
	var outputs map[string]json.RawMessage
	if err == nil {
		execCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(300 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-execCtx.Done():
					return
				case <-ticker.C:
					var row struct {
						Status        string
						WorkerAttempt int
					}
					err := s.db.WithContext(execCtx).Model(&WorkflowRun{}).Select("status", "worker_attempt").Take(&row, "id = ?", id).Error
					if err != nil {
						continue
					}
					if row.Status != Running || row.WorkerAttempt != env.Attempt {
						cancel()
						return
					}
				}
			}
		}()
		outputs, err = execute(execCtx)
		cancel()
		<-done
	}
	if ctx.Err() != nil {
		if env.Attempt >= jobAttempts {
			finishCtx := context.WithoutCancel(ctx)
			current, readErr := s.getRun(finishCtx, id)
			if readErr != nil {
				return readErr
			}
			switch current.Status {
			case Succeeded:
				return nil
			case Failed:
				return job.Permanent(errors.New(current.Error))
			case Cancelled:
				return job.Cancelled(nil)
			}
			msg := "工作流执行超时，已达最大尝试次数"
			if errors.Is(ctx.Err(), context.Canceled) {
				msg = "工作流执行已中止，已达最大尝试次数"
			}
			if finishErr := s.transition(finishCtx, id, Failed, msg, nil, env.Attempt); finishErr != nil {
				return finishErr
			}
			return job.Permanent(errors.New(msg))
		}
		return ctx.Err()
	}
	if err != nil {
		current, readErr := s.getRun(ctx, id)
		if readErr != nil {
			return readErr
		}
		if current.Status == Cancelled {
			return job.Cancelled(nil)
		}
		msg := "工作流执行失败"
		var failure *nodeFailure
		if errors.As(err, &failure) {
			msg = failure.Error()
		} else if env.Attempt < jobAttempts {
			return job.Retryable(fmt.Errorf("工作流检查点或存储暂不可用：%w", err))
		}
		if finishErr := s.transition(ctx, id, Failed, msg, nil, env.Attempt); finishErr != nil {
			return finishErr
		}
		return job.Permanent(errors.New(msg))
	}
	raw, err := v.GraphJSON.RunOutput(outputs)
	if err != nil {
		return err
	}
	return s.transition(ctx, id, Succeeded, "", raw, env.Attempt)
}

func (s *Service) triggerActor(ctx context.Context, r WorkflowRun) (*auth.Context, error) {
	if s.app.Authorization == nil {
		return nil, auth.ErrAuthorizationInvalid
	}
	principal := auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: r.TriggeredBy}
	req := auth.AuthorizationRequest{TenantID: r.TenantID, Principal: principal, PrincipalID: r.TriggeredBy, Realm: auth.RealmTenant, SessionID: r.SessionID, AuthVersion: r.AuthVersion, ClientSurface: r.ClientSurface, Audience: r.Audience}
	snap, err := s.app.Authorization.LoadAuthorization(ctx, req)
	if err != nil || snap == nil || snap.TenantID != r.TenantID || snap.PrincipalID != r.TriggeredBy || snap.AuthVersion != r.AuthVersion {
		return nil, auth.ErrAuthorizationInvalid
	}
	return &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: r.TenantID, Principal: principal, PrincipalID: r.TriggeredBy, Permissions: snap.Permissions, Roles: snap.Roles, OrgID: snap.OrgID, DeptID: snap.DeptID, SessionID: r.SessionID, AuthVersion: r.AuthVersion, ClientSurface: r.ClientSurface, Audience: r.Audience, Client: "workflow", TraceID: r.ID, RequestID: auth.MustFromContext(ctx).RequestID, WorkflowRunID: r.ID, WorkflowDepth: r.Depth, AgentRunID: r.AgentRunID, ToolInvocationID: r.ToolInvocationID}, nil
}
