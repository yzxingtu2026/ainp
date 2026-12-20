package memory

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// A task trace is the complete execution trajectory of one completed Run:
// every tool call, its arguments, durable result, failure, retry, correction
// and the final observable state. The loader never selects by tool type,
// keyword, outcome or importance. A credential-shaped trace is excluded whole
// (fail-closed). An oversized trace keeps its failure/retry/correction
// skeleton: result bodies become hash markers and long texts are capped; only
// a trace still oversized after trimming is excluded whole.
const (
	maxTaskTraceBytes       = 256 * 1024
	maxTrimmedTextRunes     = 2048
	maxTrimmedArgumentBytes = 4096
	dreamTraceBatchLimit    = 8
	dreamTraceContext       = 3
)

// DreamCallRef keeps the durable link from one trajectory evidence back to
// the original invocation and result. Hashes cover the stored result bytes.
type DreamCallRef struct {
	InvocationID string `json:"invocation_id"`
	ToolCallID   string `json:"tool_call_id"`
	ToolID       string `json:"tool_id"`
	Status       string `json:"status"`
	ResultHash   string `json:"result_hash"`
}

type dreamTrace struct {
	TenantID       string
	UserID         string
	RunID          string
	ConversationID string
	AgentID        string
	AgentVersionID string
	ProjectID      *string
	PolicyJSON     []byte
	Revision       uint64
	Latest         time.Time
	CursorHash     string
	Source         DreamSource
	Payload        map[string]any
	unsafe         bool
}

func (t dreamTrace) namespace() aimemory.Namespace {
	agent := t.AgentID
	return aimemory.Namespace{TenantID: t.TenantID, UserID: t.UserID, AgentID: &agent, ProjectID: t.ProjectID}
}

type dreamTraceRow struct {
	RunID            string
	ConversationID   string
	AgentVersionID   string
	AgentID          string
	ProjectID        *string
	PolicyJSON       []byte
	TriggerMessageID string
	Revision         uint64
	TriggeredAt      time.Time
	CursorHash       string
	TenantID         string
	UserID           string
}

const dreamTraceSQL = `WITH trusted AS (SELECT ?::text tenant_id)
 SELECT src.tenant_id,src.user_id,src.run_id,src.conversation_id,src.agent_version_id,src.agent_id,src.project_id,
 src.policy_json,src.trigger_message_id,src.triggered_at,r.conversation_revision AS revision,coalesce(cur.trace_hash,'') AS cursor_hash
 FROM ai_memory_dream_run_sources src
 JOIN ai_agent_runs r ON r.tenant_id=src.tenant_id AND r.id=src.run_id AND r.user_id=src.user_id
 LEFT JOIN ai_memory_dream_run_cursors cur ON cur.tenant_id=src.tenant_id AND cur.user_id=src.user_id AND cur.run_id=src.run_id AND cur.mode=?
 WHERE src.tenant_id=(SELECT tenant_id FROM trusted) AND src.user_id=? %s
 ORDER BY src.triggered_at,src.run_id`

func loadDreamTraces(ctx context.Context, db *gorm.DB, user, mode string, ids []string) ([]dreamTrace, error) {
	c, err := control(ctx, db, user)
	if err != nil || !c.Enabled || !c.ExperienceEnabled {
		return nil, err
	}
	tdb, err := tenantdata.TenantDB(ctx, db)
	if err != nil {
		return nil, err
	}
	filter := ""
	args := []any{mode, user}
	if ids == nil {
		filter = `AND NOT EXISTS (SELECT 1 FROM ai_memory_dream_run_cursors ack WHERE ack.tenant_id=src.tenant_id AND ack.user_id=src.user_id AND ack.run_id=src.run_id AND ack.mode=? AND ack.run_revision=r.conversation_revision)`
		args = append(args, mode)
	} else {
		if len(ids) == 0 {
			return nil, nil
		}
		filter = "AND src.run_id IN ?"
		args = append(args, ids)
	}
	rows, err := tenantdata.TenantRaw[dreamTraceRow](tdb, strings.Replace(dreamTraceSQL, "%s", filter, 1), args...)
	if err != nil {
		return nil, err
	}
	traces := make([]dreamTrace, 0, len(rows))
	for _, row := range rows {
		var p aimemory.Policy
		if strictJSON(row.PolicyJSON, &p) != nil || !p.Enabled || p.DisableExperience || p.Validate() != nil {
			continue
		}
		trace, err := buildTaskTrace(ctx, tdb, row)
		if err != nil {
			return nil, err
		}
		body, _ := json.Marshal(trace.Payload)
		if len(body) > maxTaskTraceBytes {
			original := len(body)
			skeletonTaskTrace(trace.Payload)
			body, _ = json.Marshal(trace.Payload)
			if len(body) > maxTaskTraceBytes {
				capTaskTraceTexts(trace.Payload)
				body, _ = json.Marshal(trace.Payload)
			}
			if len(body) > maxTaskTraceBytes {
				logging.Warn(ctx, "task trace excluded whole: over size budget after trimming", "run_id", row.RunID, "trace_bytes", original, "trimmed_bytes", len(body), "max_bytes", maxTaskTraceBytes)
				continue
			}
			logging.Info(ctx, "task trace trimmed to skeleton", "run_id", row.RunID, "trace_bytes", original, "trimmed_bytes", len(body))
		}
		if trace.unsafe {
			logging.Warn(ctx, "task trace excluded whole: unsafe text", "run_id", row.RunID)
			continue
		}
		trace.Source.Hash = sha256Hex(body)
		traces = append(traces, trace)
	}
	return traces, nil
}

type taskTraceInvocation struct {
	ID             string
	ToolCallID     string
	ToolID         string
	Source         string
	Status         string
	ErrorCategory  string
	StartedAt      time.Time
	FinishedAt     *time.Time
	DurationMS     *int64
	ResultJSON     []byte
	ConfirmationID *string
	AutoApproved   bool
	Risk           string
	SideEffect     string
}

func buildTaskTrace(ctx context.Context, db tenantdata.TenantDatabase, row dreamTraceRow) (dreamTrace, error) {
	trace := dreamTrace{
		TenantID: row.TenantID, UserID: row.UserID,
		RunID: row.RunID, ConversationID: row.ConversationID, AgentID: row.AgentID, AgentVersionID: row.AgentVersionID,
		ProjectID: row.ProjectID, PolicyJSON: row.PolicyJSON, Revision: row.Revision, Latest: row.TriggeredAt, CursorHash: row.CursorHash,
	}
	trace.Source = DreamSource{ID: row.RunID, Revision: row.Revision, Trace: true}
	messages, err := tenantdata.TenantRaw[ConversationMessage](db, `SELECT m.* FROM ai_messages m
 WHERE m.tenant_id=? AND m.conversation_id=? AND (m.run_id=? OR m.id=?) AND m.status='committed' ORDER BY m.sequence`,
		row.ConversationID, row.RunID, row.TriggerMessageID)
	if err != nil {
		return trace, err
	}
	invocations, err := tenantdata.TenantRaw[taskTraceInvocation](db, `SELECT i.id,i.tool_call_id,i.tool_id,i.source,i.status,i.error_category,i.started_at,i.finished_at,i.duration_ms,i.result_json,i.confirmation_id,i.auto_approved,i.risk,i.side_effect
 FROM ai_tool_invocations i WHERE i.tenant_id=? AND i.agent_run_id=? AND i.principal_id=? ORDER BY i.started_at,i.id`, row.RunID, row.UserID)
	if err != nil {
		return trace, err
	}
	byCall := make(map[string]taskTraceInvocation, len(invocations))
	confirmationIDs := make([]string, 0, len(invocations))
	for _, inv := range invocations {
		byCall[inv.ToolCallID] = inv
		if inv.ConfirmationID != nil {
			confirmationIDs = append(confirmationIDs, *inv.ConfirmationID)
		}
		trace.Source.Calls = append(trace.Source.Calls, DreamCallRef{
			InvocationID: inv.ID, ToolCallID: inv.ToolCallID, ToolID: inv.ToolID, Status: inv.Status, ResultHash: sha256Hex(inv.ResultJSON),
		})
	}
	arguments := map[string][]byte{}
	if len(confirmationIDs) > 0 {
		rows, err := tenantdata.TenantRaw[struct {
			InvocationID  string
			ArgumentsJSON []byte
		}](db, `SELECT invocation_id,arguments_json FROM ai_tool_confirmations WHERE tenant_id=? AND id IN ?`, confirmationIDs)
		if err != nil {
			return trace, err
		}
		for _, r := range rows {
			arguments[r.InvocationID] = r.ArgumentsJSON
		}
	}
	state, err := tenantdata.TenantRaw[struct {
		Status           string
		CompletionReason string
		TerminalReason   string
		SafeSummary      string
	}](db, `SELECT status,completion_reason,terminal_reason,safe_summary FROM ai_agent_runs WHERE tenant_id=? AND id=? AND user_id=?`, row.RunID, row.UserID)
	if err != nil {
		return trace, err
	}
	finalState := map[string]any{}
	if len(state) == 1 {
		finalState = map[string]any{"status": state[0].Status, "completion_reason": state[0].CompletionReason, "terminal_reason": state[0].TerminalReason, "safe_summary": state[0].SafeSummary}
	}
	steps := make([]map[string]any, 0, len(messages)+len(invocations))
	seen := map[string]bool{}
	// Credential shapes are checked on the evidence text only. Structural
	// identifiers (Run/message/invocation UUIDs) are not secret material.
	var safety strings.Builder
	for _, message := range messages {
		var parts []aimodelruntime.ContentPart
		if json.Unmarshal(message.Content, &parts) != nil {
			continue
		}
		for _, part := range parts {
			switch {
			case part.Type == aimodelruntime.PartInputText && message.Role == "user":
				steps = append(steps, map[string]any{"kind": "user_message", "message_id": message.ID, "sequence": message.Sequence, "text": part.Text})
				safety.WriteString(part.Text)
				safety.WriteByte('\n')
			case part.Type == aimodelruntime.PartOutputText:
				steps = append(steps, map[string]any{"kind": "assistant_text", "message_id": message.ID, "sequence": message.Sequence, "text": part.Text})
				safety.WriteString(part.Text)
				safety.WriteByte('\n')
			case part.Type == aimodelruntime.PartToolCall:
				step := map[string]any{"kind": "tool_call", "message_id": message.ID, "sequence": message.Sequence, "tool_call_id": part.ToolCallID, "tool_name": part.ToolName}
				if len(part.Arguments) > 0 {
					step["arguments"] = json.RawMessage(part.Arguments)
					safety.Write(part.Arguments)
					safety.WriteByte('\n')
				}
				if part.RetryOfToolCallID != "" {
					step["retry_of_tool_call_id"] = part.RetryOfToolCallID
				}
				if inv, ok := byCall[part.ToolCallID]; ok {
					seen[inv.ID] = true
					if _, has := step["arguments"]; !has {
						if args := arguments[inv.ID]; len(args) > 0 {
							step["arguments"] = json.RawMessage(args)
							safety.Write(args)
							safety.WriteByte('\n')
						}
					}
					mergeInvocation(step, inv)
				}
				steps = append(steps, step)
			case part.Type == aimodelruntime.PartToolResult:
				step := map[string]any{"kind": "tool_result", "message_id": message.ID, "sequence": message.Sequence, "tool_call_id": part.ToolCallID}
				if len(part.Result) > 0 {
					step["result"] = json.RawMessage(part.Result)
					safety.Write(part.Result)
					safety.WriteByte('\n')
				}
				steps = append(steps, step)
			}
		}
	}
	// Calls that never reached a canonical assistant message (for example a
	// schema rejection or a pending confirmation) are still part of the trace.
	for _, inv := range invocations {
		if seen[inv.ID] {
			continue
		}
		step := map[string]any{"kind": "tool_call", "tool_call_id": inv.ToolCallID, "tool_name": inv.ToolID}
		if args := arguments[inv.ID]; len(args) > 0 {
			step["arguments"] = json.RawMessage(args)
			safety.Write(args)
			safety.WriteByte('\n')
		}
		mergeInvocation(step, inv)
		steps = append(steps, step)
	}
	for _, inv := range invocations {
		safety.Write(inv.ResultJSON)
		safety.WriteByte('\n')
	}
	if summary, ok := finalState["safe_summary"].(string); ok {
		safety.WriteString(summary)
	}
	trace.unsafe = UnsafeMemoryText(safety.String())
	trace.Payload = map[string]any{
		"run_id": row.RunID, "conversation_id": row.ConversationID, "agent_version_id": row.AgentVersionID,
		"triggered_at": row.TriggeredAt.UTC().Format(time.RFC3339), "final_state": finalState, "steps": steps,
	}
	return trace, nil
}

func mergeInvocation(step map[string]any, inv taskTraceInvocation) {
	step["invocation_id"] = inv.ID
	step["tool_id"] = inv.ToolID
	step["tool_source"] = inv.Source
	step["status"] = inv.Status
	step["risk"] = inv.Risk
	step["side_effect"] = inv.SideEffect
	step["auto_approved"] = inv.AutoApproved
	step["started_at"] = inv.StartedAt.UTC().Format(time.RFC3339Nano)
	if inv.ErrorCategory != "" {
		step["error_category"] = inv.ErrorCategory
	}
	if inv.FinishedAt != nil {
		step["finished_at"] = inv.FinishedAt.UTC().Format(time.RFC3339Nano)
	}
	if inv.DurationMS != nil {
		step["duration_ms"] = *inv.DurationMS
	}
	if len(inv.ResultJSON) > 0 {
		step["invocation_result"] = json.RawMessage(inv.ResultJSON)
	}
}

func skeletonTaskTrace(payload map[string]any) {
	payload["trimmed"] = true
	steps, _ := payload["steps"].([]map[string]any)
	for _, step := range steps {
		switch step["kind"] {
		case "tool_result":
			trimTraceField(step, "result", 0)
		case "tool_call":
			trimTraceField(step, "invocation_result", 0)
			trimTraceField(step, "arguments", maxTrimmedArgumentBytes)
		}
	}
}

// trimTraceField replaces a raw JSON field with a durable hash marker;
// keepBytes 0 always replaces. The original bytes stay in the tool invocation
// record, so provenance survives the trim.
func trimTraceField(step map[string]any, key string, keepBytes int) {
	raw, ok := step[key]
	if !ok {
		return
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return
	}
	if keepBytes > 0 && len(body) <= keepBytes {
		return
	}
	step[key] = map[string]any{"trimmed": true, "bytes": len(body), "sha256": sha256Hex(body)}
}

func capTaskTraceTexts(payload map[string]any) {
	steps, _ := payload["steps"].([]map[string]any)
	for _, step := range steps {
		text, ok := step["text"].(string)
		if !ok || utf8.RuneCountInString(text) <= maxTrimmedTextRunes {
			continue
		}
		step["text"] = string([]rune(text)[:maxTrimmedTextRunes])
		step["truncated"] = true
	}
}
