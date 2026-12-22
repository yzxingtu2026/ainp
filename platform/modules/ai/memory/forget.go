package memory

import (
	"context"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// Owner-management delegations carry a verified user-command authority; tool
// results and page content never supply the selector.
type forgetAuthority struct{}

func clarificationResult() *aitool.Result {
	return &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "Ask the user to identify one memory or the current project.", Data: map[string]any{"forgotten": false, "clarification_required": true}}
}

// The assistant supplies ids or clear_project from its own memory views and the
// user's request. The committed user message stays the structural gate;
// governance still decides every erasure.
func (t *MemoryTool) forget(ctx context.Context, trusted *runtimecontext.TrustedRuntimeContext, input aitool.MemoryForgetInput) (*aitool.Result, error) {
	if t.management == nil {
		return invalidTool("write_unavailable"), nil
	}
	if len(input.IDs) == 0 && !input.ClearProject {
		return clarificationResult(), nil
	}
	result := clarificationResult()
	err := t.retriever.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, trusted.PrincipalID); err != nil {
			return err
		}
		n, err := checkRuntime(ctx, tx)
		if err != nil {
			return err
		}
		receipt := MemoryForgetReceipt{}
		found := tx.Where("user_id=? AND run_id=?", n.UserID, trusted.RunID).Limit(1).Find(&receipt)
		if found.Error != nil {
			return found.Error
		}
		if found.RowsAffected == 1 {
			result = forgottenReceipt(receipt.DeletedCount)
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
		actor := *auth.MustFromContext(ctx)
		dctx := context.WithValue(auth.WithContext(ctx, &actor), forgetAuthority{}, true)
		service := *t.management
		service.db = tenantdata.GuardedDB(tx)
		gov := *service.governance
		gov.db = service.db
		service.governance = &gov
		var count int64
		if input.ClearProject {
			project := n.ProjectID
			if input.ProjectID != "" {
				project = &input.ProjectID
			}
			if project == nil {
				return nil
			}
			if _, err := (TrustedNamespaceAuthorizer{DB: tenantdata.GuardedDB(tx)}).Resolve(dctx, n.AgentID, project); err != nil {
				return err
			}
			var newer int64
			if err := tx.Model(&MemoryItem{}).Where("user_id=? AND project_id=? AND updated_at>?", n.UserID, *project, *message.CommittedAt).Count(&newer).Error; err != nil {
				return err
			}
			if newer > 0 {
				return nil
			}
			token, err := memoryRevisionToken(tx, n.UserID)
			if err != nil {
				return err
			}
			actor.IdempotencyKey = "memory-forget:" + run.ID
			cleared, err := service.Clear(dctx, MemoryClearRequest{Scope: "project", ProjectID: *project, RevisionToken: token})
			if err != nil {
				return err
			}
			count = cleared.(map[string]any)["deleted_count"].(int64)
		} else {
			seen := map[string]bool{}
			for _, id := range input.IDs {
				if seen[id] {
					continue
				}
				seen[id] = true
				var item MemoryItem
				if err := tx.Where("user_id=? AND forgotten_at IS NULL AND sensitivity='normal' AND (agent_id IS NULL OR agent_id=?) AND project_id IS NOT DISTINCT FROM ?", n.UserID, trusted.AgentID, n.ProjectID).Where("id=?", id).First(&item).Error; err != nil {
					return errs.New(errs.CodeNotFound, "memory not found")
				}
				if item.UpdatedAt.After(*message.CommittedAt) {
					return errs.New(errs.CodeValidation, "memory newer than the request")
				}
				actor.IdempotencyKey = "memory-forget:" + run.ID + ":" + item.ID
				if _, err := service.Decision(dctx, MemoryMutationRequest{ID: item.ID, Revision: item.Revision}, "revoke"); err != nil {
					return err
				}
				count++
			}
		}
		result = forgottenReceipt(count)
		return tx.Create(&MemoryForgetReceipt{UserID: n.UserID, RunID: run.ID, DeletedCount: count}).Error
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

func forgottenReceipt(count int64) *aitool.Result {
	return &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "Memory deletion committed. The original chat is preserved.", Data: map[string]any{"forgotten": true, "deleted_count": count}}
}
