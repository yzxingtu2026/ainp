package conversation

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
)

// SessionValues are the durable, provider-independent values associated with a
// conversation. They are reconstructed from ai_conversations on every load so
// a turn can resume in a different process without relying on ADK state.
type SessionValues struct {
	TenantID       string
	OwnerUserID    string
	Title          string
	AgentID        string
	AgentVersionID string
	Purpose        string
	Visibility     string
	Status         string
	Revision       uint64
}

type Session struct {
	Conversation Conversation
	Values       SessionValues
	Messages     []ConversationMessage
}

// SessionService is the Postgres Session/Store boundary. ConversationService
// retains the public mutation API and its authorization and idempotency rules;
// the Store reads committed canonical messages by sequence.
type SessionService struct{ conversations *ConversationService }

func NewSessionService(conversations *ConversationService) *SessionService {
	return &SessionService{conversations: conversations}
}

// Session mutations share the existing authorization, revision and
// idempotency transactions used by the public conversation API.
func (s *SessionService) Create(ctx context.Context, request ConversationCreateRequest) (any, error) {
	return s.conversations.Create(ctx, request)
}

func (s *SessionService) Get(ctx context.Context, request ConversationGetRequest) (any, error) {
	return s.conversations.Get(ctx, request)
}

func (s *SessionService) Update(ctx context.Context, request ConversationUpdateRequest) (any, error) {
	return s.conversations.Update(ctx, request)
}

func (s *SessionService) Archive(ctx context.Context, request ConversationStateRequest) (any, error) {
	return s.conversations.Archive(ctx, request)
}

func (s *SessionService) Restore(ctx context.Context, request ConversationStateRequest) (any, error) {
	return s.conversations.Restore(ctx, request)
}

func (s *SessionService) DeleteArchived(ctx context.Context, conversationID string) error {
	return s.conversations.DeleteArchived(ctx, conversationID)
}

func (s *SessionService) CreateMessage(ctx context.Context, request MessageCreateRequest) (any, error) {
	return s.conversations.CreateMessage(ctx, request)
}

// Project builds a model-safe view of a loaded Session. Canonical Store rows
// remain unchanged; media, document and page capture handling lives in the
// existing projection code until all callers have moved to this boundary.
func (s *SessionService) Project(ctx context.Context, request aiconversation.AssemblyRequest) (*aiconversation.AssemblyResult, error) {
	return s.conversations.projectSession(ctx, request)
}

func (s *SessionService) Load(ctx context.Context, conversationID string) (*Session, error) {
	if s == nil || s.conversations == nil {
		return nil, errs.New(errs.CodeInternal, "session store unavailable")
	}
	row, _, err := s.conversations.get(ctx, conversationID, false)
	if err != nil {
		return nil, err
	}
	var records []ConversationMessage
	if err := s.conversations.db.WithContext(ctx).
		Where("conversation_id=? AND status=?", row.ID, "committed").
		Order("sequence ASC").Find(&records).Error; err != nil {
		return nil, err
	}
	return &Session{Conversation: *row, Values: SessionValues{
		TenantID: row.TenantID, OwnerUserID: row.OwnerUserID, Title: row.Title,
		AgentID: row.AgentID, AgentVersionID: row.AgentVersionID,
		Purpose: row.Purpose, Visibility: row.Visibility,
		Status: row.Status, Revision: row.Revision,
	}, Messages: records}, nil
}

// MessagesAfter uses the canonical sequence cursor, including across process
// restarts. The public ListMessages action uses the same Store semantics.
func (s *SessionService) MessagesAfter(ctx context.Context, conversationID string, after uint64, limit int) ([]ConversationMessage, error) {
	if s == nil || s.conversations == nil {
		return nil, errs.New(errs.CodeInternal, "session store unavailable")
	}
	row, _, err := s.conversations.get(ctx, conversationID, false)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, errs.New(errs.CodeValidation, "positive message limit required")
	}
	var records []ConversationMessage
	err = s.conversations.db.WithContext(ctx).
		Where("conversation_id=? AND status=? AND sequence>?", row.ID, "committed", after).
		Order("sequence ASC").Limit(limit).Find(&records).Error
	return records, err
}

// Append delegates to the canonical append transaction, preserving sequence,
// tenant isolation and idempotency for the Session Store.
func (s *SessionService) Append(ctx context.Context, conversationID, runID string, role aimodelruntime.Role, key string, content []aimodelruntime.ContentPart) (*ConversationMessage, error) {
	return s.conversations.AppendRuntimeMessage(ctx, conversationID, runID, string(role), key, content)
}
