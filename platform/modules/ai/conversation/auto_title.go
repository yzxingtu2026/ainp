package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/revision"
	"gorm.io/gorm"
)

const (
	autoTitleJob         = "ai.conversation.generate_title"
	autoTitleMaxAttempts = 3
	titlePending         = "pending"
	titleGenerating      = "generating"
	autoTitleClaimTTL    = 2 * time.Minute
)

type autoTitlePayload struct {
	RunID string `json:"run_id"`
}

func registerAutoTitle(a *app.App, runtime *AgentRuntimeService) error {
	if a.Outbox != nil {
		err := a.Outbox.RegisterHandler(outbox.HandlerFunc{HandlerName: "ai.enqueue_conversation_title", Types: []string{agentRunTerminalEvent}, Fn: func(ctx context.Context, env outbox.Envelope) error {
			var event struct {
				Status            string
				TerminalMessageID string `json:"terminal_message_id"`
			}
			if err := json.Unmarshal(env.Payload, &event); err != nil {
				return err
			}
			if event.Status != "completed" || event.TerminalMessageID == "" {
				return nil
			}
			ctx = taskContextFromEnvelope(ctx, env)
			run, err := runtime.autoTitleRun(ctx, env.AggregateID)
			if err != nil || run == nil {
				return err
			}
			if a.Jobs == nil || !a.Jobs.Enabled {
				return runtime.skipAutoTitle(ctx, run)
			}
			_, err = a.Jobs.Enqueuer.Enqueue(ctx, job.EnqueueInput{Type: autoTitleJob, IdempotencyKey: autoTitleJob + ":" + run.ConversationID, CausationID: env.ID, Payload: autoTitlePayload{RunID: run.ID}})
			return err
		}})
		if err != nil {
			return err
		}
	}
	if a.Jobs == nil {
		return nil
	}
	return a.Jobs.Register(job.Definition{Type: autoTitleJob, SchemaVersion: 1, Queue: job.QueueAI, Timeout: time.Minute, MaxAttempts: autoTitleMaxAttempts, Description: "Summarize the first conversation turn"}, job.HandlerFunc{JobType: autoTitleJob, Fn: func(ctx context.Context, env job.Envelope, raw json.RawMessage, _ job.Reporter) error {
		var payload autoTitlePayload
		if json.Unmarshal(raw, &payload) != nil || payload.RunID == "" {
			return job.Permanent(errors.New("invalid conversation title job"))
		}
		if env.Attempt > 1 {
			proceed, err := runtime.prepareAutoTitleRetry(ctx, payload.RunID)
			if err != nil || !proceed {
				return err
			}
		}
		err := runtime.generateAutoTitle(ctx, payload.RunID)
		if err != nil && (job.IsPermanent(err) || env.Attempt >= autoTitleMaxAttempts) {
			if clearErr := runtime.clearAutoTitleState(ctx, payload.RunID); clearErr != nil {
				logging.Warn(ctx, "conversation auto-title state cleanup failed")
			}
		}
		return err
	}})
}

// Both delivery stages verify committed, tenant-scoped facts. A delayed event for
// a later turn cannot take the first turn's job key.
func (s *AgentRuntimeService) autoTitleRun(ctx context.Context, id string) (*AgentRun, error) {
	ac, err := conversationActor(ctx)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	eligible := db.Model(&Conversation{}).Select("id").Where("owner_user_id=? AND auto_title_state=? AND temporary=false AND purpose=?", ac.PrincipalID, titlePending, ConversationPurposeWorkspace)
	var run AgentRun
	result := db.Where("id=? AND user_id=? AND status=? AND workflow_run_id IS NULL AND terminal_message_id IS NOT NULL AND conversation_id IN (?)", id, ac.PrincipalID, "completed", eligible).Limit(1).Find(&run)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	var first ConversationMessage
	result = db.Select("id").Where("conversation_id=? AND role=?", run.ConversationID, "user").Order("sequence").Limit(1).Find(&first)
	if result.Error != nil || first.ID != run.TriggerMessageID {
		return nil, result.Error
	}
	return &run, nil
}

func (s *AgentRuntimeService) skipAutoTitle(ctx context.Context, run *AgentRun) error {
	return s.db.WithContext(ctx).Model(&Conversation{}).
		Where("id=? AND owner_user_id=? AND auto_title_state=?", run.ConversationID, run.UserID, titlePending).
		Updates(map[string]any{"auto_title_state": "", "auto_title_claimed_at": nil}).Error
}

// prepareAutoTitleRetry returns whether the retried job should run again. An
// expired claim goes back to pending. A fresh claim means the previous attempt
// died mid-call, so its outcome is indeterminate: keep the fallback title and
// clear the claim instead of replaying the paid call.
func (s *AgentRuntimeService) prepareAutoTitleRetry(ctx context.Context, runID string) (bool, error) {
	principalID, conversationID, err := s.autoTitleConversation(ctx, runID)
	if err != nil || conversationID == "" {
		return conversationID != "", err
	}
	cutoff := time.Now().UTC().Add(-autoTitleClaimTTL)
	db := s.db.WithContext(ctx)
	recovered := db.Model(&Conversation{}).
		Where("id=? AND owner_user_id=? AND auto_title_state=? AND (auto_title_claimed_at IS NULL OR auto_title_claimed_at < ?)", conversationID, principalID, titleGenerating, cutoff).
		Updates(map[string]any{"auto_title_state": titlePending, "auto_title_claimed_at": nil})
	if recovered.Error != nil {
		return false, recovered.Error
	}
	if recovered.RowsAffected == 1 {
		return true, nil
	}
	abandoned := db.Model(&Conversation{}).
		Where("id=? AND owner_user_id=? AND auto_title_state=? AND auto_title_claimed_at IS NOT NULL AND auto_title_claimed_at >= ?", conversationID, principalID, titleGenerating, cutoff).
		Updates(map[string]any{"auto_title_state": "", "auto_title_claimed_at": nil})
	if abandoned.Error != nil {
		return false, abandoned.Error
	}
	return abandoned.RowsAffected == 0, nil
}

func (s *AgentRuntimeService) autoTitleConversation(ctx context.Context, runID string) (string, string, error) {
	ac, err := conversationActor(ctx)
	if err != nil {
		return "", "", err
	}
	var run AgentRun
	result := s.db.WithContext(ctx).Select("conversation_id").Where("id=? AND user_id=?", runID, ac.PrincipalID).Limit(1).Find(&run)
	if result.Error != nil {
		return "", "", result.Error
	}
	return ac.PrincipalID, run.ConversationID, nil
}

func (s *AgentRuntimeService) clearAutoTitleState(ctx context.Context, runID string) error {
	principalID, conversationID, err := s.autoTitleConversation(ctx, runID)
	if err != nil || conversationID == "" {
		return err
	}
	return s.db.WithContext(ctx).Model(&Conversation{}).
		Where("id=? AND owner_user_id=? AND auto_title_state IN (?,?)", conversationID, principalID, titlePending, titleGenerating).
		Updates(map[string]any{"auto_title_state": "", "auto_title_claimed_at": nil}).Error
}

func (s *AgentRuntimeService) generateAutoTitle(ctx context.Context, id string) error {
	run, err := s.autoTitleRun(ctx, id)
	if err != nil || run == nil {
		return err
	}
	ctx, denied := s.authorizeRun(ctx, run)
	if denied != "" {
		_ = s.skipAutoTitle(ctx, run)
		return job.Permanent(errors.New("conversation title authorization unavailable"))
	}
	alias, err := aiconversation.AutoTitleAlias(ctx, s.settings, run.TenantID)
	if err != nil {
		return err
	}
	db := s.db.WithContext(ctx)
	row := func(state string) *gorm.DB {
		return db.Model(&Conversation{}).Where("id=? AND owner_user_id=? AND temporary=false AND auto_title_state=?", run.ConversationID, run.UserID, state)
	}
	if alias == "" {
		return row(titlePending).Updates(map[string]any{"auto_title_state": "", "auto_title_claimed_at": nil}).Error
	}
	var question, answer ConversationMessage
	if err = db.Where("id=? AND conversation_id=? AND role=? AND status=?", run.TriggerMessageID, run.ConversationID, "user", "committed").First(&question).Error; err != nil {
		return err
	}
	if err = db.Where("id=? AND conversation_id=? AND run_id=? AND role=? AND status=?", *run.TerminalMessageID, run.ConversationID, run.ID, "assistant", "committed").First(&answer).Error; err != nil {
		return err
	}

	// Claim once before the paid call. A redelivery after a worker crash must
	// preserve the fallback instead of replaying an indeterminate invocation.
	claim := row(titlePending).Updates(map[string]any{"auto_title_state": titleGenerating, "auto_title_claimed_at": gorm.Expr("CURRENT_TIMESTAMP")})
	if claim.Error != nil || claim.RowsAffected != 1 {
		return claim.Error
	}
	title, modelErr := s.summarizeTitle(ctx, alias, question, answer)
	if modelErr == nil {
		currentAlias, e := aiconversation.AutoTitleAlias(ctx, s.settings, run.TenantID)
		if e != nil || currentAlias != alias {
			title = ""
		}
	}
	// Re-read the revision after the model returns: messages may have arrived.
	// A manual rename clears the claim even when the user kept the same title.
	for {
		var current Conversation
		result := row(titleGenerating).Select("revision").Limit(1).Find(&current)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		updates := map[string]any{"auto_title_state": "", "auto_title_claimed_at": nil}
		if title != "" {
			updates["title"] = title
			updates["revision"] = gorm.Expr("revision+1")
		}
		result = row(titleGenerating).Scopes(revision.WithExpectedRevision(int64(current.Revision))).Updates(updates)
		if e := revision.CheckUpdateResult(result); errors.Is(e, revision.ErrRevisionConflict) {
			continue
		} else if e != nil {
			return e
		}
		break
	}
	if modelErr != nil {
		return job.Permanent(modelErr)
	}
	return nil
}

// ValidGeneratedTitle checks the persisted title contract.
func ValidGeneratedTitle(value string) bool {
	return value != "" && utf8.RuneCountInString(value) <= 20 && strings.IndexFunc(value, unicode.IsControl) < 0
}

// TitleSourceText extracts bounded canonical text parts of one role and content type.
func TitleSourceText(raw json.RawMessage, kind aimodelruntime.PartType) string {
	var parts []aimodelruntime.ContentPart
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	const limit = 2000
	text := make([]rune, 0, limit)
	for _, part := range parts {
		if part.Type != kind || part.Text == "" {
			continue
		}
		if len(text) > 0 {
			text = append(text, ' ')
		}
		for _, r := range part.Text {
			if len(text) == limit {
				return strings.TrimSpace(string(text))
			}
			text = append(text, r)
		}
		if len(text) == limit {
			break
		}
	}
	return strings.TrimSpace(string(text))
}

func (s *AgentRuntimeService) summarizeTitle(ctx context.Context, alias string, question, answer ConversationMessage) (string, error) {
	input := map[string]string{"question": TitleSourceText(question.Content, aimodelruntime.PartInputText), "answer": TitleSourceText(answer.Content, aimodelruntime.PartOutputText)}
	if input["answer"] == "" {
		return "", nil
	}
	body, _ := json.Marshal(input)
	if s.modelRuntime == nil {
		return "", errors.New("conversation title model unavailable")
	}
	model, err := s.modelRuntime.NewChatModel(ctx, alias)
	if err != nil {
		return "", errors.New("conversation title model unavailable")
	}
	contract := &aimodelruntime.StructuredOutput{Name: "conversation_title", Strict: true, Schema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["title"],"properties":{"title":{"type":"string","minLength":1,"maxLength":20}}}`)}
	max := int64(128)
	reply, err := model.Generate(ctx, aimodelruntime.GenerateRequest{ModelAlias: alias, Instructions: prompt.MustGet("ai/conversation-title"), Messages: []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: string(body)}}}}, StructuredOutput: contract, TimeoutMS: 30000, MaxOutputTokens: &max, Metadata: map[string]string{"purpose": "conversation_auto_title"}})
	if err != nil {
		return "", errors.New("conversation title generation failed")
	}
	if reply == nil || reply.FinishReason != aimodelruntime.FinishCompleted || aimodelruntime.ValidateStructuredResponse(reply, contract) != nil {
		return "", errors.New("invalid conversation title response")
	}
	var text strings.Builder
	for _, item := range reply.Output {
		text.WriteString(item.Text)
	}
	var value struct{ Title string }
	if json.Unmarshal([]byte(text.String()), &value) != nil {
		return "", errors.New("invalid conversation title response")
	}
	title := strings.TrimSpace(value.Title)
	if !ValidGeneratedTitle(title) {
		return "", errors.New("invalid conversation title")
	}
	return title, nil
}
