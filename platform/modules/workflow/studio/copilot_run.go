package studio

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type DebugRequest struct {
	DraftRunRequest
	NodeID      string                     `json:"node_id" validate:"required,max=128" title:"要执行的节点"`
	Upstream    map[string]json.RawMessage `json:"upstream,omitempty" validate:"omitempty,max=100" title:"可达上游的模拟输出"`
	SourceRunID string                     `json:"source_run_id,omitempty" validate:"omitempty,uuid" title:"同版本已授权的历史运行"`
}

func runVerb(draft bool, debug *NodeDebugSnapshot) string {
	if debug != nil {
		return "debug_node"
	}
	if draft {
		return "test_run"
	}
	return "run"
}

func testAction(a action.Action, description string) action.Action {
	a = copilotWrite(a, description, "等待终态后用 run_id 读取 workflow.run_get；失败时查看 workflow.run_trace。")
	a.Meta.HTTP = nil
	a.Meta.AdditionalPermissions = []string{"workflow.run_get"}
	a.Meta.Permission = "workflow.update"
	a.Meta.AI.AsyncMode = string(aitool.AsyncWait)
	a.Meta.AI.Operation = action.AIOperationCreate
	a.Meta.AI.Batch = &action.AIBatchMeta{Mode: action.AIBatchAsyncJob}
	a.Meta.AI.SideEffect = "paid" // A real execution may charge and write data; never emit a trigger for a test.
	a.Meta.AI.AlwaysConfirm = true
	a.Meta.Idempotency.Mode = "required"
	return a
}
func (s *Service) testRunAction() action.Action {
	return testAction(management[RunSummary]("test_run", "试跑固定修订草稿", "write", s.DraftRun), "从 workflow.inspect 取当前 revision 和草稿输入结构，用会话附件的 attachment_id 和 revision 填入 input。确认后真实运行整图。")
}
func (s *Service) debugAction() action.Action {
	return testAction(management[RunSummary]("debug_node", "调试草稿节点", "write", func(ctx context.Context, req DebugRequest) (any, error) {
		outputs := make(workflow.Outputs, len(req.Upstream))
		for id, raw := range req.Upstream {
			outputs[id] = string(raw)
		}
		return s.start(ctx, StartRequest{CodeRequest: req.CodeRequest, Input: req.Input}, req.Revision, &NodeDebugSnapshot{NodeID: req.NodeID, Upstream: outputs, SourceRunID: req.SourceRunID})
	}), "从 workflow.inspect 取 revision 和 node_id，只真实执行选中节点。upstream 填可达上游输出，或用 source_run_id 读取同版本历史输出。")
}

type executionImpact struct {
	hash                    string
	nodes, writes, external []string
}

func (s *Service) executionImpact(ctx context.Context, db tenant.TenantDatabase, w Workflow, v WorkflowVersion, debug *NodeDebugSnapshot) (executionImpact, error) {
	g := nodeDebugGraph(v.GraphJSON, debug)
	effects, err := s.deploymentGraphImpact(db, workflow.Graph{}, g, false, true)
	if err != nil {
		return executionImpact{}, err
	}
	nodes := map[string]workflow.Node{}
	if err := graphNodes(g, "", nodes); err != nil {
		return executionImpact{}, err
	}
	impact := executionImpact{writes: effects.Writes, external: effects.External}
	for path, n := range nodes {
		impact.nodes = append(impact.nodes, path)
		if n.Type == "script" || n.Type == "agent" {
			impact.writes = append(impact.writes, n.Type)
		}
		id, _ := n.Config["action_id"].(string)
		if ext, ok := s.nodes.Extension(n.Type); ok {
			id = ext.ActionID
		}
		if n.Type == "action" || id != "" && n.Type != "trigger.action_event" {
			a, ok := s.app.Actions.Get(id)
			if !ok || a.Meta.AI == nil {
				return impact, copilotInvalid()
			}
			switch a.Meta.AI.SideEffect {
			case "external", "paid":
				impact.external = append(impact.external, id)
			}
		}
	}
	slices.Sort(impact.nodes)
	slices.Sort(impact.writes)
	slices.Sort(impact.external)
	raw, err := json.Marshal([]any{w.ID, w.Revision, v.ID, effects, impact.nodes, impact.writes, impact.external})
	if err != nil {
		return impact, err
	}
	impact.hash = fmt.Sprintf("%x", sha256.Sum256(raw))
	return impact, nil
}
func impactList(items []string) string {
	items = slices.Compact(items)
	if len(items) == 0 {
		return "—"
	}
	summary := aitool.SummarizeBatchForConfirmation(items, 10)
	result := strings.Join(summary.Items, ", ")
	if summary.Omitted > 0 {
		result += fmt.Sprintf(" (+%d)", summary.Omitted)
	}
	return result
}
func (s *Service) runConfirmation(ctx context.Context, r aitool.ConfirmationPresentationRequest) (aitool.ConfirmationPresentation, error) {
	var card aitool.ConfirmationPresentation
	if !r.Definition.VisibleToActor(auth.MustFromContext(ctx)) {
		return card, auth.ErrAuthorizationInvalid
	}
	var req DebugRequest
	if err := json.Unmarshal(r.Arguments, &req); err != nil {
		return card, err
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return card, err
	}
	err = db.Transaction(func(tx tenant.TenantDatabase) error {
		w, err := workflowByCode(tx, req.Code)
		if err != nil {
			return err
		}
		var version WorkflowVersion
		var debug *NodeDebugSnapshot
		switch r.Definition.RuntimeRef {
		case "workflow.run":
			if !w.Enabled || w.PublishedVersionID == nil {
				return errs.NewKey(errs.CodeConflict, "workflow.test.disabled", "工作流未发布或未启用")
			}
			repo, err := tenant.NewTenantRepository[WorkflowVersion](tx)
			if err != nil {
				return err
			}
			version, err = repo.First("id=? AND workflow_id=?", *w.PublishedVersionID, w.ID)
			if err != nil {
				return err
			}
		case "workflow.debug_node", "workflow.test_run":
			if w.Revision != req.Revision {
				return editConflict()
			}
			version, err = latest(tx, w.ID)
			if err != nil {
				return err
			}
			if version.Status != Draft {
				return errs.NewKey(errs.CodeConflict, "workflow.no_debug_draft", "没有可试运行的草稿")
			}
			if r.Definition.RuntimeRef == "workflow.debug_node" {
				debug = &NodeDebugSnapshot{NodeID: req.NodeID}
				if len(nodeDebugGraph(version.GraphJSON, debug).Nodes) != 1 {
					return copilotInvalid()
				}
			}
		default:
			return copilotInvalid()
		}
		impact, err := s.executionImpact(ctx, tx, w, version, debug)
		if err != nil {
			return err
		}
		card = aitool.ConfirmationPresentation{Tool: aitool.PresentationFor(r.Definition), ImpactHash: impact.hash, Summary: fmt.Sprintf(localized(ctx, "workflow.test.confirm", "执行 %s（修订 %d，版本 %d）。外部调用费用可能未知。批准仅适用于本次执行。"), w.Code, w.Revision, version.Number)}
		for _, row := range []struct{ key, value string }{
			{"nodes", impactList(impact.nodes)}, {"external", impactList(impact.external)}, {"writes", impactList(impact.writes)},
		} {
			card.Details = append(card.Details, aitool.ConfirmationPresentationDetail{Label: localized(ctx, "workflow.deploy."+row.key, row.key), Value: row.value})
		}
		return nil
	})
	return card, translateDB(err)
}

// The task only observes the Run its invocation admitted. A nonterminal status
// schedules another durable observation and immediately releases the worker.
func (s *Service) observeRun(ctx context.Context, raw json.RawMessage, _ job.Reporter) (string, string, error) {
	var req RunRequest
	if json.Unmarshal(raw, &req) != nil || req.RunID == "" {
		return "", "", job.Permanent(copilotInvalid())
	}
	ac := auth.MustFromContext(ctx)
	var r WorkflowRun
	err := s.db.WithContext(ctx).Select("id", "status", "triggered_by", "tool_invocation_id", "agent_run_id").First(&r, "id=?", req.RunID).Error
	if err != nil {
		return "", "", job.Retryable(err)
	}
	if !ac.HasPermission("workflow.run_get") {
		return "", "", job.ClassifiedPermanent("authorization_changed", "authorize", "Task authorization changed", auth.ErrAuthorizationInvalid)
	}
	if r.TriggeredBy != ac.PrincipalID || r.ToolInvocationID == "" || r.ToolInvocationID != ac.ToolInvocationID || r.AgentRunID != ac.AgentRunID {
		return "", "", auth.ErrAuthorizationInvalid
	}
	ref := "workflow_run:" + r.ID
	switch r.Status {
	case Succeeded:
		return ref, "Workflow succeeded", nil
	case Failed:
		return ref, "Workflow failed", job.ClassifiedPermanent("workflow_failed", "execute", "Workflow failed", nil)
	case Cancelled:
		return ref, "Workflow cancelled", context.Canceled
	case Queued, Running:
		return ref, "", job.ErrTaskPending
	default:
		return "", "", job.Permanent(copilotInvalid())
	}
}
