package memory

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

type MemoryManagementService struct {
	db         tenantdata.GuardedDatabase
	governance *MemoryGovernanceService
	writer     outbox.Writer
}

func NewMemoryManagementService(db *gorm.DB, g *MemoryGovernanceService, w outbox.Writer) *MemoryManagementService {
	return &MemoryManagementService{db: tenantdata.GuardedDB(db), governance: g, writer: w}
}

type MemoryListRequest struct {
	pagination.Request
	Keyword     string               `json:"keyword" validate:"omitempty"`
	Status      aimemory.ItemStatus  `json:"status" validate:"omitempty"`
	Type        aimemory.ItemType    `json:"type" validate:"omitempty"`
	Sensitivity aimemory.Sensitivity `json:"sensitivity" validate:"omitempty"`
	ProjectID   string               `json:"project_id" validate:"omitempty,max=128"`
	AgentID     string               `json:"agent_id" validate:"omitempty"`
	DateFrom    string               `json:"date_from" validate:"omitempty"`
	DateTo      string               `json:"date_to" validate:"omitempty"`
}
type MemoryGetRequest struct {
	ID string `json:"id" validate:"required"`
}
type MemoryMutationRequest struct {
	ID       string `json:"id" validate:"required"`
	Revision uint64 `json:"revision" validate:"required"`
}
type MemoryCorrectRequest struct {
	ID            string                 `json:"id" validate:"required"`
	Revision      uint64                 `json:"revision" validate:"required"`
	Summary       string                 `json:"summary" validate:"required"`
	Content       string                 `json:"content" validate:"required"`
	LocalDate     string                 `json:"local_date" validate:"omitempty"`
	DatePrecision aimemory.DatePrecision `json:"date_precision" validate:"omitempty"`
	// Server-side provenance for the direct tool path; never client input.
	SourceMessageID      string `json:"-"`
	SourceRunID          string `json:"-"`
	SourceConversationID string `json:"-"`
	Citation             string `json:"-"`
}
type MemoryClearRequest struct {
	RevisionToken string `json:"revision_token" validate:"required"`
	Scope         string `json:"scope" validate:"required"`
	AgentID       string `json:"agent_id" validate:"omitempty"`
	ProjectID     string `json:"project_id" validate:"omitempty,max=128"`
	BeforeDate    string `json:"before_date" validate:"omitempty"`
}
type MemoryItemView struct {
	MemoryItem
	Evidence []MemoryEvidence `json:"evidence" title:"证据" nullable:"true"`
	Current  bool             `json:"is_current" title:"当前有效"`
	Stale    bool             `json:"stale" title:"已失效"`
}

type memoryProfileResult struct {
	Experiences    []DreamResult     `json:"experiences" title:"个人经验"`
	Profile        memoryProfileView `json:"profile" title:"记忆画像"`
	SourceItems    []memorySourceRef `json:"source_items" title:"来源记忆"`
	SourceRevision uint64            `json:"source_revision,omitempty" title:"来源修订号"`
	UpdatedAt      time.Time         `json:"updated_at,omitempty" title:"更新时间"`
}

type memoryProfileView struct {
	PreferredAddress string            `json:"preferred_address,omitempty" title:"偏好称呼"`
	Preferences      map[string]string `json:"preferences,omitempty" title:"偏好"`
	Facts            map[string]string `json:"facts,omitempty" title:"事实"`
}

type memoryDecisionResult struct {
	ID     string `json:"id" title:"记忆标识"`
	Status string `json:"status" title:"处理状态"`
}

type memoryClearResult struct {
	DeletedCount int64 `json:"deleted_count" title:"删除数量"`
}

type MemoryListResult struct {
	Items         []MemoryItemView `json:"items" title:"数据项"`
	Total         int64            `json:"total" title:"总数"`
	Page          int              `json:"page" title:"页码"`
	PageSize      int              `json:"page_size" title:"每页数量"`
	RevisionToken string           `json:"revision_token" title:"修订令牌"`
}

var erasableStatuses = []aimemory.ItemStatus{aimemory.StatusActive, aimemory.StatusObserving, aimemory.StatusExpired, aimemory.StatusSuperseded, aimemory.StatusRevoked}

func memoryRevisionToken(tx *gorm.DB, userID string) (string, error) {
	var rows []struct {
		ID       string
		Revision uint64
	}
	err := tx.Model(&MemoryItem{}).
		Select("id, revision").
		Where("user_id=? AND status IN ?", userID, erasableStatuses).
		Order("id").Find(&rows).Error
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, row := range rows {
		_, _ = fmt.Fprintf(h, "%s:%d\n", row.ID, row.Revision)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func memoryActor(ctx context.Context) (*auth.Context, error) {
	ac, ok := auth.FromContext(ctx)
	if !ok || ac == nil || ac.Realm != auth.RealmTenant || !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized")
	}
	return ac, nil
}

const runtimeItemPredicate = "status='active' AND (agent_id IS NULL OR agent_id=?) AND project_id IS NOT DISTINCT FROM ? AND sensitivity='normal' AND (expires_at IS NULL OR expires_at>now()) AND (valid_from IS NULL OR valid_from<=now()) AND (valid_to IS NULL OR valid_to>now())"

// Erasure follows the user-manageable status range, not the live-read gate.
const runtimeErasablePredicate = "status IN ? AND (agent_id IS NULL OR agent_id=?) AND project_id IS NOT DISTINCT FROM ? AND sensitivity='normal'"

// Correction targets live facts, including derived observations.
const runtimeCorrectablePredicate = "status IN ('active','observing') AND (agent_id IS NULL OR agent_id=?) AND project_id IS NOT DISTINCT FROM ? AND sensitivity='normal'"

type correctionAuthority struct{}

func (s *MemoryManagementService) actor(ctx context.Context) (*auth.Context, error) {
	ac, err := memoryActor(ctx)
	if err != nil {
		return nil, err
	}
	// Model-facing tool results must remain body-free. Direct bound slots
	// implement those reads; only verified user-command delegations (forget,
	// direct correction) may call back into these owner-management operations.
	if (ac.AgentRunID != "" || ac.ToolInvocationID != "") && ctx.Value(forgetAuthority{}) != true && ctx.Value(correctionAuthority{}) != true {
		return nil, aimemory.ErrUnauthorized
	}
	if ac.AgentRunID != "" {
		if t, ok := runtimecontext.FromContext(ctx); !ok || t.RunID != ac.AgentRunID {
			return nil, aimemory.ErrUnauthorized
		}
	}
	if t, ok := runtimecontext.FromContext(ctx); ok && t.RunID != "" {
		if _, err = checkRuntime(ctx, s.db.WithContext(ctx)); err != nil {
			return nil, err
		}
	}
	return ac, nil
}
func (s *MemoryManagementService) List(ctx context.Context, r MemoryListRequest) (any, error) {
	ac, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	var result MemoryListResult
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, ac.PrincipalID); err != nil {
			return err
		}
		var err error
		r.Normalize()
		// Erased tombstones stay in the database for audit but leave the list.
		q := tx.Where("user_id=? AND forgotten_at IS NULL", ac.PrincipalID)
		if t, ok := runtimecontext.FromContext(ctx); ok && t.RunID != "" {
			q = q.Where(runtimeItemPredicate, t.AgentID, t.MemoryProjectID)
		}
		if r.Keyword = strings.TrimSpace(r.Keyword); r.Keyword != "" {
			like := "%" + r.Keyword + "%"
			q = q.Where("(summary ILIKE ? OR content ILIKE ?)", like, like)
		}
		if r.Status != "" {
			q = q.Where("status=?", r.Status)
		}
		if r.Type != "" {
			q = q.Where("type=?", r.Type)
		}
		if r.Sensitivity != "" {
			q = q.Where("sensitivity=?", r.Sensitivity)
		}
		if r.ProjectID != "" {
			q = q.Where("project_id=?", r.ProjectID)
		}
		if r.AgentID != "" {
			q = q.Where("agent_id=?", r.AgentID)
		}
		if r.DateFrom != "" {
			q = q.Where("local_date>=?", r.DateFrom)
		}
		if r.DateTo != "" {
			q = q.Where("local_date<=?", r.DateTo)
		}
		var total int64
		if err = q.Model(&MemoryItem{}).Count(&total).Error; err != nil {
			return err
		}
		var rows []MemoryItem
		err = q.Order("COALESCE(local_date,DATE '0001-01-01') DESC,recorded_at DESC,id").Offset(r.Offset()).Limit(r.PageSize).Find(&rows).Error
		if err != nil {
			return err
		}
		views := make([]MemoryItemView, len(rows))
		now := time.Now().UTC()
		for i, row := range rows {
			views[i] = MemoryItemView{MemoryItem: row, Current: row.Status == aimemory.StatusActive && (row.ExpiresAt == nil || row.ExpiresAt.After(now)) && (row.ValidFrom == nil || !row.ValidFrom.After(now)) && (row.ValidTo == nil || row.ValidTo.After(now))}
		}
		token, err := memoryRevisionToken(tx, ac.PrincipalID)
		if err != nil {
			return err
		}
		page := pagination.NewResult(views, total, r.Request)
		result = MemoryListResult{Items: page.Items, Total: page.Total, Page: page.Page, PageSize: page.PageSize, RevisionToken: token}
		return nil
	})
	return result, err
}
func (s *MemoryManagementService) Get(ctx context.Context, r MemoryGetRequest) (any, error) {
	ac, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	var item MemoryItem
	q := s.db.WithContext(ctx).Where("id=? AND user_id=? AND forgotten_at IS NULL", r.ID, ac.PrincipalID)
	if t, ok := runtimecontext.FromContext(ctx); ok && t.RunID != "" {
		q = q.Where(runtimeErasablePredicate, erasableStatuses, t.AgentID, t.MemoryProjectID)
	}
	if err = q.First(&item).Error; err != nil {
		return nil, errs.New(errs.CodeNotFound, "memory not found")
	}
	var evidence []MemoryEvidence
	if err = s.db.WithContext(ctx).Where("item_id=? AND user_id=?", item.ID, ac.PrincipalID).Order("created_at,id").Find(&evidence).Error; err != nil {
		return nil, err
	}
	for i := range evidence {
		evidence[i].Citation = ""
	}
	return MemoryItemView{MemoryItem: item, Evidence: evidence, Current: item.Status == aimemory.StatusActive}, nil
}
func (s *MemoryManagementService) Profile(ctx context.Context, _ json.RawMessage) (any, error) {
	ac, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	query := aimemory.ManagedProfileSQL
	if t, ok := runtimecontext.FromContext(ctx); ok && t.RunID != "" {
		query = aimemory.ProfileSQL
	}
	rows, err := tenantdata.TenantRaw[MemoryCurrentProfile](tdb, query, ac.PrincipalID)
	if err != nil {
		return nil, err
	}
	var experiences []DreamResult
	if _, ok := runtimecontext.FromContext(ctx); !ok {
		experiences, err = readDreamResults(ctx, s.db.WithContext(ctx), ac.PrincipalID, nil)
		if err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return map[string]any{"experiences": experiences, "profile": map[string]any{}, "source_items": []any{}}, nil
	}
	row := rows[0]
	var profile any
	_ = json.Unmarshal(row.ProfileJSON, &profile)
	var refs any
	_ = json.Unmarshal(row.SourceItemsJSON, &refs)
	return map[string]any{"experiences": experiences, "profile": profile, "source_items": refs, "source_revision": row.SourceRevision, "updated_at": row.UpdatedAt}, nil
}
func (s *MemoryManagementService) Decision(ctx context.Context, r MemoryMutationRequest, action string) (any, error) {
	ac, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	var item MemoryItem
	q := s.db.WithContext(ctx).Where("id=? AND user_id=? AND forgotten_at IS NULL", r.ID, ac.PrincipalID)
	if t, ok := runtimecontext.FromContext(ctx); ok && t.RunID != "" {
		q = q.Where(runtimeErasablePredicate, erasableStatuses, t.AgentID, t.MemoryProjectID)
	}
	if err = q.First(&item).Error; err != nil {
		return nil, errs.New(errs.CodeNotFound, "memory not found")
	}
	key := strings.TrimSpace(ac.IdempotencyKey)
	if key == "" {
		return nil, errs.New(errs.CodeIdempotencyKeyRequired, "idempotency key required")
	}
	if err = s.governance.Decide(ctx, MemoryDecisionRequest{ItemID: item.ID, Revision: r.Revision, Action: action, IdempotencyKey: key}); err != nil {
		return nil, err
	}
	ac.SetAuditResource("ai_memory_item", item.ID)
	return map[string]any{"id": item.ID, "status": action}, nil
}
func (s *MemoryManagementService) Correct(ctx context.Context, r MemoryCorrectRequest) (any, error) {
	ac, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(ac.IdempotencyKey)
	if key == "" {
		return nil, errs.New(errs.CodeIdempotencyKeyRequired, "idempotency key required")
	}
	r.Summary = strings.TrimSpace(r.Summary)
	r.Content = strings.TrimSpace(r.Content)
	if UnsafeMemoryText(r.Summary+"\n"+r.Content) || r.ID == "" || r.Revision == 0 || r.Summary == "" || r.Content == "" || !aimemory.ValidDatePrecision(r.DatePrecision) {
		return nil, errs.New(errs.CodeValidation, "invalid correction")
	}
	var local *time.Time
	if r.LocalDate != "" {
		value, e := time.Parse("2006-01-02", r.LocalDate)
		if e != nil {
			return nil, errs.New(errs.CodeValidation, "invalid local date")
		}
		local = &value
	}
	now := time.Now().UTC()
	var created MemoryItem
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, ac.PrincipalID); err != nil {
			return err
		}
		var prior MemoryGovernanceDecision
		if res := tx.Where("idempotency_key=?", key).Find(&prior); res.Error != nil {
			return res.Error
		} else if res.RowsAffected == 1 {
			if prior.UserID != ac.PrincipalID || prior.Action != "supersede" || prior.RelatedItemID == nil || *prior.RelatedItemID != r.ID {
				return errs.New(errs.CodeConflict, "memory decision conflict")
			}
			return tx.Where("id=? AND user_id=?", prior.ItemID, ac.PrincipalID).First(&created).Error
		}
		var old MemoryItem
		query := tx.Where("id=? AND user_id=? AND revision=? AND status IN ('active','observing')", r.ID, ac.PrincipalID, r.Revision)
		if t, ok := runtimecontext.FromContext(ctx); ok && t.RunID != "" {
			if _, e := checkRuntime(ctx, tx); e != nil {
				return e
			}
			query = query.Where(runtimeCorrectablePredicate, t.AgentID, t.MemoryProjectID)
		}
		if e := query.First(&old).Error; e != nil {
			return errs.New(errs.CodeConflict, "memory revision conflict")
		}
		if old.ProjectID != nil || old.AgentID != nil {
			if _, err := (TrustedNamespaceAuthorizer{DB: tenantdata.GuardedDB(tx)}).Resolve(ctx, old.AgentID, old.ProjectID); err != nil {
				return err
			}
		}
		if res := tx.Model(&old).Where("revision=?", r.Revision).Updates(map[string]any{"status": aimemory.StatusSuperseded, "valid_to": now, "forgotten_at": now, "revision": gorm.Expr("revision+1")}); res.Error != nil || res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "memory revision conflict")
		}
		created = MemoryItem{ID: uuid.NewString(), UserID: ac.PrincipalID, AgentID: old.AgentID, ProjectID: old.ProjectID, MemoryClass: old.MemoryClass, AttributeKey: old.AttributeKey, PolicyJSON: old.PolicyJSON, Type: old.Type, Status: aimemory.StatusActive, Summary: r.Summary, Content: r.Content, Confidence: 1, Sensitivity: old.Sensitivity, Importance: old.Importance, Revision: 1, OccurredTimezone: old.OccurredTimezone, LocalDate: local, DatePrecision: r.DatePrecision, ObservedAt: now, RecordedAt: now, ValidFrom: &now, SupersedesItemID: &old.ID, ExplicitUserIntent: true, CreatedAt: now, UpdatedAt: now}
		if old.AttributeKey != "" && len([]rune(r.Content)) <= 512 {
			created.AttributeValue = r.Content
		}
		if e := tx.Create(&created).Error; e != nil {
			return e
		}
		hash := fmt.Sprintf("%x", sha256.Sum256([]byte(r.Summary+"\x00"+r.Content)))
		if e := tx.Create(&MemoryItemVersion{ID: uuid.NewString(), UserID: ac.PrincipalID, ItemID: created.ID, Revision: 1, Summary: r.Summary, Content: r.Content, ContentHash: hash, CreatedAt: now}).Error; e != nil {
			return e
		}
		evidence := MemoryEvidence{ID: uuid.NewString(), UserID: ac.PrincipalID, ItemID: created.ID, SourceKind: aimemory.SourceUserStatement, ActorUserID: &ac.PrincipalID, ContentHash: hash, SourceRevision: 1, Citation: r.Citation, CreatedAt: now}
		if r.SourceMessageID != "" {
			evidence.MessageID = &r.SourceMessageID
		}
		if r.SourceRunID != "" {
			evidence.RunID = &r.SourceRunID
		}
		if r.SourceConversationID != "" {
			evidence.ConversationID = &r.SourceConversationID
		}
		if e := tx.Create(&evidence).Error; e != nil {
			return e
		}
		if e := tx.Create(&MemoryRelation{ID: uuid.NewString(), UserID: ac.PrincipalID, FromItemID: created.ID, ToItemID: old.ID, Kind: "supersedes", CreatedAt: now}).Error; e != nil {
			return e
		}
		if e := tx.Create(&MemoryGovernanceDecision{ID: uuid.NewString(), UserID: ac.PrincipalID, ItemID: created.ID, ItemRevision: 1, Action: "supersede", Reason: "user_correction", RelatedItemID: &old.ID, IdempotencyKey: key, CreatedAt: now}).Error; e != nil {
			return e
		}
		if s.writer != nil {
			_, e := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_item", AggregateID: created.ID, AggregateVersion: 1, Payload: map[string]any{"item_id": created.ID, "user_id": ac.PrincipalID, "status": aimemory.StatusActive, "revision": 1, "action": "correct"}})
			return e
		}
		return nil
	})
	if err == nil {
		ac.SetAuditResource("ai_memory_item", created.ID)
	}
	return created, err
}
func (s *MemoryManagementService) Clear(ctx context.Context, r MemoryClearRequest) (any, error) {
	ac, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ac.IdempotencyKey) == "" {
		return nil, errs.New(errs.CodeIdempotencyKeyRequired, "idempotency key required")
	}
	if r.Scope == "before" {
		if _, err := time.Parse(time.DateOnly, r.BeforeDate); err != nil {
			return nil, errs.New(errs.CodeValidation, "invalid date")
		}
	}
	if !((r.Scope == "all") || (r.Scope == "project" && strings.TrimSpace(r.ProjectID) != "") || (r.Scope == "agent" && r.AgentID != "") || (r.Scope == "before" && r.BeforeDate != "")) {
		return nil, errs.New(errs.CodeValidation, "invalid clear scope")
	}
	var count int64
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockOwner(ctx, tx, ac.PrincipalID); err != nil {
			return err
		}
		currentToken, e := memoryRevisionToken(tx, ac.PrincipalID)
		if e != nil {
			return e
		}
		if strings.TrimSpace(r.RevisionToken) == "" || r.RevisionToken != currentToken {
			return errs.New(errs.CodeConflict, "memory revision conflict")
		}
		now := time.Now().UTC()
		q := tx.Model(&MemoryItem{}).Where("user_id=? AND status IN ?", ac.PrincipalID, erasableStatuses)
		if r.Scope == "project" {
			q = q.Where("project_id=?", r.ProjectID)
		} else if r.Scope == "agent" {
			q = q.Where("agent_id=?", r.AgentID)
		} else if r.Scope == "before" {
			q = q.Where("local_date<?", r.BeforeDate)
		}
		var ids []string
		if err := q.Session(&gorm.Session{}).Pluck("id", &ids).Error; err != nil {
			return err
		}
		res := q.Updates(map[string]any{"forgotten_at": now, "status": aimemory.StatusDeleted, "revision": gorm.Expr("revision+1"), "updated_at": now})
		if res.Error != nil {
			return res.Error
		}
		count = res.RowsAffected
		if err := eraseItems(ctx, tx, ac.PrincipalID, ids); err != nil {
			return err
		}
		if s.writer != nil {
			version := now.UnixNano()
			_, e := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: MemoryItemChangedEvent, AggregateType: "ai_memory_user", AggregateID: ac.PrincipalID, AggregateVersion: version, Payload: map[string]any{"user_id": ac.PrincipalID, "status": aimemory.StatusDeleted, "action": "clear", "count": count}})
			return e
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted_count": count}, nil
}
