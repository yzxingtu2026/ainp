package conversation

import (
	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
)

// Count all detections in the run, including those before a successful native
// tool call. Only the very next request needs the correction instruction.
type textToolCallRecovery struct {
	count  int64
	remind bool
}

const maxTextToolCallCorrections = 3

// Completed model steps survive confirmation waits and worker handoffs. A
// subsequent native tool turn consumes the reminder but retains the count.
func restoreTextToolCalls(db tenant.TenantDatabase, run *AgentRun) (textToolCallRecovery, error) {
	if run.CurrentStep == 0 {
		return textToolCallRecovery{}, nil
	}
	rows, err := tenant.TenantRaw[struct {
		Count  int64
		Remind bool
	}](db, `SELECT count(*) FILTER (WHERE detected) AS count,
		coalesce(max(step_index) FILTER (WHERE detected) = max(step_index), false) AS remind
		FROM (SELECT step_index, output_summary @> '{"text_tool_call":true}' AS detected
		      FROM ai_agent_steps WHERE tenant_id=? AND run_id=? AND type=? AND status='completed') steps`,
		run.ID, aiagentruntime.StepModel)
	if err != nil {
		return textToolCallRecovery{}, err
	}
	return textToolCallRecovery{count: rows[0].Count, remind: rows[0].Remind}, nil
}

func (r *textToolCallRecovery) prepare(req *aimodelruntime.GenerateRequest) {
	if r.count > maxTextToolCallCorrections {
		req.EnableTools = false
		req.Instructions += "\n\n" + prompt.MustGet("ai/text-tool-call-stop")
	} else if r.remind {
		req.Instructions += "\n\n" + prompt.MustGet("ai/text-tool-call-correct")
	}
	r.remind = false
}

func (r *textToolCallRecovery) observe(response aimodelruntime.GenerateResponse) (retry bool, err error) {
	text, native, refused := terminalResponseText(response)
	if native || refused || !einoadapter.IsTextToolCall(text) {
		return false, nil
	}
	if response.FinishReason == aimodelruntime.FinishContentFilter {
		return false, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorContentFiltered, Message: "model response was filtered"}
	}
	if r.count > maxTextToolCallCorrections {
		return false, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorTextToolCall, Message: "model repeated textual tool call after tools were withdrawn"}
	}
	r.count++
	r.remind = true
	return true, nil
}
