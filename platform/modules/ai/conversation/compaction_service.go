package conversation

import (
	"context"
	"slices"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

type ContextCompactionService struct {
	db            *gorm.DB
	conversations *ConversationService
	models        aimodel.Resolver
	tokenizer     aiconversation.Tokenizer
	memory        aiconversation.DurableMemoryFlushHook
}

func NewContextCompactionService(db *gorm.DB, conversations *ConversationService, models aimodel.Resolver) *ContextCompactionService {
	return &ContextCompactionService{db: db, conversations: conversations, models: models, tokenizer: aiconversation.JSONTokenizer{}, memory: aiconversation.NoopMemoryFlushHook{}}
}
func (s *ContextCompactionService) SetMemoryFlushHook(h aiconversation.DurableMemoryFlushHook) {
	if h != nil {
		s.memory = h
	}
}

// FlushBeforeSummarization evaluates completed runs in the durable session
// before its summary is recorded. EvaluateRun is idempotent across callbacks
// and the terminal outbox job.
func (s *ContextCompactionService) FlushBeforeSummarization(ctx context.Context, conversationID string) error {
	session, err := NewSessionService(s.conversations).Load(ctx, conversationID)
	if err != nil {
		return err
	}
	if len(session.Messages) == 0 {
		return nil
	}
	// Only the optional learning hook degrades. Session authorization and
	// audit writes must still fail closed. Terminal jobs own durable retries.
	bounded, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if err := s.memory.FlushBeforeCompaction(bounded, conversationID, session.Messages[0].Sequence, session.Messages[len(session.Messages)-1].Sequence); err != nil {
		logging.Warn(ctx, "memory flush unavailable", "conversation_id", conversationID)
	}
	return ctx.Err()
}

type ModelContextBudget = aimodel.ContextBudget

func ResolveModelContextBudget(limits aimodel.Limits) (ModelContextBudget, error) {
	return aimodel.ResolveContextBudget(limits)
}

func (s *ContextCompactionService) ContextTokenLimit(ctx context.Context, modelAlias string) (int, error) {
	budget, err := s.ModelTurnBudget(ctx, modelAlias)
	if err != nil {
		return 0, err
	}
	return budget.AvailableTokens, nil
}

func (s *ContextCompactionService) ModelTurnBudget(ctx context.Context, modelAlias string) (ModelContextBudget, error) {
	resolved, err := s.models.Resolve(ctx, modelAlias, aimodel.CapabilityRequirements{
		ModelType:        aimodel.ModelTypeChat,
		InputModalities:  []aimodel.Modality{aimodel.ModalityText},
		OutputModalities: []aimodel.Modality{aimodel.ModalityText},
	})
	if err != nil {
		return ModelContextBudget{}, err
	}
	budget, err := ResolveModelContextBudget(resolved.Limits)
	if err != nil {
		return ModelContextBudget{}, err
	}
	return budget, nil
}

func (s *ContextCompactionService) EstimateRequestTokens(ctx context.Context, request aimodelruntime.GenerateRequest) (int, error) {
	request.ToolScopeID = ""
	request.EnableTools = len(request.Tools) > 0
	// Some callers estimate canonical history before session assembly.
	// Use exactly the bounded text that assembly sends to the provider.
	request.Messages = slices.Clone(request.Messages)
	for i, msg := range request.Messages {
		var projected []aimodelruntime.ContentPart
		for j, part := range msg.Content {
			var text aimodelruntime.ContentPart
			var err error
			switch part.Type {
			case aimodelruntime.PartOutputVideo:
				text, err = part.ProjectOutputVideo()
			case aimodelruntime.PartOutputAudio:
				text, err = part.ProjectOutputAudio()
			default:
				continue
			}
			if err != nil {
				return 0, err
			}
			if projected == nil {
				projected = slices.Clone(msg.Content)
				request.Messages[i].Content = projected
			}
			projected[j] = text
		}
	}
	tokens, err := s.tokenizer.Count(ctx, request)
	if err != nil {
		return 0, err
	}
	for _, message := range request.Messages {
		for _, part := range message.Content {
			if part.ImageAttachmentID != "" {
				tokens += aimodelruntime.MultimodalTokenEstimate
			}
		}
	}
	return tokens, nil
}

type CompactionDiagnosticsRequest struct {
	ConversationID string `json:"conversation_id" validate:"required"`
	ModelAlias     string `json:"model_alias"`
}

func (s *ContextCompactionService) Diagnostics(ctx context.Context, r CompactionDiagnosticsRequest) (any, error) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized")
	}
	if _, _, err := s.conversations.get(ctx, r.ConversationID, false); err != nil {
		return nil, err
	}
	tdb, err := tenantdata.TenantDB(ctx, s.db)
	if err != nil {
		return nil, err
	}
	rows, err := tenantdata.TenantRaw[ContextSnapshot](tdb, `SELECT id, tenant_id, conversation_id, conversation_revision,
source_sequence_from, source_sequence_to, policy_version, compaction_depth, reason, quality_status, token_estimate, created_at
FROM ai_context_snapshots WHERE tenant_id=? AND conversation_id=? AND kind=? ORDER BY created_at DESC LIMIT 20`, r.ConversationID, "compacted")
	if err != nil {
		return nil, err
	}
	result := map[string]any{"snapshots": rows}
	if r.ModelAlias != "" {
		resolved, err := s.models.Resolve(ctx, r.ModelAlias, aimodel.CapabilityRequirements{ModelType: aimodel.ModelTypeChat, InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}})
		if err != nil {
			return nil, err
		}
		contextBudget, budgetErr := ResolveModelContextBudget(resolved.Limits)
		if budgetErr != nil {
			result["status"] = "failed"
			result["reason"] = "model_context_window_unavailable"
			return result, nil
		}
		reserved := contextBudget.ReservedOutputTokens
		margin := contextBudget.SafetyMarginTokens
		available := contextBudget.AvailableTokens
		assembly, err := s.conversations.Assemble(ctx, aiconversation.AssemblyRequest{ConversationID: r.ConversationID, MaxTokens: available, MaxBytes: available * 8})
		if err != nil {
			return nil, err
		}
		result["status"] = assembly.Status
		result["reason"] = assembly.Reason
		result["budget"] = map[string]any{"context_window": resolved.Limits.ContextWindow, "reserved_output_tokens": reserved, "safety_margin_tokens": margin, "available_tokens": available, "estimated_tokens": assembly.Budget.EstimatedTokens}
	}
	return result, nil
}
