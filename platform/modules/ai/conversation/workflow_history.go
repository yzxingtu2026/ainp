package conversation

import (
	"context"
	"encoding/json"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

// Resolve the associations from tenant-scoped facts, including running and failed
// nodes which have never written an output checkpoint. Use the same owner and
// principal-kind boundary as AgentRun.Get.
func (s *AgentRuntimeService) WorkflowAgentHistory(ctx context.Context, workflowRunID string, nodes []string) (map[string]*workflow.AgentExecution, error) {
	actor, err := runActor(ctx)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, nil
	}
	db := s.db.WithContext(ctx)
	var runs []AgentRun
	if err := db.Select("id", "status", "compactions", "workflow_node_run_id").
		Where("workflow_run_id=? AND workflow_node_run_id IN ? AND user_id=? AND principal_kind=?", workflowRunID, nodes, actor.PrincipalID, action.NormalizeActor(actor).Principal.Kind).
		Find(&runs).Error; err != nil || len(runs) == 0 {
		return nil, err
	}
	byNode := make(map[string]*workflow.AgentExecution, len(runs))
	byRun := make(map[string]*workflow.AgentExecution, len(runs))
	ids := make([]string, 0, len(runs))
	for _, r := range runs {
		entry := &workflow.AgentExecution{ID: r.ID, Status: r.Status, Compactions: r.Compactions}
		byNode[*r.WorkflowNodeRunID], byRun[r.ID] = entry, entry
		ids = append(ids, r.ID)
	}
	var steps []AgentStep
	if err := db.Select("run_id", "step_index", "type", "status", "started_at", "finished_at", "input_summary").
		Where("run_id IN ? AND type IN ?", ids, []aiagentruntime.StepType{aiagentruntime.StepModel, aiagentruntime.StepToolExecute}).
		Order("step_index").Find(&steps).Error; err != nil {
		return nil, err
	}
	for _, fact := range steps {
		step := workflow.AgentStepRecord{Index: fact.StepIndex, Type: fact.Type, Status: fact.Status,
			StartedAt: fact.StartedAt, FinishedAt: fact.FinishedAt}
		if fact.Type == string(aiagentruntime.StepToolExecute) {
			var summary struct {
				ToolID string `json:"tool_id"`
			}
			if json.Unmarshal(fact.InputSummary, &summary) == nil {
				step.ToolID = summary.ToolID
			}
		}
		run := byRun[fact.RunID]
		run.Steps = append(run.Steps, step)
	}
	// One row per invocation, including summarizer calls outside the model step.
	// Missing meters are nullable and are never inferred from the run counters.
	var calls []modelruntime.ModelInvocation
	if err := db.Select("id", "agent_run_id", "model_alias", "status", "started_at", "finished_at", "input_tokens", "output_tokens", "cost_usd").
		Where("agent_run_id IN ?", ids).Order("started_at, id").Find(&calls).Error; err != nil {
		return nil, err
	}
	for _, c := range calls {
		row := workflow.AgentModelCall{ID: c.ID, Status: c.Status, StartedAt: c.StartedAt, FinishedAt: c.FinishedAt,
			InputTokens: c.InputTokens, OutputTokens: c.OutputTokens, CostUSD: c.CostUSD}
		if actor.HasPermission(aimodelruntime.AliasPermission) {
			row.Alias = c.ModelAlias
		}
		run := byRun[*c.AgentRunID]
		run.Models = append(run.Models, row)
	}
	return byNode, nil
}

// A partial ledger cannot establish a total. Preserve individual known meters in history.
func (s *AgentRuntimeService) workflowUsage(ctx context.Context, run *AgentRun) (map[string]int64, error) {
	var usage struct{ InputTokens, OutputTokens *int64 }
	err := s.db.WithContext(ctx).Model(&modelruntime.ModelInvocation{}).Where("agent_run_id=?", run.ID).
		Select(`CASE WHEN count(input_tokens) = count(*) THEN sum(input_tokens) END AS input_tokens,
			CASE WHEN count(output_tokens) = count(*) THEN sum(output_tokens) END AS output_tokens`).
		Having("count(*) >= ?", run.ModelCalls).
		Scan(&usage).Error
	result := map[string]int64{}
	if usage.InputTokens != nil {
		result["input_tokens"] = *usage.InputTokens
	}
	if usage.OutputTokens != nil {
		result["output_tokens"] = *usage.OutputTokens
	}
	return result, err
}
