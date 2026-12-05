package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

// RecordSummary is called only after Eino successfully rewrites the model
// state. The snapshot is an audit record of that rewrite, never a source for
// the next turn: the next turn reloads canonical messages from the Store.
func (s *ContextCompactionService) RecordSummary(ctx context.Context, run *AgentRun, stepID, modelAlias string, index int, event einoadapter.SummaryEvent) (*ContextSnapshot, error) {
	if event.Summary == "" {
		return nil, fmt.Errorf("Eino summarization returned empty summary")
	}
	session, err := NewSessionService(s.conversations).Load(ctx, run.ConversationID)
	if err != nil {
		return nil, err
	}
	if len(session.Messages) == 0 {
		return nil, fmt.Errorf("cannot summarize an empty session")
	}
	resolved, err := s.models.Resolve(ctx, modelAlias, aimodel.CapabilityRequirements{
		ModelType:        aimodel.ModelTypeChat,
		InputModalities:  []aimodel.Modality{aimodel.ModalityText},
		OutputModalities: []aimodel.Modality{aimodel.ModalityText},
	})
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(map[string]any{
		"schema_version": "1", "summary": event.Summary,
		"before_message_count": event.BeforeMessages,
		"after_message_count":  event.AfterMessages,
	})
	if err != nil {
		return nil, err
	}
	return s.conversations.CreateSnapshot(ctx, SnapshotCreateRequest{
		ConversationID: run.ConversationID, ModelDeploymentID: resolved.DeploymentID,
		Kind: "compacted", PolicyVersion: "eino-summarization-v1", SchemaVersion: "1",
		PromptVersion: "eino-default", SummarizerDeploymentID: resolved.DeploymentID,
		Reason: "context_window_pressure", QualityStatus: "valid",
		IdempotencyKey: fmt.Sprintf("run:%s:step:%s:summary:%d", run.ID, stepID, index),
		Payload:        payload, TokenEstimate: (len(event.Summary) + 3) / 4,
		SourceSequenceFrom: session.Messages[0].Sequence,
		SourceSequenceTo:   session.Messages[len(session.Messages)-1].Sequence,
	})
}
