package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/validation"
	"gorm.io/gorm"
)

func parseMemoryDate(value string, snapshot runtimecontext.TimeSnapshot, end bool) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if relative, err := runtimecontext.ResolveRelativeDate(snapshot, value); err == nil {
		if end {
			return &relative.EndUTC, nil
		}
		return &relative.StartUTC, nil
	}
	loc, err := time.LoadLocation(snapshot.Timezone)
	if err != nil {
		return nil, err
	}
	date, err := time.ParseInLocation("2006-01-02", value, loc)
	if err != nil {
		return nil, err
	}
	if end {
		date = date.AddDate(0, 0, 1)
	}
	utc := date.UTC()
	return &utc, nil
}
func memoryInvalidDate() *aitool.Result {
	return &aitool.Result{Status: "failed", Summary: "memory date must use YYYY-MM-DD or a supported relative date", ErrorCategory: "invalid_request"}
}

type MemoryTool struct {
	retriever  *MemoryRetrievalService
	writer     *MemoryExtractionService
	management *MemoryManagementService
}

func memoryWrite(id string) bool                               { return id == SaveID || id == UpdateID || id == ForgetID }
func (t *MemoryTool) SetManagement(s *MemoryManagementService) { t.management = s }

func NewMemoryTool(r *MemoryRetrievalService) *MemoryTool  { return &MemoryTool{retriever: r} }
func (t *MemoryTool) SetWriter(w *MemoryExtractionService) { t.writer = w }

// Approval arrives on a new authenticated request. Restore only the waiting
// Run bound by ToolService, never a run, timezone or project from arguments.
func (t *MemoryTool) toolContext(ctx context.Context, runID, toolID string) (context.Context, bool) {
	write := memoryWrite(toolID)
	if t.retriever == nil || runID == "" {
		return ctx, false
	}
	if trusted, ok := runtimecontext.FromContext(ctx); ok {
		if trusted.RunID != runID || trusted.ConversationID == "" || !trusted.AutoMemoryEnabled || trusted.Time.Validate() != nil {
			return ctx, false
		}
	} else {
		ac, ok := auth.FromContext(ctx)
		if !write || !ok || ac == nil || !ac.Authenticated {
			return ctx, false
		}
		db, err := t.retriever.db.Tenant(ctx)
		if err != nil {
			return ctx, false
		}
		rows, err := tenantdata.TenantRaw[struct {
			AgentID, AgentVersionID, ConversationID string
			TimeSnapshotJSON                        []byte
			MemoryProjectID                         *string
		}](db, `SELECT c.agent_id,r.agent_version_id,r.conversation_id,r.time_snapshot_json,c.memory_project_id FROM ai_agent_runs r JOIN ai_conversations c ON c.tenant_id=r.tenant_id AND c.id=r.conversation_id AND c.owner_user_id=r.user_id WHERE r.tenant_id=? AND r.user_id=? AND r.id=? AND r.status='waiting_confirmation' AND r.auth_version=?`, ac.PrincipalID, runID, ac.AuthVersion)
		if err != nil || len(rows) != 1 {
			return ctx, false
		}
		row := rows[0]
		var snapshot runtimecontext.TimeSnapshot
		if json.Unmarshal(row.TimeSnapshotJSON, &snapshot) != nil || snapshot.Validate() != nil {
			return ctx, false
		}
		ctx = runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{RunID: runID, TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, AgentID: row.AgentID, AgentVersionID: row.AgentVersionID, ConversationID: row.ConversationID, Time: snapshot, AutoMemoryEnabled: true, MemoryProjectID: row.MemoryProjectID})
	}
	trusted, _ := runtimecontext.FromContext(ctx)
	db, err := t.retriever.db.Tenant(ctx)
	if err != nil {
		return ctx, false
	}
	rows, err := tenantdata.TenantRaw[struct{ ID string }](db, `SELECT b.id FROM ai_agent_tool_bindings b JOIN ai_agent_runs r ON r.tenant_id=b.tenant_id
      WHERE b.tenant_id=? AND b.agent_id=? AND b.tool_id=? AND b.status='enabled' AND b.source='builtin'
      AND r.id=? AND r.user_id=? AND (r.status='running' OR (? AND r.status='waiting_confirmation'))`, trusted.AgentID, toolID, runID, trusted.PrincipalID, write)
	if err != nil || len(rows) != 1 {
		return ctx, false
	}
	_, err = checkRuntime(ctx, t.retriever.db.WithContext(ctx))
	return ctx, err == nil
}

func (t *MemoryTool) Project(ctx context.Context, scope aitool.RuntimeScope, d aitool.Definition) (aitool.Definition, bool, error) {
	ac, ok := auth.FromContext(ctx)
	write := memoryWrite(d.ID)
	if !ok || ac == nil || scope.TenantID != ac.TenantID || scope.PrincipalID != ac.PrincipalID || write && t.writer == nil || d.ID == ForgetID && t.management == nil {
		return d, false, nil
	}
	_, ok = t.toolContext(ctx, scope.AgentRunID, d.ID)
	return d, ok, nil
}
func invalidTool(category string) *aitool.Result {
	return &aitool.Result{Status: aitool.ResultStatusFailed, Summary: "memory operation unavailable", ErrorCategory: category}
}
func (t *MemoryTool) Execute(ctx context.Context, tool aitool.LoadedTool, args json.RawMessage) (*aitool.Result, error) {
	id := tool.Definition.ID
	ac, ok := auth.FromContext(ctx)
	if !ok || ac == nil || ac.AgentRunID == "" || aitool.ScopeIDFromContext(ctx) == "" {
		return invalidTool("runtime_context_missing"), nil
	}
	write := memoryWrite(id)
	ctx, ok = t.toolContext(ctx, ac.AgentRunID, id)
	if !ok {
		return invalidTool("runtime_context_missing"), nil
	}
	trusted, _ := runtimecontext.FromContext(ctx)
	if write {
		if t.writer == nil {
			return invalidTool("invalid_request"), nil
		}
		if id == SaveID {
			var input aitool.MemorySaveInput
			if strictJSON(args, &input) != nil || validation.Struct(&input) != nil {
				return invalidTool("invalid_request"), nil
			}
			if len(input.Items) > 0 {
				direct := make([]DirectItem, 0, len(input.Items))
				for _, it := range input.Items {
					direct = append(direct, DirectItem{Type: aimemory.ItemType(it.Type), Summary: it.Summary, Content: it.Content, AttributeKey: it.AttributeKey, AttributeValue: it.AttributeValue})
				}
				saved, err := t.writer.SaveDirect(ctx, trusted.RunID, direct)
				if err != nil {
					return invalidTool("write_unavailable"), nil
				}
				return &aitool.Result{Status: "completed", Summary: "memory save checked", Data: map[string]bool{"saved": saved}}, nil
			}
		} else if id == ForgetID {
			var input aitool.MemoryForgetInput
			if strictJSON(args, &input) != nil || validation.Struct(&input) != nil {
				return invalidTool("invalid_request"), nil
			}
			return t.forget(ctx, trusted, input)
		} else if id == UpdateID {
			var input aitool.MemoryUpdateInput
			if strictJSON(args, &input) != nil || validation.Struct(&input) != nil {
				return invalidTool("invalid_request"), nil
			}
			if input.ID != "" {
				return t.updateDirect(ctx, trusted, input)
			}
		} else if strictJSON(args, &struct{}{}) != nil || strings.TrimSpace(string(args)) == "null" {
			return invalidTool("invalid_request"), nil
		}
		return t.write(ctx, trusted, id)
	}
	req := MemoryRecallRequest{AgentID: trusted.AgentID, MaxTokens: 4000, NormalOnly: true}
	switch id {
	case ToolID:
		var input aitool.MemorySearchInput
		if strictJSON(args, &input) != nil || strings.TrimSpace(input.Query) == "" || len(input.Types) > 4 {
			return invalidTool("invalid_request"), nil
		}
		experience := false
		for _, v := range input.Types {
			if v == "experience" {
				experience = true
				continue
			}
			typ := aimemory.ItemType(v)
			if !aimemory.ValidItemType(typ) {
				return invalidTool("invalid_request"), nil
			}
			req.Types = append(req.Types, typ)
		}
		req.IncludeExperience = experience || len(input.Types) == 0
		req.ExperienceOnly = experience && len(req.Types) == 0
		var err error
		req.DateFrom, err = parseMemoryDate(input.DateFrom, trusted.Time, false)
		if err != nil {
			return memoryInvalidDate(), nil
		}
		req.DateTo, err = parseMemoryDate(input.DateTo, trusted.Time, true)
		if err != nil || req.DateFrom != nil && req.DateTo != nil && !req.DateFrom.Before(*req.DateTo) {
			return memoryInvalidDate(), nil
		}
		req.Query, req.Limit = input.Query, input.Limit
	case ListID:
		var input memoryListInput
		if strictJSON(args, &input) != nil {
			return invalidTool("invalid_request"), nil
		}
		req.Limit = input.Limit
		req.IncludeExperience = true
	case ReadID, HistoryID:
		var input memoryItemInput
		if strictJSON(args, &input) != nil || input.ID == "" || len(input.ID) > 64 {
			return invalidTool("invalid_request"), nil
		}
		req.Revisions = map[string]uint64{input.ID: input.Revision}
	default:
		return invalidTool("invalid_request"), nil
	}
	if req.Limit < 0 || req.Limit > 20 {
		return invalidTool("invalid_request"), nil
	}
	response, err := t.retriever.Retrieve(ctx, req)
	if err != nil {
		return invalidTool("retriever_failed"), nil
	}
	data := map[string]any{"candidate_count": response.CandidateCount, "returned_count": response.ReturnedCount, "token_estimate": response.TokenEstimate, "elapsed_ms": response.ElapsedMS, "degraded": response.Degraded}
	var refs []string
	items := make([]map[string]any, 0, len(response.Items))
	for _, item := range response.Items {
		refs = append(refs, fmt.Sprintf("memory:%s@%d", item.ID, item.Provenance.ItemRevision))
		items = append(items, map[string]any{"id": item.ID, "revision": item.Provenance.ItemRevision, "type": item.Type, "inferred": item.Inferred})
	}
	data["items"] = items
	if id == HistoryID && len(response.Items) > 0 {
		history, err := t.history(ctx, trusted, response.Items[0])
		if err != nil {
			return invalidTool("retriever_failed"), nil
		}
		data["history"] = history
	}
	// Only opaque references persist. The next model view reauthorizes them.
	return &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: fmt.Sprintf("returned %d memories", len(items)), Data: data, ResourceRefs: refs}, nil
}

type historyEntry struct {
	SourceRevision uint64    `json:"source_revision"`
	CreatedAt      time.Time `json:"created_at"`
	SourceKind     string    `json:"source_kind"`
}

func (t *MemoryTool) history(ctx context.Context, trusted *runtimecontext.TrustedRuntimeContext, item MemoryRecallItem) ([]historyEntry, error) {
	n, err := checkRuntime(ctx, t.retriever.db.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	db, err := t.retriever.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	p := planRecall(MemoryRecallRequest{}, n, trusted.Time)
	return tenantdata.TenantRaw[historyEntry](db, p.sql+` SELECT e.source_revision,e.created_at,e.source_kind FROM visible v JOIN ai_memory_evidence e
 ON e.tenant_id=v.tenant_id AND e.user_id=v.user_id AND e.item_id=v.id
 WHERE v.id=? AND v.revision=? AND e.revoked_at IS NULL ORDER BY e.created_at DESC,e.id LIMIT 20`, p.args(item.ID, item.Provenance.ItemRevision)...)
}

func (t *MemoryTool) write(ctx context.Context, trusted *runtimecontext.TrustedRuntimeContext, id string) (*aitool.Result, error) {
	saved, err := t.writer.immediate(ctx, trusted.RunID, true)
	if err != nil {
		return invalidTool("write_unavailable"), nil
	}
	n, err := checkRuntime(ctx, t.retriever.db.WithContext(ctx))
	if err != nil {
		return invalidTool("runtime_context_missing"), nil
	}
	db, err := t.retriever.db.Tenant(ctx)
	if err != nil {
		return invalidTool("write_unavailable"), nil
	}
	// The new fact may be recorded after the Run clock. Verify the receipt at
	// commit time without using it to change the Run's relative-date window.
	rows, err := tenantdata.TenantRaw[struct{ Updated bool }](db, `SELECT i.supersedes_item_id IS NOT NULL AS updated
 FROM ai_memory_items i JOIN ai_memory_evidence e ON e.tenant_id=i.tenant_id AND e.user_id=i.user_id AND e.item_id=i.id
 WHERE i.tenant_id=? AND i.user_id=? AND e.run_id=? AND e.revoked_at IS NULL
 AND i.status IN ('active','observing') AND i.sensitivity='normal' AND i.forgotten_at IS NULL AND i.project_id IS NOT DISTINCT FROM ? AND (i.agent_id IS NULL OR i.agent_id=?)
 AND (i.expires_at IS NULL OR i.expires_at>now()) AND (i.valid_from IS NULL OR i.valid_from<=now()) AND (i.valid_to IS NULL OR i.valid_to>now())
 ORDER BY updated DESC LIMIT 1`, n.UserID, trusted.RunID, n.ProjectID, n.AgentID)
	if err != nil {
		return invalidTool("write_unavailable"), nil
	}
	committed := saved && len(rows) > 0
	updated := committed && rows[0].Updated
	result := map[string]bool{"saved": committed}
	if id == UpdateID {
		result = map[string]bool{"updated": updated}
	}
	return &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "memory evaluation checked", Data: result}, nil
}

// Direct correction reuses the owner-management supersede chain. The committed
// user correction stays the structural gate; provenance ties to that message.
func (t *MemoryTool) updateDirect(ctx context.Context, trusted *runtimecontext.TrustedRuntimeContext, input aitool.MemoryUpdateInput) (*aitool.Result, error) {
	if t.management == nil {
		return invalidTool("write_unavailable"), nil
	}
	if strings.TrimSpace(input.Summary) == "" || strings.TrimSpace(input.Content) == "" {
		return invalidTool("invalid_request"), nil
	}
	result := &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "memory update checked", Data: map[string]any{"updated": false}}
	err := t.retriever.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, trusted.PrincipalID); err != nil {
			return err
		}
		n, err := checkRuntime(ctx, tx)
		if err != nil {
			return err
		}
		key := "memory-update:" + trusted.RunID + ":" + input.ID
		var prior MemoryGovernanceDecision
		if res := tx.Where("idempotency_key=?", key).Limit(1).Find(&prior); res.Error != nil {
			return res.Error
		} else if res.RowsAffected == 1 {
			result.Data = map[string]any{"updated": true}
			return nil
		}
		var run AgentRun
		if err := tx.Where("user_id=? AND id=? AND conversation_id=?", n.UserID, trusted.RunID, trusted.ConversationID).First(&run).Error; err != nil {
			return err
		}
		if run.Status != "running" && !(run.Status == "waiting_confirmation" && auth.MustFromContext(ctx).ToolInvocationID != "") {
			return errs.New(errs.CodeValidation, "run is not running")
		}
		var message ConversationMessage
		if err := tx.Where("id=? AND conversation_id=? AND role='user' AND status='committed' AND (author_user_id IS NULL OR author_user_id=?)", run.TriggerMessageID, run.ConversationID, n.UserID).First(&message).Error; err != nil || message.CommittedAt == nil {
			return errs.New(errs.CodeValidation, "eligible trigger message missing")
		}
		var old MemoryItem
		if err := tx.Where("user_id=? AND "+runtimeCorrectablePredicate, n.UserID, trusted.AgentID, n.ProjectID).Where("id=?", input.ID).First(&old).Error; err != nil {
			return errs.New(errs.CodeNotFound, "memory not found")
		}
		if input.Revision != 0 && input.Revision != old.Revision {
			return errs.New(errs.CodeConflict, "memory revision conflict")
		}
		if old.UpdatedAt.After(*message.CommittedAt) {
			return errs.New(errs.CodeValidation, "memory newer than the request")
		}
		actor := *auth.MustFromContext(ctx)
		actor.IdempotencyKey = key
		dctx := context.WithValue(auth.WithContext(ctx, &actor), correctionAuthority{}, true)
		service := *t.management
		service.db = tenantdata.GuardedDB(tx)
		request := MemoryCorrectRequest{ID: old.ID, Revision: old.Revision, Summary: input.Summary, Content: input.Content, DatePrecision: old.DatePrecision, SourceMessageID: message.ID, SourceRunID: run.ID, SourceConversationID: run.ConversationID, Citation: "assistant_direct_update"}
		if old.LocalDate != nil {
			request.LocalDate = old.LocalDate.Format("2006-01-02")
		}
		if _, err := service.Correct(dctx, request); err != nil {
			return err
		}
		result.Data = map[string]any{"updated": true}
		return nil
	})
	if err != nil {
		var app *errs.AppError
		if errors.As(err, &app) && (app.Code == errs.CodeValidation || app.Code == errs.CodeNotFound || app.Code == errs.CodeConflict) {
			return invalidTool("invalid_request"), nil
		}
		return invalidTool("write_unavailable"), nil
	}
	return result, nil
}

// Do not trust tool message payloads, or references from a previous Run.
func toolReferences(db tenantdata.TenantDatabase, t *runtimecontext.TrustedRuntimeContext, calls []string) (map[string]uint64, error) {
	rows, err := tenantdata.TenantRaw[struct {
		ID       string
		Revision uint64
	}](db, `WITH trusted AS (SELECT ?::text tenant_id) SELECT DISTINCT item->>'id' AS id,(item->>'revision')::bigint AS revision
 FROM ai_tool_invocations i JOIN ai_agent_tool_bindings b ON b.tenant_id=i.tenant_id AND b.agent_id=? AND b.tool_id=i.tool_id AND b.status='enabled'
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(i.result_json->'data'->'items')='array' THEN i.result_json->'data'->'items' ELSE '[]'::jsonb END) item
 WHERE i.tenant_id=(SELECT tenant_id FROM trusted) AND i.principal_id=? AND i.agent_run_id=? AND i.tool_call_id IN ? AND i.status='completed'
 AND i.tool_id IN ? AND item->>'revision' IS NOT NULL AND item->>'id' IS NOT NULL ORDER BY id,revision DESC LIMIT 20`,
		t.AgentID, t.PrincipalID, t.RunID, calls, []string{ToolID, ReadID, ListID, HistoryID})
	refs := map[string]uint64{}
	for _, row := range rows {
		if row.Revision > refs[row.ID] {
			refs[row.ID] = row.Revision
		}
	}
	return refs, err
}
