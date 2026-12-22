package memory

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

// A model may ask us to inspect the signed-in user's command. Only that
// command supplies the selector. Never interpret quoted tool or page content.
type forgetAuthority struct{}

var forgetCommand = regexp.MustCompile(`(?i)^(?:请(?:帮我)?|帮我|please\s+)?(?:忘掉|忘记|删除记忆|删除这条记忆|forget\s+|delete memory\s+|清空|clear\s+)`)
var projectCommand = regexp.MustCompile(`(?i)^(?:请(?:帮我)?|帮我|please\s+)?(?:清空(?:项目\s*(.+?)\s*的记忆|当前项目的记忆)|clear (?:memories for project (.+)|this project's memories))$`)

func (t *MemoryTool) forget(ctx context.Context, trusted *runtimecontext.TrustedRuntimeContext) (*aitool.Result, error) {
	if t.management == nil {
		return invalidTool("write_unavailable"), nil
	}
	result := &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "Ask the user to identify one memory or the current project.", Data: map[string]any{"forgotten": false, "clarification_required": true}}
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
		var message ConversationMessage
		if err := tx.Where("id=? AND conversation_id=? AND role='user' AND status='committed' AND (author_user_id IS NULL OR author_user_id=?)", run.TriggerMessageID, run.ConversationID, n.UserID).First(&message).Error; err != nil {
			return err
		}
		raw, ok := eligibleText(message, aimodelruntime.PartInputText)
		raw = strings.TrimRight(strings.TrimSpace(raw), "。.!！")
		prefix := forgetCommand.FindString(raw)
		if message.CommittedAt == nil || !ok || prefix == "" || strings.ContainsAny(raw, "\r\n;；") {
			return nil
		}
		actor := *auth.MustFromContext(ctx)
		actor.IdempotencyKey = "memory-forget:" + run.ID
		ctx = context.WithValue(auth.WithContext(ctx, &actor), forgetAuthority{}, true)
		service := *t.management
		service.db = tenantdata.GuardedDB(tx)
		gov := *service.governance
		gov.db = service.db
		service.governance = &gov
		var count int64
		if parts := projectCommand.FindStringSubmatch(raw); parts != nil {
			project := n.ProjectID
			named := strings.TrimSpace(parts[1] + parts[2])
			if named != "" {
				if project != nil && *project != named {
					return nil
				}
				project = &named
			}
			if project == nil {
				return nil
			}
			if _, err := (TrustedNamespaceAuthorizer{DB: tenantdata.GuardedDB(tx)}).Resolve(ctx, n.AgentID, project); err != nil {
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
			cleared, err := service.Clear(ctx, MemoryClearRequest{Scope: "project", ProjectID: *project, RevisionToken: token})
			if err != nil {
				return err
			}
			count = cleared.(map[string]any)["deleted_count"].(int64)
		} else {
			if strings.Contains(prefix, "清空") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(prefix)), "clear") {
				return nil
			}
			target := strings.Trim(strings.TrimSpace(strings.TrimPrefix(raw, prefix)), "：: \"“”")
			if len([]rune(target)) < 2 || len([]rune(target)) > 512 {
				return nil
			}
			var hits []MemoryItem
			err := tx.Where("user_id=? AND "+runtimeErasablePredicate, n.UserID, erasableStatuses, trusted.AgentID, n.ProjectID).
				Where("id=? OR strpos(lower(content),lower(?))>0 OR strpos(lower(summary),lower(?))>0", target, target, target).Limit(2).Find(&hits).Error
			if err != nil {
				return err
			}
			if len(hits) != 1 || hits[0].UpdatedAt.After(*message.CommittedAt) {
				return nil
			}
			if _, err := service.Decision(ctx, MemoryMutationRequest{ID: hits[0].ID, Revision: hits[0].Revision}, "revoke"); err != nil {
				return err
			}
			count = 1
		}
		result = forgottenReceipt(count)
		return tx.Create(&MemoryForgetReceipt{UserID: n.UserID, RunID: run.ID, DeletedCount: count}).Error
	})
	if err != nil {
		return invalidTool("write_unavailable"), nil
	}
	return result, nil
}

func forgottenReceipt(count int64) *aitool.Result {
	return &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "Memory deletion committed. The original chat is preserved.", Data: map[string]any{"forgotten": true, "deleted_count": count}}
}

// Direct ids come from the assistant's own memory views. The committed user
// request stays the structural gate; governance still decides every erasure.
func (t *MemoryTool) forgetDirect(ctx context.Context, trusted *runtimecontext.TrustedRuntimeContext, ids []string) (*aitool.Result, error) {
	if t.management == nil {
		return invalidTool("write_unavailable"), nil
	}
	result := &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "memory forget checked", Data: map[string]any{"forgotten": false}}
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
		service := *t.management
		service.db = tenantdata.GuardedDB(tx)
		gov := *service.governance
		gov.db = service.db
		service.governance = &gov
		var count int64
		seen := map[string]bool{}
		for _, id := range ids {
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
			dctx := context.WithValue(auth.WithContext(ctx, &actor), forgetAuthority{}, true)
			if _, err := service.Decision(dctx, MemoryMutationRequest{ID: item.ID, Revision: item.Revision}, "revoke"); err != nil {
				return err
			}
			count++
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
