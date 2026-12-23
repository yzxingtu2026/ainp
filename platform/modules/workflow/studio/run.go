package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

const (
	DraftDebug      = "draft_debug"
	NodeDebug       = "node_debug"
	MaxTriggerDepth = 3
	Queued          = "queued"
	Running         = "running"
	Succeeded       = "succeeded"
	Failed          = "failed"
	Cancelled       = "cancelled"
	runRequested    = "workflow.run_requested.v1"
	runChanged      = "workflow.run_changed.v1"
)

type StartRequest struct {
	Background bool `json:"background,omitempty" validate:"omitempty" title:"在后台交付正式运行结果"`
	CodeRequest
	Input map[string]json.RawMessage `json:"input,omitempty" validate:"omitempty" title:"运行输入"`
}
type DraftRunRequest struct {
	RevisionRequest
	Input map[string]json.RawMessage `json:"input,omitempty" validate:"omitempty" title:"运行输入"`
}
type RunListRequest struct {
	VersionListRequest
	TriggerSource string `json:"trigger_source,omitempty" validate:"omitempty,oneof=manual workflow assistant action_event draft_debug node_debug" title:"触发来源"`
}
type RunRequest struct {
	RunID string `json:"run_id" validate:"required" title:"运行标识"`
}

func runAction(s *Service) action.Action {
	a := management[WorkflowRun]("run", "运行工作流", "write", s.Start)
	ai := a.Meta.AI
	// A queued run has no output yet. A successful version always returns an object.
	var schema map[string]any
	_ = json.Unmarshal(ai.OutputSchema, &schema)
	schema["properties"].(map[string]any)["output_json"] = map[string]any{
		"title": "工作流输出", "type": []string{"object", "null"},
		"description": "成功时为结束节点的映射对象，分支跳过结束节点时为空对象；无结束节点时按节点标识返回原有输出。",
	}
	ai.OutputSchema, _ = json.Marshal(schema)
	ai.ExclusionReason = ""
	ai.ExposeTool = true
	ai.AlwaysConfirm = true
	ai.AsyncMode = string(aitool.AsyncDetached)
	ai.Operation = action.AIOperationCreate
	ai.Batch = &action.AIBatchMeta{Mode: action.AIBatchAsyncJob}
	ai.ToolTitle = "运行工作流"
	ai.Summary = "先调用 workflow.get 读取已发布版本的 input_schema，按必填字段和类型组装 input，再启动工作流。默认返回运行标识和排队状态；用户要求后台通知时传 background=true。每次调用均需确认实际影响和费用。"
	ai.HumanDescription = "根据 workflow.get 返回的输入字段，使用当前账号执行已启用的工作流，可能修改业务数据"
	ai.ResultSummary = "输入按 workflow.get 的 input_schema 校验，通过后返回运行标识及排队状态。按运行标识查询成功记录的 output_json：有结束节点时读取映射字段（分支跳过时为空对象），否则按节点标识读取输出"
	return a
}

func (s *Service) Start(ctx context.Context, req StartRequest) (any, error) {
	return s.start(ctx, req, 0, nil)
}
func (s *Service) DraftRun(ctx context.Context, req DraftRunRequest) (any, error) {
	return s.start(ctx, StartRequest{CodeRequest: req.CodeRequest, Input: req.Input}, req.Revision, nil)
}
func (s *Service) start(ctx context.Context, req StartRequest, draftRevision int64, debug *NodeDebugSnapshot) (any, error) {
	if err := s.runAdmission(ctx); err != nil {
		return nil, err
	}
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	depth := ac.WorkflowDepth + 1
	if req.Input == nil {
		req.Input = map[string]json.RawMessage{}
	}
	input, err := json.Marshal(req.Input)
	if err != nil {
		return nil, err
	}
	toolCall := aitool.ScopeIDFromContext(ctx) != ""
	asyncCall := toolCall && (draftRevision != 0 || debug != nil || req.Background)
	if asyncCall && !ac.HasPermission("workflow.run_get") {
		return nil, errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权读取异步运行结果")
	}
	if (toolCall && ac.ToolInvocationID == "") || (asyncCall && (ac.AgentRunID == "" || s.app.StageApprovedBackgroundTask == nil)) {
		return nil, errs.NewKey(errs.CodeConflict, "workflow.test.unavailable", "工作流任务恢复不可用")
	}
	source := "manual"
	if ac.WorkflowRunID != "" {
		source = "workflow"
	} else if ac.AgentRunID != "" || ac.Client == "agent" {
		source = "assistant"
	}
	isDraft := draftRevision != 0 || debug != nil
	if isDraft {
		source = DraftDebug
	}
	if debug != nil {
		source = NodeDebug
	}
	r := WorkflowRun{ID: uuid.NewString(), TriggeredBy: ac.PrincipalID, TriggerSource: source, SessionID: ac.SessionID, AuthVersion: ac.AuthVersion, Audience: ac.Audience, ClientSurface: ac.ClientSurface, AgentRunID: ac.AgentRunID, ToolInvocationID: ac.ToolInvocationID, Depth: depth, NodeDebugSnapshot: debug, RunSnapshot: RunSnapshot{Status: Queued, StartedAt: time.Now().UTC(), InputJSON: input}}
	var task aitool.BackgroundTaskRequest
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var w Workflow
		if err := tx.Select("id").Where("code = ?", req.Code).First(&w).Error; err != nil {
			return err
		}
		// Serialize admission with deletion so no run can be queued after the active-run check.
		if err := dblock.LockRowsForUpdate(tx, "workflows", ac.TenantID, []string{w.ID}); err != nil {
			return err
		}
		if err := tx.First(&w, "id = ?", w.ID).Error; err != nil {
			return err
		}
		if !isDraft && (!w.Enabled || w.PublishedVersionID == nil) {
			return errs.New(errs.CodeConflict, "工作流未启用或尚未发布")
		}
		r.WorkflowID = w.ID
		scoped, err := tenant.TenantDB(ctx, tx)
		if err != nil {
			return err
		}
		var v WorkflowVersion
		if isDraft {
			if draftRevision != 0 && w.Revision != draftRevision {
				return errs.NewKey(errs.CodeRevisionConflict, "common.revision_conflict", "工作流已被其他请求修改")
			}
			v, err = latest(scoped, w.ID)
			if err != nil {
				return err
			}
			if v.Status != Draft {
				return errs.NewKey(errs.CodeConflict, "workflow.no_debug_draft", "没有可试运行的草稿")
			}
			validate := func() error { _, err := s.preflight(ctx, scoped, w, v.GraphJSON, "run", true); return err }
			if debug != nil {
				if debug.SourceRunID != "" {
					if err := s.historyUpstream(ctx, scoped, w, v, debug); err != nil {
						return err
					}
				}
				if toolCall || debug.SourceRunID != "" {
					for _, raw := range debug.Upstream {
						if _, err := s.resolveRunValue(ctx, json.RawMessage(raw), false); err != nil {
							return err
						}
					}
				}
				validate = func() error {
					n, err := s.debugNode(ctx, v.GraphJSON, *debug)
					if err != nil {
						return err
					}
					if err := nodeDebugGraph(v.GraphJSON, debug).ValidateLanguage(s.nodes, i18n.FromCtx(ctx)); err != nil {
						return err
					}
					if n.Type == "iteration" {
						if _, err := workflowgraph.CompileIteration(ctx, v.GraphJSON, n, s.nodes, nil, s.actionOutputSchema); err != nil {
							return err
						}
					}
					return s.validateCallerExecution(ctx, nodeDebugGraph(v.GraphJSON, debug))
				}
			}
			if err := validate(); err != nil {
				return graphValidation(err, v.GraphJSON)
			}
			r.DraftRevision = &w.Revision
			r.GraphSnapshot = &v.GraphJSON
			r.VersionID = v.ID
		} else {
			r.VersionID = *w.PublishedVersionID
			if err := tx.Select("id", "graph_json").First(&v, "id = ? AND workflow_id = ?", r.VersionID, w.ID).Error; err != nil {
				return err
			}
			// A caller missing the script grant must receive a permission error
			// before graph diagnostics convert admission failures to validation.
			if err := s.validateSandbox(ac, v.GraphJSON.Sandbox); err != nil {
				return err
			}
			if _, err := s.preflight(ctx, scoped, w, v.GraphJSON, "run", false); err != nil {
				return graphValidation(err, v.GraphJSON)
			}
		}
		if toolCall {
			verb := runVerb(isDraft, debug)
			impact, err := s.executionImpact(ctx, scoped, w, v, debug)
			if err != nil {
				return err
			}
			if !aitool.MatchesApprovedImpact(ctx, "action:workflow."+verb, impact.hash) {
				return editConflict()
			}
			input, err = s.resolveRunValue(ctx, input, ac.AgentRunID != "")
			if err != nil {
				return err
			}
			if isDraft {
				var count int64
				if err := tx.Model(&WorkflowRun{}).Where("agent_run_id=? AND workflow_id=? AND trigger_source IN ?", ac.AgentRunID, w.ID, []string{DraftDebug, NodeDebug}).Count(&count).Error; err != nil {
					return err
				}
				if count >= 2 {
					return errs.NewKey(errs.CodeConflict, "workflow.test.budget", "当前对话运行已用完两次测试额度")
				}
			}
		}
		r.InputJSON, err = s.prepareRunInput(ctx, ac, v.GraphJSON, input)
		if err != nil {
			return err
		}
		executionGraph := nodeDebugGraph(v.GraphJSON, debug)
		if debug != nil {
			if err := checkConnectors(scoped, executionGraph); err != nil {
				return err
			}
		}
		if grant := executionGraph.Sandbox; grant != nil {
			if isDraft {
				if err := s.validateSandbox(ac, grant); err != nil {
					return err
				}
			}
			owner, err := s.currentOwner(ctx, w.OwnerID)
			if err != nil {
				return err
			}
			r.OwnerAuthVersion = owner.AuthVersion
		}
		if err := tx.Create(&r).Error; err != nil {
			return err
		}
		if asyncCall {
			mode := aitool.AsyncWait
			if req.Background {
				mode = aitool.AsyncDetached
			}
			payload, err := json.Marshal(RunRequest{RunID: r.ID})
			if err != nil {
				return err
			}
			task = aitool.BackgroundTaskRequest{TaskType: workflow.RunObservationTask, Payload: payload, Mode: mode, TimeoutSeconds: 3600}
			if err := s.app.StageApprovedBackgroundTask(ctx, tx, task, "workflow_run:"+r.ID); err != nil {
				return err
			}
		}
		return s.event(ctx, tx, runRequested, r.ID, Queued)
	})
	if err != nil {
		return nil, translateDB(err)
	}
	auth.MustFromContext(ctx).SetAuditResource("workflow_run", r.ID)
	if asyncCall {
		return task, nil
	}
	if toolCall {
		return aitool.ImmediateActionResult{Data: r}, nil
	}
	return r, nil
}

// prepareRunInput validates shape and, when the manual schema declares media
// fields, fixes each reference against the attachment service under the
// triggering principal. Generation nodes re-authorize again at consumption.
func (s *Service) prepareRunInput(ctx context.Context, actor *auth.Context, g workflow.Graph, input json.RawMessage) (json.RawMessage, error) {
	schema, err := g.ManualInputSchema()
	if err != nil {
		return nil, err
	}
	if schema == nil || !schema.HasMedia() {
		return g.PrepareInput(input)
	}
	var lookup workflow.MediaInfoLookup
	if s.app.WorkflowInputAttachments != nil {
		lookup = func(ctx context.Context, id string) (workflow.MediaInfo, error) {
			return s.app.WorkflowInputAttachments(auth.WithContext(ctx, actor), id)
		}
	}
	return g.PrepareInputWithMedia(ctx, input, lookup)
}

func (s *Service) event(ctx context.Context, tx *gorm.DB, kind, id, status string) error {
	_, err := s.app.Outbox.Writer.Append(ctx, tx, outbox.AppendInput{EventType: kind, AggregateType: "workflow_run", AggregateID: id, Payload: struct {
		Status string `json:"status"`
	}{status}})
	return err
}

func (s *Service) getRun(ctx context.Context, id string) (WorkflowRun, error) {
	var r WorkflowRun
	err := s.db.WithContext(ctx).First(&r, "id = ?", id).Error
	return r, translateDB(err)
}
func (s *Service) RunGet(ctx context.Context, req RunRequest) (any, error) {
	run, err := s.getRun(ctx, req.RunID)
	if err == nil && aitool.ScopeIDFromContext(ctx) != "" {
		return s.runSummary(ctx, run)
	}
	if err != nil || !auth.MustFromContext(ctx).HasPermission("workflow.node_run_list") {
		return run, err
	}
	var nodes []WorkflowNodeRun
	err = s.db.WithContext(ctx).Select("id", "node_id", "parent_run_id", "item_index", "video_task").
		Where("run_id=? AND video_task IS NOT NULL", run.ID).Order("started_at ASC, id ASC").Find(&nodes).Error
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, node := range nodes {
		if progress := node.VideoTask.progress(now); progress != nil {
			run.VideoTasks = append(run.VideoTasks, VideoNodeProgress{node.ID, node.NodeID, node.ParentRunID, node.ItemIndex, *progress})
		}
	}
	return run, nil
}

func (s *Service) RunCancel(ctx context.Context, req RunRequest) (any, error) {
	err := s.transition(ctx, req.RunID, Cancelled, "工作流已取消", nil, 0)
	if err != nil {
		return nil, err
	}
	auth.MustFromContext(ctx).SetAuditResource("workflow_run", req.RunID)
	run, err := s.getRun(ctx, req.RunID)
	if err == nil && aitool.ScopeIDFromContext(ctx) != "" {
		return RunSummary{RunID: run.ID, Status: run.Status}, nil
	}
	return run, err
}

func (s *Service) transition(ctx context.Context, id, to, message string, output json.RawMessage, attempt int) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r WorkflowRun
		if err := tx.First(&r, "id = ?", id).Error; err != nil {
			return translateDB(err)
		}
		if attempt != 0 && r.WorkerAttempt != attempt {
			return fmt.Errorf("运行已由新任务接手")
		}
		if r.Status == to {
			return nil
		}
		verb := "workflow.run"
		if to == Cancelled {
			verb = "workflow.run_cancel"
		}
		if !s.app.StateMachines.Can("workflow.run_status", r.Status, to, verb) {
			return errs.New(errs.CodeConflict, "运行状态已变化")
		}
		fields := map[string]any{"status": to, "error": message}
		if to != Running {
			fields["finished_at"] = time.Now().UTC().Truncate(time.Microsecond)
			fields["checkpoint"] = nil
			fields["output_json"] = output
		}
		res := tx.Model(&WorkflowRun{}).Where("id = ? AND status = ?", id, r.Status)
		if attempt != 0 {
			res = res.Where("worker_attempt = ?", attempt)
		}
		res = res.Updates(fields)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "运行状态已变化")
		}
		if to == Cancelled || to == Failed {
			finishedAt := fields["finished_at"].(time.Time)
			if err := stopVideos(tx, id, to, finishedAt); err != nil {
				return err
			}
			if err := tx.Model(&WorkflowNodeRun{}).Where("run_id = ? AND status = ?", id, Running).Updates(map[string]any{"status": to, "finished_at": finishedAt, "error": message}).Error; err != nil {
				return err
			}
		}
		if r.OwnerAuthVersion != 0 && to != Running {
			recorder, ok := s.app.Auditor.(audit.TransactionalRecorder)
			if !ok {
				return auth.ErrAuthorizationInvalid
			}
			if err := recorder.WithDB(tx).Write(ctx, rootTokenAudit(ctx, r, "operations.run_token_invalidated")); err != nil {
				return err
			}
		}
		return s.event(ctx, tx, runChanged, id, to)
	})
}

type checkpoints struct {
	service *Service
	runID   string
	attempt int
}

func (c checkpoints) Get(ctx context.Context, id string) ([]byte, bool, error) {
	if id != c.runID {
		return nil, false, fmt.Errorf("检查点不属于当前运行")
	}
	var row struct{ Checkpoint []byte }
	err := c.service.db.WithContext(ctx).Model(&WorkflowRun{}).Select("checkpoint").Where("id = ? AND status = ? AND worker_attempt = ?", id, Running, c.attempt).Take(&row).Error
	return row.Checkpoint, len(row.Checkpoint) > 0, err
}
func (c checkpoints) Set(ctx context.Context, id string, data []byte) error {
	if id != c.runID {
		return fmt.Errorf("检查点不属于当前运行")
	}
	res := c.service.db.WithContext(ctx).Model(&WorkflowRun{}).Where("id = ? AND status = ? AND worker_attempt = ?", id, Running, c.attempt).Update("checkpoint", data)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return fmt.Errorf("保存检查点时工作流已结束")
	}
	return nil
}

func (s *Service) runAdmission(ctx context.Context) error {
	if s.app.Jobs == nil || !s.app.Jobs.Enabled || s.app.Outbox == nil || !s.app.Outbox.Enabled {
		return errs.New(errs.CodeConflict, "工作流调度未启用")
	}
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	depth := ac.WorkflowDepth + 1
	if depth > MaxTriggerDepth {
		return errs.ValidationKey("workflow.depth_exceeded", "工作流触发深度超过上限")
	}
	return nil
}
