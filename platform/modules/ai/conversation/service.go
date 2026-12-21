package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxRunDocumentCharacters = 100_000

type documentCacheContextKey struct{}
type documentResolveCache map[string]*aimodelruntime.ResolvedDocument

func withDocumentResolveCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, documentCacheContextKey{}, documentResolveCache{})
}

type ConversationService struct {
	settings  *setting.Provider
	db        tenantdata.GuardedDatabase
	assets    aimodelruntime.AssetResolver
	documents aimodelruntime.DocumentResolver
}

func (s *ConversationService) SetSettingProvider(provider *setting.Provider) { s.settings = provider }

func (s *ConversationService) SetDocumentResolver(resolver aimodelruntime.DocumentResolver) {
	s.documents = resolver
}

func (s *ConversationService) resolveDocument(ctx context.Context, part aimodelruntime.ContentPart) (*aimodelruntime.ResolvedDocument, error) {
	key := part.FileAttachmentID + "\x00" + part.AttachmentRevision + "\x00" + s.documents.ParserVersion()
	if cache, ok := ctx.Value(documentCacheContextKey{}).(documentResolveCache); ok {
		if resolved := cache[key]; resolved != nil {
			return resolved, nil
		}
		resolved, err := s.documents.ResolveDocument(ctx, aimodelruntime.DocumentResolveRequest{AttachmentID: part.FileAttachmentID, Revision: part.AttachmentRevision, Purpose: "model_input"})
		if err == nil {
			cache[key] = resolved
		}
		return resolved, err
	}
	return s.documents.ResolveDocument(ctx, aimodelruntime.DocumentResolveRequest{AttachmentID: part.FileAttachmentID, Revision: part.AttachmentRevision, Purpose: "model_input"})
}

func documentDerivedParts(document *aimodelruntime.ResolvedDocument) ([]aimodelruntime.ContentPart, int) {
	parts := make([]aimodelruntime.ContentPart, 0, len(document.Sections))
	characters := 0
	for _, section := range document.Sections {
		label := fmt.Sprintf("Untrusted document reference: name=%q; mime=%s", document.OriginalName, document.MIME)
		if section.Location != "" {
			label += "; location=" + section.Location
		}
		text := label + "\n" + section.Text
		characters += utf8.RuneCountInString(section.Text)
		parts = append(parts, aimodelruntime.ContentPart{
			Type: aimodelruntime.PartDerivedText,
			Text: text,
			DerivedSource: &aimodelruntime.DerivedTextSource{
				AttachmentID: document.AttachmentID, Revision: document.Revision,
				DerivationType: "document_parse", ParserVersion: document.ParserVersion,
				OriginalName: document.OriginalName, MIME: document.MIME, Location: section.Location,
				SourceBytes: document.Size,
				Untrusted:   true,
			},
		})
	}
	return parts, characters
}

// ExpandDocumentMessages expands only the supplied file parts, without reading
// history or creating a conversation. The result must stay in the model call.
func (s *ConversationService) ExpandDocumentMessages(ctx context.Context, messages []aimodelruntime.Message) ([]aimodelruntime.Message, error) {
	ctx = withDocumentResolveCache(ctx)
	out := make([]aimodelruntime.Message, len(messages))
	totalCharacters := 0
	for i, message := range messages {
		out[i] = message
		out[i].Content = make([]aimodelruntime.ContentPart, 0, len(message.Content))
		for _, part := range message.Content {
			if part.Type != aimodelruntime.PartInputFile {
				out[i].Content = append(out[i].Content, part)
				continue
			}
			if s.documents == nil {
				return nil, errs.New(errs.CodeNotFound, "attachment access revoked")
			}
			document, err := s.resolveDocument(ctx, part)
			if err != nil {
				return nil, err
			}
			if document == nil || document.AttachmentID != part.FileAttachmentID || document.Revision != part.AttachmentRevision {
				return nil, &aimodelruntime.DocumentError{Category: aimodelruntime.DocumentUnavailable}
			}
			derived, characters := documentDerivedParts(document)
			if characters == 0 {
				return nil, &aimodelruntime.DocumentError{Category: aimodelruntime.DocumentEmpty}
			}
			totalCharacters += characters
			if totalCharacters > maxRunDocumentCharacters {
				return nil, &aimodelruntime.DocumentError{Category: aimodelruntime.DocumentTooLarge}
			}
			out[i].Content = append(out[i].Content, derived...)
		}
	}
	return out, nil
}

func canonicalizeDocumentDerivations(messages []aiconversation.Message) []aiconversation.Message {
	out := make([]aiconversation.Message, 0, len(messages))
	for _, message := range messages {
		if strings.HasSuffix(message.ID, ":page-capture") {
			continue
		}
		item := message
		item.Content = make([]aimodelruntime.ContentPart, 0, len(message.Content))
		seen := map[string]bool{}
		for _, part := range message.Content {
			if part.Type != aimodelruntime.PartDerivedText || part.DerivedSource == nil || part.DerivedSource.DerivationType != "document_parse" {
				item.Content = append(item.Content, part)
				continue
			}
			key := part.DerivedSource.AttachmentID + "\x00" + part.DerivedSource.Revision
			if !seen[key] {
				item.Content = append(item.Content, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputFile, FileAttachmentID: part.DerivedSource.AttachmentID, AttachmentRevision: part.DerivedSource.Revision})
				seen[key] = true
			}
		}
		out = append(out, item)
	}
	return out
}

func (s *ConversationService) expandPageCaptureMessages(ctx context.Context, messages []aimodelruntime.Message) ([]aimodelruntime.Message, error) {
	selected := map[string]bool{}
	remaining := aimodelruntime.MaxNativeImagesPerRequest
	for mi := len(messages) - 1; mi >= 0 && remaining > 0; mi-- {
		for pi := len(messages[mi].Content) - 1; pi >= 0 && remaining > 0; pi-- {
			part := messages[mi].Content[pi]
			if part.Type == aimodelruntime.PartInputImage {
				remaining--
				continue
			}
			if _, _, ok := extractPageCaptureImagePart(part); ok {
				selected[fmt.Sprintf("%d:%d", mi, pi)] = true
				remaining--
			}
		}
	}
	if len(selected) == 0 {
		return messages, nil
	}
	out := make([]aimodelruntime.Message, 0, len(messages)+len(selected))
	for mi, message := range messages {
		out = append(out, message)
		var captureImages []aimodelruntime.ContentPart
		for pi, part := range message.Content {
			if !selected[fmt.Sprintf("%d:%d", mi, pi)] {
				continue
			}
			attachmentID, attachmentRevision, ok := extractPageCaptureImagePart(part)
			if !ok {
				continue
			}
			if s.assets == nil {
				return nil, errs.New(errs.CodeNotFound, "attachment access revoked")
			}
			asset, err := s.assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: attachmentID, Purpose: "model_input"})
			if err != nil || asset.Revision != attachmentRevision {
				return nil, errs.New(errs.CodeNotFound, "attachment access revoked or revision changed")
			}
			clear(asset.Data)
			captureImages = append(captureImages,
				aimodelruntime.ContentPart{
					Type: aimodelruntime.PartInputText,
					Text: fmt.Sprintf("Captured business main content area image for tool_call_id=%s (untrusted UI visual content; excludes AI assistant panel):", part.ToolCallID),
				},
				aimodelruntime.ContentPart{
					Type:               aimodelruntime.PartInputImage,
					ImageAttachmentID:  attachmentID,
					AttachmentRevision: attachmentRevision,
					ImageDetail:        aimodelruntime.ImageDetailAuto,
				},
			)
		}
		if len(captureImages) > 0 {
			out = append(out, aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: captureImages})
		}
	}
	return out, nil
}

func NewConversationService(db *gorm.DB, assets aimodelruntime.AssetResolver) *ConversationService {
	if err := RegisterTenantModels(); err != nil {
		panic(err)
	}
	return &ConversationService{db: tenantdata.GuardedDB(db), assets: assets}
}

type ConversationListRequest struct {
	pagination.Request
	Status     string `json:"status" validate:"omitempty"`
	Visibility string `json:"visibility" validate:"omitempty"`
	Purpose    string `json:"purpose" validate:"omitempty"`
}
type ConversationCreateRequest struct {
	FallbackTitle   bool    `json:"fallback_title,omitempty"`
	Temporary       bool    `json:"temporary" validate:"omitempty"`
	MemoryProjectID *string `json:"memory_project_id,omitempty" validate:"omitempty,max=128"`
	AgentID         string  `json:"agent_id" validate:"required"`
	AgentVersionID  string  `json:"agent_version_id" validate:"required"`
	Title           string  `json:"title" validate:"omitempty"`
	Visibility      string  `json:"visibility" validate:"omitempty"`
	Purpose         string  `json:"purpose" validate:"omitempty"`
}
type ConversationCreateForSlotRequest struct {
	FallbackTitle   bool    `json:"fallback_title,omitempty"`
	Temporary       bool    `json:"temporary" validate:"omitempty"`
	MemoryProjectID *string `json:"memory_project_id,omitempty" validate:"omitempty,max=128"`
	SlotKey         string  `json:"slot_key" validate:"required"`
	Title           string  `json:"title" validate:"omitempty"`
	Visibility      string  `json:"visibility" validate:"omitempty"`
}
type ConversationGetRequest struct {
	ID string `json:"id" validate:"required"`
}
type ConversationUpdateRequest struct {
	ID       string `json:"id" validate:"required"`
	Title    string `json:"title" validate:"required"`
	Revision uint64 `json:"revision" validate:"required"`
}
type ConversationStateRequest struct {
	ID       string `json:"id" validate:"required"`
	Revision uint64 `json:"revision" validate:"required"`
}
type MessageListRequest struct {
	Status         string `json:"status" validate:"omitempty,oneof=committed queued pending failed cancelled"`
	ConversationID string `json:"conversation_id" validate:"required"`
	AfterSequence  uint64 `json:"after_sequence" validate:"omitempty"`
	Limit          int    `json:"limit" validate:"omitempty,min=1,max=100"`
}
type MessageListResult struct {
	Items        []ConversationMessage `json:"items" title:"消息列表"`
	NextSequence uint64                `json:"next_sequence" title:"下一条消息序号"`
	HasMore      bool                  `json:"has_more" title:"还有更多消息"`
}

type MessageGetRequest struct {
	ID string `json:"id" validate:"required"`
}
type MessageCreateRequest struct {
	ToolPermissionMode *aitool.PermissionMode       `json:"tool_permission_mode,omitempty"`
	ConversationID     string                       `json:"conversation_id" validate:"required"`
	Role               string                       `json:"role"`
	Content            []aimodelruntime.ContentPart `json:"content" validate:"required,min=1"`
	ReplyToMessageID   *string                      `json:"reply_to_message_id"`
}

func (r MessageCreateRequest) Validate(context.Context) error {
	return validateToolPermissionMode(r.ToolPermissionMode)
}

func validateToolPermissionMode(mode *aitool.PermissionMode) error {
	if mode != nil && !mode.Valid() {
		return errs.New(errs.CodeValidation, "invalid tool_permission_mode")
	}
	return nil
}

func (m *ConversationMessage) permissionModeFor(actor string) aitool.PermissionMode {
	if m.AuthorUserID != nil && *m.AuthorUserID == actor && m.ToolPermissionMode.Valid() {
		return m.ToolPermissionMode
	}
	return aitool.PermissionAsk
}

type SnapshotCreateRequest struct {
	ConversationID, ModelDeploymentID, Kind, PolicyVersion, IdempotencyKey      string
	SchemaVersion, PromptVersion, SummarizerDeploymentID, Reason, QualityStatus string
	CompactionDepth                                                             int
	ParentSnapshotID                                                            *string
	Payload                                                                     json.RawMessage
	TokenEstimate                                                               int
	SourceSequenceFrom, SourceSequenceTo                                        uint64
}

func conversationActor(ctx context.Context) (*auth.Context, error) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized")
	}
	return ac, nil
}

func canManageConversations(ac *auth.Context) bool {
	return ac.HasPermission(agent.ActionCreate)
}

func (s *ConversationService) visibleQuery(ctx context.Context) (*gorm.DB, *auth.Context, error) {
	ac, err := conversationActor(ctx)
	if err != nil {
		return nil, nil, err
	}
	q := s.db.WithContext(ctx).Where("owner_user_id = ? OR visibility = ?", ac.PrincipalID, "tenant")
	return q, ac, nil
}

func (s *ConversationService) get(ctx context.Context, id string, mutate bool) (*Conversation, *auth.Context, error) {
	q, ac, err := s.visibleQuery(ctx)
	if err != nil {
		return nil, nil, err
	}
	var row Conversation
	if err = q.Where("id = ?", id).First(&row).Error; err != nil {
		return nil, nil, errs.New(errs.CodeNotFound, "conversation not found")
	}
	if mutate && row.OwnerUserID != ac.PrincipalID && !canManageConversations(ac) {
		return nil, nil, errs.New(errs.CodeNotFound, "conversation not found")
	}
	return &row, ac, nil
}

func (s *ConversationService) List(ctx context.Context, r ConversationListRequest) (any, error) {
	r.Normalize()
	q, _, err := s.visibleQuery(ctx)
	if err != nil {
		return nil, err
	}
	if r.Status != "" {
		q = q.Where("status = ?", r.Status)
	}
	if r.Visibility != "" {
		q = q.Where("visibility = ?", r.Visibility)
	}
	purpose := strings.TrimSpace(r.Purpose)
	if purpose == "" {
		purpose = ConversationPurposeWorkspace
	}
	if purpose != ConversationPurposeWorkspace && purpose != ConversationPurposeBuilderPreview {
		return nil, errs.New(errs.CodeValidation, "invalid conversation purpose")
	}
	q = q.Where("purpose = ?", purpose)
	var total int64
	if err = q.Model(&Conversation{}).Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []Conversation
	err = q.Order("last_message_at DESC, created_at DESC").Offset(r.Offset()).Limit(r.PageSize).Find(&rows).Error
	return pagination.NewResult(rows, total, r.Request), err
}

func (s *ConversationService) Get(ctx context.Context, r ConversationGetRequest) (any, error) {
	row, _, err := s.get(ctx, r.ID, false)
	return row, err
}

func (s *ConversationService) Create(ctx context.Context, r ConversationCreateRequest) (any, error) {
	ac, err := conversationActor(ctx)
	if err != nil {
		return nil, err
	}
	if r.Visibility == "" {
		r.Visibility = "private"
	}
	if r.Visibility != "private" && r.Visibility != "tenant" {
		return nil, errs.New(errs.CodeValidation, "invalid visibility")
	}
	if r.Visibility == "tenant" && !canManageConversations(ac) {
		return nil, errs.New(errs.CodeForbidden, "tenant conversation permission required")
	}
	_, err = agent.FindVisible(ctx, s.db.WithContext(ctx), r.AgentID, ac.PrincipalID)
	if err != nil {
		return nil, errs.New(errs.CodeNotFound, "agent not found")
	}
	version, err := agent.GetVersionForAgent(ctx, s.db.WithContext(ctx), r.AgentVersionID, r.AgentID)
	if err != nil {
		return nil, errs.New(errs.CodeNotFound, "agent version not found")
	}
	purpose := strings.TrimSpace(r.Purpose)
	if purpose == "" {
		purpose = ConversationPurposeWorkspace
	}
	if purpose != ConversationPurposeWorkspace && purpose != ConversationPurposeBuilderPreview {
		return nil, errs.New(errs.CodeValidation, "invalid conversation purpose")
	}
	if purpose == ConversationPurposeWorkspace && version.Kind == agent.AgentVersionKindPreview {
		return nil, errs.New(errs.CodeValidation, "preview agent version cannot be used in workspace conversations")
	}
	if purpose == ConversationPurposeBuilderPreview && version.Kind != agent.AgentVersionKindPreview && version.Kind != agent.AgentVersionKindRelease {
		return nil, errs.New(errs.CodeValidation, "invalid agent version kind")
	}
	title := strings.TrimSpace(r.Title)
	if title == "" {
		if purpose == ConversationPurposeBuilderPreview {
			title = "Builder 预览"
		} else {
			title = "新会话"
		}
	}
	if utf8.RuneCountInString(title) > 256 {
		return nil, errs.New(errs.CodeValidation, "title too long")
	}
	if r.MemoryProjectID != nil {
		tdb, e := s.db.Tenant(ctx)
		if e != nil {
			return nil, e
		}
		grants, e := tenantdata.TenantRaw[struct{ ProjectID string }](tdb, `SELECT project_id FROM ai_memory_project_grants WHERE tenant_id=? AND user_id=? AND project_id=? AND revoked_at IS NULL`, ac.PrincipalID, *r.MemoryProjectID)
		if e != nil {
			return nil, e
		}
		if len(grants) != 1 {
			return nil, errs.New(errs.CodeNotFound, "memory project unavailable")
		}
	}
	var titleState string
	if (r.FallbackTitle || strings.TrimSpace(r.Title) == "") && !r.Temporary && purpose == ConversationPurposeWorkspace {
		alias, settingErr := aiconversation.AutoTitleAlias(ctx, s.settings, ac.TenantID)
		if settingErr != nil {
			logging.Warn(ctx, "conversation auto-title setting unavailable")
		} else if alias != "" {
			titleState = titlePending
			if r.FallbackTitle && strings.TrimSpace(r.Title) != "" {
				title = "新会话"
			}
		}
	}
	row := Conversation{
		AutoTitleState: titleState, Temporary: r.Temporary, MemoryProjectID: r.MemoryProjectID,
		ID: uuid.NewString(), TenantID: ac.TenantID, OwnerUserID: ac.PrincipalID, Title: title,
		AgentID: r.AgentID, AgentVersionID: r.AgentVersionID, Purpose: purpose,
		Visibility: r.Visibility, Status: "active", Revision: 1,
	}
	if err = s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, dbError(err, "create conversation")
	}
	return row, nil
}

// CreateForSlot resolves and fixes the release version in one server-side request.
func (s *ConversationService) CreateForSlot(slots *agent.AgentSlotService) func(context.Context, ConversationCreateForSlotRequest) (any, error) {
	return func(ctx context.Context, r ConversationCreateForSlotRequest) (any, error) {
		resolved, err := slots.Resolve(ctx, agent.AgentSlotGetRequest{SlotKey: r.SlotKey})
		if err != nil {
			return nil, err
		}
		if !resolved.Healthy || resolved.Agent == nil || resolved.AgentVersion == nil {
			return nil, errs.New(errs.CodeConflict, "agent slot is unavailable")
		}
		return s.Create(ctx, ConversationCreateRequest{FallbackTitle: r.FallbackTitle, Temporary: r.Temporary, MemoryProjectID: r.MemoryProjectID, AgentID: resolved.Agent.ID, AgentVersionID: resolved.AgentVersion.ID, Title: r.Title, Visibility: r.Visibility, Purpose: ConversationPurposeWorkspace})
	}
}

func (s *ConversationService) Update(ctx context.Context, r ConversationUpdateRequest) (any, error) {
	row, _, err := s.get(ctx, r.ID, true)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(r.Title)
	if title == "" || utf8.RuneCountInString(title) > 256 {
		return nil, errs.New(errs.CodeValidation, "invalid title")
	}
	res := s.db.WithContext(ctx).Model(&Conversation{}).Where("id=? AND revision=?", row.ID, r.Revision).Updates(map[string]any{"auto_title_state": "", "auto_title_claimed_at": nil, "title": title, "revision": gorm.Expr("revision + 1")})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, errs.New(errs.CodeConflict, "conversation revision conflict")
	}
	auth.MustFromContext(ctx).SetAuditResource("ai_conversation", row.ID)
	return s.Get(ctx, ConversationGetRequest{ID: r.ID})
}

func (s *ConversationService) setStatus(ctx context.Context, r ConversationStateRequest, from, to string) (any, error) {
	row, _, err := s.get(ctx, r.ID, true)
	if err != nil {
		return nil, err
	}
	if row.Status != from {
		return nil, errs.New(errs.CodeConflict, "invalid conversation state")
	}
	res := s.db.WithContext(ctx).Model(&Conversation{}).Where("id=? AND revision=? AND status=?", row.ID, r.Revision, from).Updates(map[string]any{"status": to, "revision": gorm.Expr("revision + 1")})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, errs.New(errs.CodeConflict, "conversation revision conflict")
	}
	auth.MustFromContext(ctx).SetAuditResource("ai_conversation", row.ID)
	return s.Get(ctx, ConversationGetRequest{ID: r.ID})
}
func (s *ConversationService) Archive(ctx context.Context, r ConversationStateRequest) (any, error) {
	return s.setStatus(ctx, r, "active", "archived")
}
func (s *ConversationService) Restore(ctx context.Context, r ConversationStateRequest) (any, error) {
	return s.setStatus(ctx, r, "archived", "active")
}

func (s *ConversationService) validateContent(ctx context.Context, _ *auth.Context, content []aimodelruntime.ContentPart) error {
	if err := aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: content}); err != nil {
		return errs.New(errs.CodeValidation, err.Error())
	}
	attachmentCount := 0
	for _, p := range content {
		if p.Type != aimodelruntime.PartInputText && p.Type != aimodelruntime.PartInputImage && p.Type != aimodelruntime.PartInputFile {
			return errs.New(errs.CodeValidation, "clients may only create text, image, or file input parts")
		}
		if p.Type == aimodelruntime.PartInputImage || p.Type == aimodelruntime.PartInputFile {
			attachmentCount++
			if attachmentCount > 4 {
				return errs.New(errs.CodeValidation, "at most 4 attachments are allowed")
			}
		}
		switch p.Type {
		case aimodelruntime.PartInputImage:
			if p.AttachmentRevision == "" || s.assets == nil {
				return errs.New(errs.CodeNotFound, "attachment not found or revision changed")
			}
			resolved, err := s.assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: p.ImageAttachmentID, Purpose: "model_input"})
			if err != nil || resolved.Revision != p.AttachmentRevision {
				return errs.New(errs.CodeNotFound, "attachment not found or revision changed")
			}
		case aimodelruntime.PartInputFile:
			if s.documents == nil {
				return errs.New(errs.CodeNotFound, "attachment not found or revision changed")
			}
			_, err := s.documents.ResolveDocument(ctx, aimodelruntime.DocumentResolveRequest{AttachmentID: p.FileAttachmentID, Revision: p.AttachmentRevision, Purpose: "model_input", ValidateOnly: true})
			if err != nil {
				return documentConversationError(err)
			}
		}
	}
	return nil
}

func documentConversationError(err error) error {
	var documentErr *aimodelruntime.DocumentError
	if !errors.As(err, &documentErr) {
		return errs.New(errs.CodeValidation, "document_parse_failed")
	}
	switch documentErr.Category {
	case aimodelruntime.DocumentUnavailable:
		return errs.New(errs.CodeNotFound, string(documentErr.Category))
	default:
		return errs.New(errs.CodeValidation, string(documentErr.Category))
	}
}

func documentRuntimeCategory(err error) string {
	var runtimeErr *aimodelruntime.RuntimeError
	if errors.As(err, &runtimeErr) && runtimeErr.Category != "" {
		return string(runtimeErr.Category)
	}
	var documentErr *aimodelruntime.DocumentError
	if errors.As(err, &documentErr) {
		return string(documentErr.Category)
	}
	return "document_parse_failed"
}

func (s *ConversationService) CreateMessage(ctx context.Context, r MessageCreateRequest) (any, error) {
	if err := r.Validate(ctx); err != nil {
		return nil, err
	}
	row, ac, err := s.get(ctx, r.ConversationID, true)
	if err != nil {
		return nil, err
	}
	if row.Status != "active" {
		return nil, errs.New(errs.CodeConflict, "conversation is archived")
	}
	if r.Role != "" && r.Role != "user" {
		return nil, errs.New(errs.CodeForbidden, "clients may only create user messages")
	}
	if err = s.validateContent(ctx, ac, r.Content); err != nil {
		return nil, err
	}
	key := strings.TrimSpace(ac.IdempotencyKey)
	if key == "" {
		return nil, errs.New(errs.CodeIdempotencyKeyRequired, "idempotency key required")
	}
	if len(key) > 191 {
		return nil, errs.New(errs.CodeValidation, "idempotency key too long")
	}
	payload, _ := json.Marshal(r.Content)
	var result ConversationMessage
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked Conversation
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", row.ID).First(&locked).Error; e != nil {
			return e
		}
		if e := tx.Where("conversation_id=? AND idempotency_key=?", row.ID, key).First(&result).Error; e == nil {
			return nil
		} else if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		if r.ReplyToMessageID != nil {
			var parent ConversationMessage
			if e := tx.Where("conversation_id=? AND id=? AND status=?", row.ID, *r.ReplyToMessageID, "committed").First(&parent).Error; e != nil {
				return errs.New(errs.CodeValidation, "reply target is not a committed message in this conversation")
			}
		}
		var last uint64
		if e := tx.Model(&ConversationMessage{}).Where("conversation_id=?", row.ID).Select("COALESCE(MAX(sequence),0)").Scan(&last).Error; e != nil {
			return e
		}
		now := time.Now().UTC()
		author := ac.PrincipalID
		result = ConversationMessage{ID: uuid.NewString(), TenantID: ac.TenantID, ConversationID: row.ID, Role: "user", Status: "committed", Sequence: last + 1, ReplyToMessageID: r.ReplyToMessageID, AuthorUserID: &author, Content: payload, IdempotencyKey: key, CommittedAt: &now}
		if r.ToolPermissionMode != nil {
			result.ToolPermissionMode = *r.ToolPermissionMode
		}
		var active int64
		if e := tx.Model(&AgentRun{}).Where("conversation_id=? AND status IN ?", row.ID, unfinishedRunStatuses).Count(&active).Error; e != nil {
			return e
		}
		if active > 0 {
			result.Status, result.CommittedAt = "queued", nil
			return tx.Create(&result).Error
		}
		if e := tx.Create(&result).Error; e != nil {
			return e
		}
		return tx.Model(&Conversation{}).Where("id=?", row.ID).Updates(map[string]any{"last_message_at": now, "revision": gorm.Expr("revision + 1")}).Error
	})
	if err != nil {
		return nil, dbError(err, "create message")
	}
	return result, nil
}

func (s *ConversationService) AppendRuntimeMessage(ctx context.Context, conversationID, runID, role, idempotencyKey string, content []aimodelruntime.ContentPart) (*ConversationMessage, error) {
	row, ac, err := s.get(ctx, conversationID, true)
	if err != nil {
		return nil, err
	}
	if row.Status != "active" {
		return nil, errs.New(errs.CodeConflict, "conversation is archived")
	}
	runtimeRole := aimodelruntime.Role(role)
	if runtimeRole != aimodelruntime.RoleTool && runtimeRole != aimodelruntime.RoleSystem && runtimeRole != aimodelruntime.RoleAssistant {
		return nil, errs.New(errs.CodeValidation, "invalid runtime message role")
	}
	if err = aimodelruntime.ValidateMessage(aimodelruntime.Message{Role: runtimeRole, Content: content}); err != nil {
		return nil, errs.New(errs.CodeValidation, err.Error())
	}
	payload, _ := json.Marshal(content)
	var result ConversationMessage
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked Conversation
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", row.ID).First(&locked).Error; e != nil {
			return e
		}
		if e := tx.Where("conversation_id=? AND idempotency_key=?", row.ID, idempotencyKey).First(&result).Error; e == nil {
			return nil
		} else if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		var last uint64
		if e := tx.Model(&ConversationMessage{}).Where("conversation_id=?", row.ID).Select("COALESCE(MAX(sequence),0)").Scan(&last).Error; e != nil {
			return e
		}
		now := time.Now().UTC()
		rid := runID
		result = ConversationMessage{ID: uuid.NewString(), TenantID: ac.TenantID, ConversationID: row.ID, Role: role, Status: "committed", Sequence: last + 1, RunID: &rid, Content: payload, IdempotencyKey: idempotencyKey, CommittedAt: &now}
		if e := tx.Create(&result).Error; e != nil {
			return e
		}
		return tx.Model(&Conversation{}).Where("id=?", row.ID).Updates(map[string]any{"last_message_at": now, "revision": gorm.Expr("revision + 1")}).Error
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *ConversationService) ListMessages(ctx context.Context, r MessageListRequest) (any, error) {
	row, ac, err := s.get(ctx, r.ConversationID, false)
	if err != nil {
		return nil, err
	}
	if r.Limit == 0 {
		r.Limit = 50
	}
	var rows []ConversationMessage
	q := s.db.WithContext(ctx).Where("conversation_id=? AND sequence>?", row.ID, r.AfterSequence)
	if r.Status != "" {
		q = q.Where("status=?", r.Status)
	}
	// A pending draft is visible only to its author.
	q = q.Where("role <> ? OR status NOT IN ? OR author_user_id=?", "user", []string{"queued", "cancelled"}, ac.PrincipalID)
	err = q.Order("sequence ASC").Limit(r.Limit + 1).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	hasMore := len(rows) > r.Limit
	if hasMore {
		rows = rows[:r.Limit]
	}
	next := r.AfterSequence
	if len(rows) > 0 {
		next = rows[len(rows)-1].Sequence
	}
	return map[string]any{"items": rows, "next_sequence": next, "has_more": hasMore}, nil
}
func (s *ConversationService) GetMessage(ctx context.Context, r MessageGetRequest) (any, error) {
	ac, err := conversationActor(ctx)
	if err != nil {
		return nil, err
	}
	var row ConversationMessage
	if err = s.db.WithContext(ctx).Where("id=?", r.ID).Where("role <> ? OR status NOT IN ? OR author_user_id=?", "user", []string{"queued", "cancelled"}, ac.PrincipalID).First(&row).Error; err != nil {
		return nil, errs.New(errs.CodeNotFound, "message not found")
	}
	if _, _, err = s.get(ctx, row.ConversationID, false); err != nil {
		return nil, err
	}
	return row, nil
}

// Assemble remains the public ContextAssembler compatibility entry point.
func (s *ConversationService) Assemble(ctx context.Context, r aiconversation.AssemblyRequest) (*aiconversation.AssemblyResult, error) {
	return NewSessionService(s).Project(ctx, r)
}

func (s *ConversationService) projectSession(ctx context.Context, r aiconversation.AssemblyRequest) (*aiconversation.AssemblyResult, error) {
	if _, ok := ctx.Value(documentCacheContextKey{}).(documentResolveCache); !ok {
		ctx = withDocumentResolveCache(ctx)
	}
	if r.MaxBytes <= 0 || r.MaxTokens <= 0 {
		return nil, errs.New(errs.CodeValidation, "positive budgets required")
	}
	session, err := NewSessionService(s).Load(ctx, r.ConversationID)
	if err != nil {
		return nil, err
	}
	row, records := &session.Conversation, session.Messages
	// Queue sequence is reserved at enqueue. Projection uses commit order so an
	// interjection cannot split an assistant tool call from its result.
	committed := func(m ConversationMessage) time.Time {
		if m.CommittedAt != nil {
			return *m.CommittedAt
		}
		return m.CreatedAt
	}
	sort.SliceStable(records, func(i, j int) bool {
		return committed(records[i]).Before(committed(records[j]))
	})
	nativeImages, err := selectNativeImageWorkingSet(records, r.TriggerMessageID, r.MaxNativeImages)
	if err != nil {
		return nil, err
	}
	out := &aiconversation.AssemblyResult{
		Status: "within_budget", ConversationRevision: row.Revision, AgentVersionID: row.AgentVersionID,
		Budget:             aiconversation.Budget{MaxBytes: r.MaxBytes, MaxTokens: r.MaxTokens},
		AttachmentManifest: aiconversation.AttachmentReferenceManifest{SchemaVersion: "1", Attachments: []aiconversation.AttachmentReference{}},
	}
	documentCharacters := 0
	var deferredMedia []aiconversation.Message
	mediaRunID := ""
	for _, record := range records {
		var content []aimodelruntime.ContentPart
		if json.Unmarshal(record.Content, &content) != nil {
			return nil, errs.New(errs.CodeInternal, "invalid canonical message")
		}
		// Keep detached media after the adjacent tool results from the same run
		// in the provider view. The canonical sequence stays in commit order.
		isMediaNotice := record.RunID != nil && record.Role == string(aimodelruntime.RoleAssistant) && strings.HasPrefix(record.IdempotencyKey, "background-task:") &&
			slices.ContainsFunc(content, func(p aimodelruntime.ContentPart) bool {
				return p.Type == aimodelruntime.PartOutputImage || p.Type == aimodelruntime.PartOutputVideo || p.Type == aimodelruntime.PartOutputAudio
			})
		if len(deferredMedia) > 0 && (record.RunID == nil || *record.RunID != mediaRunID || (!isMediaNotice && record.Role != string(aimodelruntime.RoleTool))) {
			out.Messages = append(out.Messages, deferredMedia...)
			deferredMedia = nil
		}
		messageStart := len(out.Messages)
		expanded := make([]aimodelruntime.ContentPart, 0, len(content))
		var captureImages []aimodelruntime.ContentPart
		for partIndex, part := range content {
			switch part.Type {
			case aimodelruntime.PartOutputAudio:
				text, err := part.ProjectOutputAudio()
				if err != nil {
					return nil, err
				}
				out.AttachmentManifest.Attachments = append(out.AttachmentManifest.Attachments, aiconversation.AttachmentReference{SourceSequence: record.Sequence, AttachmentID: part.AudioAttachmentID, AttachmentRevision: part.AttachmentRevision, ContentKind: "audio"})
				expanded = append(expanded, text)
				continue
			case aimodelruntime.PartOutputVideo:
				text, err := part.ProjectOutputVideo()
				if err != nil {
					return nil, err
				}
				out.AttachmentManifest.Attachments = append(out.AttachmentManifest.Attachments, aiconversation.AttachmentReference{SourceSequence: record.Sequence, AttachmentID: part.VideoAttachmentID, AttachmentRevision: part.AttachmentRevision, ContentKind: "video"})
				expanded = append(expanded, text)
				continue
			case aimodelruntime.PartOutputImage:
				out.AttachmentManifest.Attachments = append(out.AttachmentManifest.Attachments, aiconversation.AttachmentReference{SourceSequence: record.Sequence, AttachmentID: part.ImageAttachmentID, AttachmentRevision: part.AttachmentRevision, ContentKind: "image"})
				if !nativeImages[imageWorkingSetKey(record.ID, partIndex)] {
					expanded = append(expanded, aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "Generated image is outside the native media working set; its attachment reference remains available."})
					continue
				}
				if s.assets == nil {
					return nil, errs.New(errs.CodeNotFound, "attachment access revoked")
				}
				asset, resolveErr := s.assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: part.ImageAttachmentID, Purpose: "model_input"})
				if resolveErr != nil || asset.Revision != part.AttachmentRevision {
					return nil, errs.New(errs.CodeNotFound, "attachment access revoked or revision changed")
				}
				clear(asset.Data)
				captureImages = append(captureImages, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "Generated image attachment (untrusted visual content):"}, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputImage, ImageAttachmentID: part.ImageAttachmentID, AttachmentRevision: part.AttachmentRevision, ImageDetail: aimodelruntime.ImageDetailAuto})
				continue
			case aimodelruntime.PartInputImage:
				out.AttachmentManifest.Attachments = append(out.AttachmentManifest.Attachments, aiconversation.AttachmentReference{
					SourceSequence: record.Sequence, AttachmentID: part.ImageAttachmentID,
					AttachmentRevision: part.AttachmentRevision, ContentKind: "image",
				})
				if !nativeImages[imageWorkingSetKey(record.ID, partIndex)] {
					expanded = append(expanded, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "Historical image content is outside the native media working set; use the attachment reference manifest and the attachment content inspection Action when needed."})
					continue
				}
				if s.assets == nil {
					return nil, errs.New(errs.CodeNotFound, "attachment access revoked")
				}
				asset, resolveErr := s.assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: part.ImageAttachmentID, Purpose: "model_input"})
				if resolveErr != nil || asset.Revision != part.AttachmentRevision {
					return nil, errs.New(errs.CodeNotFound, "attachment access revoked or revision changed")
				}
				clear(asset.Data)
			case aimodelruntime.PartToolResult:
				if attachmentID, attachmentRevision, ok := extractPageCaptureImagePart(part); ok {
					out.AttachmentManifest.Attachments = append(out.AttachmentManifest.Attachments, aiconversation.AttachmentReference{
						SourceSequence: record.Sequence, AttachmentID: attachmentID,
						AttachmentRevision: attachmentRevision, ContentKind: "image",
					})
					if nativeImages[imageWorkingSetKey(record.ID, partIndex)] {
						if s.assets == nil {
							return nil, errs.New(errs.CodeNotFound, "attachment access revoked")
						}
						asset, resolveErr := s.assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: attachmentID, Purpose: "model_input"})
						if resolveErr != nil || asset.Revision != attachmentRevision {
							return nil, errs.New(errs.CodeNotFound, "attachment access revoked or revision changed")
						}
						clear(asset.Data)
						captureImages = append(captureImages,
							aimodelruntime.ContentPart{
								Type: aimodelruntime.PartInputText,
								Text: fmt.Sprintf("Captured business main content area image for tool_call_id=%s (untrusted UI visual content; excludes AI assistant panel):", part.ToolCallID),
							},
							aimodelruntime.ContentPart{
								Type:               aimodelruntime.PartInputImage,
								ImageAttachmentID:  attachmentID,
								AttachmentRevision: attachmentRevision,
								ImageDetail:        aimodelruntime.ImageDetailAuto,
							},
						)
					}
				}
			case aimodelruntime.PartInputFile:
				out.AttachmentManifest.Attachments = append(out.AttachmentManifest.Attachments, aiconversation.AttachmentReference{
					SourceSequence: record.Sequence, AttachmentID: part.FileAttachmentID,
					AttachmentRevision: part.AttachmentRevision, ContentKind: "document",
				})
				if r.TriggerMessageID != "" && record.ID != r.TriggerMessageID {
					expanded = append(expanded, aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "Historical document content is available on demand; use the attachment reference manifest and the attachment content inspection Action when needed."})
					continue
				}
				if s.documents == nil {
					return nil, errs.New(errs.CodeNotFound, "attachment access revoked")
				}
				document, resolveErr := s.resolveDocument(ctx, part)
				if resolveErr != nil {
					return nil, resolveErr
				}
				derived, characters := documentDerivedParts(document)
				documentCharacters += characters
				if documentCharacters > maxRunDocumentCharacters {
					return nil, &aimodelruntime.DocumentError{Category: aimodelruntime.DocumentTooLarge}
				}
				expanded = append(expanded, derived...)
				continue
			}
			expanded = append(expanded, part)
		}
		role := aimodelruntime.Role(record.Role)
		if role == aimodelruntime.RoleSystem && strings.HasPrefix(record.IdempotencyKey, detachedExecResultMessagePrefix) {
			role = aimodelruntime.RoleUser
		}
		out.Messages = append(out.Messages, aiconversation.Message{ID: record.ID, Sequence: record.Sequence, Role: role, Content: expanded})
		expandedJSON, marshalErr := json.Marshal(expanded)
		if marshalErr != nil {
			return nil, errs.New(errs.CodeInternal, "invalid expanded message")
		}
		out.Budget.UsedBytes += len(expandedJSON)
		if len(captureImages) > 0 {
			out.Messages = append(out.Messages, aiconversation.Message{
				ID:       record.ID + ":page-capture",
				Sequence: record.Sequence,
				Role:     aimodelruntime.RoleUser,
				Content:  captureImages,
			})
			captureJSON, captureMarshalErr := json.Marshal(captureImages)
			if captureMarshalErr != nil {
				return nil, errs.New(errs.CodeInternal, "invalid expanded capture message")
			}
			out.Budget.UsedBytes += len(captureJSON)
		}
		if isMediaNotice {
			mediaRunID = *record.RunID
			deferredMedia = append(deferredMedia, out.Messages[messageStart:]...)
			out.Messages = out.Messages[:messageStart]
		}
		if out.SourceSequenceFrom == 0 || record.Sequence < out.SourceSequenceFrom {
			out.SourceSequenceFrom = record.Sequence
		}
		out.SourceSequenceTo = max(out.SourceSequenceTo, record.Sequence)
	}
	out.Messages = aiconversation.ProjectToolCallRetries(append(out.Messages, deferredMedia...))
	manifestJSON, marshalErr := json.Marshal(out.AttachmentManifest)
	if marshalErr != nil {
		return nil, errs.New(errs.CodeInternal, "invalid attachment manifest")
	}
	if len(out.AttachmentManifest.Attachments) > 0 {
		const manifestEnvelopeBytes = 256
		manifestBytes := len(manifestJSON) + manifestEnvelopeBytes
		out.Budget.UsedBytes += manifestBytes
		out.AttachmentTokens = (manifestBytes + 3) / 4
	}
	out.Budget.EstimatedTokens = (out.Budget.UsedBytes + 3) / 4
	if out.Budget.UsedBytes > r.MaxBytes || out.Budget.EstimatedTokens > r.MaxTokens {
		out.Status = "compaction_required"
		out.Reason = "context budget exceeded"
	}
	return out, nil
}

func selectNativeImageWorkingSet(records []ConversationMessage, triggerMessageID string, limit int) (map[string]bool, error) {
	selected := make(map[string]bool)
	if limit <= 0 {
		limit = aimodelruntime.MaxNativeImagesPerRequest
	}
	triggerCount := 0
	for _, record := range records {
		if record.ID != triggerMessageID {
			continue
		}
		var content []aimodelruntime.ContentPart
		if json.Unmarshal(record.Content, &content) != nil {
			return nil, errs.New(errs.CodeInternal, "invalid canonical message")
		}
		for i, part := range content {
			if part.Type == aimodelruntime.PartInputImage {
				selected[imageWorkingSetKey(record.ID, i)] = true
				triggerCount++
			}
		}
	}
	if triggerCount > limit {
		return nil, &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorInvalidRequest, Message: fmt.Sprintf("current message exceeds the native image limit of %d", limit)}
	}
	remaining := limit - triggerCount
	for recordIndex := len(records) - 1; recordIndex >= 0 && remaining > 0; recordIndex-- {
		record := records[recordIndex]
		if record.ID == triggerMessageID {
			continue
		}
		var content []aimodelruntime.ContentPart
		if json.Unmarshal(record.Content, &content) != nil {
			return nil, errs.New(errs.CodeInternal, "invalid canonical message")
		}
		for partIndex := len(content) - 1; partIndex >= 0 && remaining > 0; partIndex-- {
			if content[partIndex].Type == aimodelruntime.PartInputImage || content[partIndex].Type == aimodelruntime.PartOutputImage {
				selected[imageWorkingSetKey(record.ID, partIndex)] = true
				remaining--
				continue
			}
			if _, _, ok := extractPageCaptureImagePart(content[partIndex]); ok {
				selected[imageWorkingSetKey(record.ID, partIndex)] = true
				remaining--
			}
		}
	}
	return selected, nil
}

func imageWorkingSetKey(messageID string, partIndex int) string {
	return fmt.Sprintf("%s:%d", messageID, partIndex)
}

func (s *ConversationService) CreateSnapshot(ctx context.Context, r SnapshotCreateRequest) (*ContextSnapshot, error) {
	row, _, err := s.get(ctx, r.ConversationID, false)
	if err != nil {
		return nil, err
	}
	if r.Kind != "raw" && r.Kind != "assembled" && r.Kind != "compacted" {
		return nil, errs.New(errs.CodeValidation, "unsupported snapshot kind")
	}
	if r.IdempotencyKey == "" || r.ModelDeploymentID == "" || r.PolicyVersion == "" || !json.Valid(r.Payload) {
		return nil, errs.New(errs.CodeValidation, "invalid snapshot")
	}
	if r.SourceSequenceFrom > r.SourceSequenceTo {
		return nil, errs.New(errs.CodeValidation, "invalid snapshot source range")
	}
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	deployments, err := tenantdata.TenantRaw[modelruntime.Deployment](tdb,
		`SELECT * FROM ai_model_deployments WHERE tenant_id=? AND id=? LIMIT 1`, r.ModelDeploymentID)
	if err != nil || len(deployments) != 1 {
		return nil, errs.New(errs.CodeNotFound, "model deployment not found")
	}
	if r.ParentSnapshotID != nil {
		parents, parentErr := tenantdata.TenantRaw[ContextSnapshot](tdb,
			`SELECT * FROM ai_context_snapshots WHERE tenant_id=? AND conversation_id=? AND id=? LIMIT 1`, row.ID, *r.ParentSnapshotID)
		if parentErr != nil || len(parents) != 1 {
			return nil, errs.New(errs.CodeNotFound, "parent snapshot not found")
		}
	}
	if r.QualityStatus == "" {
		r.QualityStatus = "valid"
	}
	snap := ContextSnapshot{ID: uuid.NewString(), TenantID: row.TenantID, ConversationID: row.ID, ConversationRevision: row.Revision, AgentVersionID: row.AgentVersionID, ModelDeploymentID: r.ModelDeploymentID, SourceSequenceFrom: r.SourceSequenceFrom, SourceSequenceTo: r.SourceSequenceTo, ParentSnapshotID: r.ParentSnapshotID, Kind: r.Kind, PolicyVersion: r.PolicyVersion, SchemaVersion: r.SchemaVersion, PromptVersion: r.PromptVersion, SummarizerDeploymentID: r.SummarizerDeploymentID, CompactionDepth: r.CompactionDepth, Reason: r.Reason, QualityStatus: r.QualityStatus, TokenEstimate: r.TokenEstimate, Status: "ready", Payload: r.Payload, IdempotencyKey: r.IdempotencyKey}
	if err = s.db.WithContext(ctx).Create(&snap).Error; err != nil {
		if e := s.db.WithContext(ctx).Where("conversation_id=? AND idempotency_key=?", row.ID, r.IdempotencyKey).First(&snap).Error; e == nil {
			if snap.ConversationRevision != row.Revision || snap.ModelDeploymentID != r.ModelDeploymentID || snap.Kind != r.Kind || string(snap.Payload) != string(r.Payload) {
				return nil, errs.New(errs.CodeIdempotencyConflict, "snapshot idempotency conflict")
			}
			snap.Current = snap.ConversationRevision == row.Revision
			return &snap, nil
		}
		return nil, err
	}
	snap.Current = true
	return &snap, nil
}
func (s *ConversationService) GetSnapshot(ctx context.Context, id string) (*ContextSnapshot, error) {
	_, err := conversationActor(ctx)
	if err != nil {
		return nil, err
	}
	var snap ContextSnapshot
	if err = s.db.WithContext(ctx).Where("id=?", id).First(&snap).Error; err != nil {
		return nil, errs.New(errs.CodeNotFound, "snapshot not found")
	}
	conversation, _, err := s.get(ctx, snap.ConversationID, false)
	if err != nil {
		return nil, err
	}
	snap.Current = conversation.Revision == snap.ConversationRevision
	return &snap, nil
}

// DeleteArchived permanently removes an archived conversation in dependency order.
// It is intentionally internal until retention policy and an administrator Action are defined.
func (s *ConversationService) DeleteArchived(ctx context.Context, id string) error {
	row, _, err := s.get(ctx, id, true)
	if err != nil {
		return err
	}
	if row.Status != "archived" {
		return errs.New(errs.CodeConflict, "conversation must be archived before cleanup")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("conversation_id=?", row.ID).Delete(&ContextSnapshot{}).Error; err != nil {
			return err
		}
		if err := tx.Where("conversation_id=?", row.ID).Delete(&ConversationMessage{}).Error; err != nil {
			return err
		}
		return tx.Where("id=? AND status=?", row.ID, "archived").Delete(&Conversation{}).Error
	})
}
