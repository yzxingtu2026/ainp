package studio

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

type NodeDebugRequest struct {
	StartRequest
	NodeID   string                     `json:"node_id" validate:"required" title:"目标节点"`
	Revision int64                      `json:"revision,omitempty" validate:"omitempty,min=1" title:"草稿修订号"`
	Upstream map[string]json.RawMessage `json:"upstream,omitempty" validate:"omitempty" title:"上游模拟输出"`
}

// NodeDebugSnapshot is persisted with the Run, never in the mutable draft.
type NodeDebugSnapshot struct {
	SourceRunID string           `json:"source_run_id,omitempty"`
	NodeID      string           `json:"node_id"`
	Upstream    workflow.Outputs `json:"upstream"`
}
type NodeLatestRequest struct {
	CodeRequest
	NodeID string `json:"node_id" validate:"required" title:"目标节点"`
}
type NodeRunLatest struct {
	WorkflowNodeRun
	TriggerSource string          `json:"trigger_source" title:"触发来源"`
	RunInput      json.RawMessage `json:"run_input" title:"来源运行输入"`
}

func isDebugSource(source string) bool { return source == DraftDebug || source == NodeDebug }
func nodeDebugAction(s *Service) action.Action {
	a := management[WorkflowRun]("node_debug", "调试运行节点", "write", s.NodeDebug)
	a.Meta.Permission = "workflow.update"
	a.Meta.AI = action.ExcludeFromAI(action.AIExcludeInternalRuntime)
	a.Meta.AI.InputSchema = action.InputSchemaFor[NodeDebugRequest]()
	a.Meta.AI.OutputSchema = action.SchemaFor[WorkflowRun]()
	return a
}
func (s *Service) NodeDebug(ctx context.Context, req NodeDebugRequest) (any, error) {
	upstream := make(workflow.Outputs, len(req.Upstream))
	for nodeID, output := range req.Upstream {
		upstream[nodeID] = string(output)
	}
	return s.start(ctx, req.StartRequest, req.Revision, &NodeDebugSnapshot{NodeID: req.NodeID, Upstream: upstream})
}
func (s *Service) debugNode(ctx context.Context, g workflow.Graph, debug NodeDebugSnapshot) (workflow.Node, error) {
	var target workflow.Node
	for _, n := range g.Nodes {
		if n.ID == debug.NodeID {
			target = n
		}
	}
	if target.ID == "" {
		return target, errs.ValidationKey("workflow.debug_node_missing", "调试节点不存在")
	}
	parents := g.Ancestors()[target.ID]
	for key, raw := range debug.Upstream {
		if g.UsesMedia() {
			if err := workflow.CheckMediaSnapshot(json.RawMessage(raw)); err != nil {
				return target, errs.ValidationKey("workflow.debug_upstream_invalid", err.Error())
			}
		}
		if !parents[key] {
			return target, errs.ValidationKey("workflow.debug_upstream_invalid", "模拟输出只能来自可到达目标节点的上游")
		}
	}
	if err := s.nodes.ValidateBindings(g, target, parents, nil, s.actionOutputSchema, i18n.FromCtx(ctx)); err != nil {
		return target, err
	}
	if target.Type == "aggregate" {
		return target, s.nodes.ValidateAggregate(g, target, parents, s.actionOutputSchema, i18n.FromCtx(ctx))
	}
	return target, nil
}

// Only target dependencies are checked/executed. Unrelated nodes never run.
func nodeDebugGraph(g workflow.Graph, debug *NodeDebugSnapshot) workflow.Graph {
	if debug == nil {
		return g
	}
	selected := g
	selected.Nodes = nil
	selected.Edges = []workflow.Edge{}
	selected.Sandbox = nil
	for _, n := range g.Nodes {
		if n.ID == debug.NodeID {
			selected.Nodes = append(selected.Nodes, n)
			if (n.Type == "script" || n.Type == "iteration") && g.Sandbox != nil && slices.Contains(g.Sandbox.Nodes, n.ID) {
				selected.Sandbox = &workflow.SandboxGrant{Nodes: []string{n.ID}, Actions: g.Sandbox.Actions}
			}
		}
	}
	return selected
}
func (s *Service) NodeRunLatest(ctx context.Context, req NodeLatestRequest) (any, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	w, err := workflowByCode(db, req.Code)
	if err != nil {
		return nil, err
	}
	runs, err := tenant.NewTenantRepository[WorkflowRun](db)
	if err != nil {
		return nil, err
	}
	nodes, err := tenant.NewTenantRepository[WorkflowNodeRun](db)
	if err != nil {
		return nil, err
	}
	// Scoped subquery keeps both sides within the current tenant without raw joins.
	runIDs := s.db.WithContext(ctx).Model(&WorkflowRun{}).Select("id").Where("workflow_id = ?", w.ID)
	row, err := nodes.Where("node_id = ? AND parent_run_id IS NULL AND run_id IN (?)", req.NodeID, runIDs).Order("started_at DESC, id DESC").First(nil)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return (*NodeRunLatest)(nil), nil
	}
	if err != nil {
		return nil, translateDB(err)
	}
	run, err := runs.First("id = ?", row.RunID)
	if err != nil {
		return nil, translateDB(err)
	}
	row.Video = row.VideoTask.progress(time.Now().UTC())
	row.MediaFailure.Localize(ctx)
	rows := []WorkflowNodeRun{row}
	if err := s.attachAgentHistory(ctx, row.RunID, rows); err != nil {
		return nil, err
	}
	return NodeRunLatest{WorkflowNodeRun: rows[0], TriggerSource: run.TriggerSource, RunInput: run.InputJSON}, nil
}
