package runners

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

type Service struct {
	db      tenant.GuardedDatabase
	system  func(context.Context) (tenant.SystemDatabase, error)
	auditor audit.Recorder
	ttl     time.Duration
	jobs    JobOptions
}

func New(db *gorm.DB, auditor audit.Recorder, ttl time.Duration) (*Service, error) {
	if err := registerModels(); err != nil {
		return nil, err
	}
	system := func(ctx context.Context) (tenant.SystemDatabase, error) {
		return tenant.SystemDB(auth.WithContext(ctx, &auth.Context{Authenticated: true, Realm: auth.RealmPlatform, IsSystemOperator: true, PrincipalID: "system:runner-governance"}), db)
	}
	return &Service{db: tenant.GuardedDB(db), system: system, auditor: auditor, ttl: ttl}, nil
}

func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (s *Service) CreateToken(ctx context.Context, name string) (Token, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return Token{}, err
	}
	repo, err := tenant.NewTenantRepository[Token](db)
	if err != nil {
		return Token{}, err
	}
	row := Token{ID: uuid.NewString(), Name: name, CreatedBy: auth.MustFromContext(ctx).PrincipalID}
	err = repo.Create(&row)
	return row, err
}

// Issue exchanges an inert credential reservation for a secret exactly once.
// The creator collects it directly in the browser, outside tool history and replay caches.
func (s *Service) Issue(ctx context.Context, id string) (string, error) {
	ac := auth.MustFromContext(ctx)
	if ac.Client != "web" || ac.PrincipalID == "" || ac.AgentRunID != "" || ac.MCPClientID != "" || ac.ToolInvocationID != "" {
		return "", errs.New(errs.CodeForbidden, "web session required")
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return "", err
	}
	repo, err := tenant.NewTenantRepository[Token](db)
	if err != nil {
		return "", err
	}
	var b [32]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", err
	}
	secret := "sr_" + base64.RawURLEncoding.EncodeToString(b[:])
	r := repo.Where("id = ? AND created_by = ? AND token_hash IS NULL AND revoked_at IS NULL", id, ac.PrincipalID).Updates(map[string]any{"token_hash": digest(secret), "prefix": secret[:11]})
	if r.Error != nil {
		return "", r.Error
	}
	if r.RowsAffected == 0 {
		return "", errs.New(errs.CodeConflict, "credential unavailable")
	}
	return secret, nil
}

func (s *Service) Revoke(ctx context.Context, id string) error {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx tenant.TenantDatabase) error {
		tokens, err := tenant.NewTenantRepository[Token](tx)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		update := tokens.Where("id = ? AND revoked_at IS NULL", id).Updates(map[string]any{"revoked_at": now})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected == 0 {
			_, err = tokens.GetByID(id)
			return lookupError(err)
		}
		nodes, err := tenant.NewTenantRepository[Runner](tx)
		if err != nil {
			return err
		}
		return nodes.Where("token_id = ? AND revoked_at IS NULL", id).Updates(map[string]any{"revoked_at": now, "status": protocol.Offline}).Error
	})
}
func lookupError(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errs.New(errs.CodeNotFound, "resource not found")
	}
	return err
}

func (s *Service) ForceOffline(ctx context.Context, id string) error {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return err
	}
	nodes, err := tenant.NewTenantRepository[Runner](db)
	if err != nil {
		return err
	}
	result := nodes.Where("id = ? AND revoked_at IS NULL", id).Updates(map[string]any{"revoked_at": time.Now().UTC(), "status": protocol.Offline})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		_, err = nodes.GetByID(id)
		return lookupError(err)
	}
	return nil
}

func list[T any](ctx context.Context, db tenant.GuardedDatabase, page pagination.Request) (pagination.Result[T], error) {
	var result pagination.Result[T]
	scoped, err := db.Tenant(ctx)
	if err != nil {
		return result, err
	}
	repo, err := tenant.NewTenantRepository[T](scoped)
	if err != nil {
		return result, err
	}
	total, err := repo.Count()
	if err != nil {
		return result, err
	}
	page.Normalize()
	rows, err := repo.Order("created_at DESC, id").List(page.Offset(), page.PageSize)
	return pagination.NewResult(rows, total, page), err
}

func (s *Service) Tokens(ctx context.Context, page pagination.Request) (pagination.Result[Token], error) {
	rows, err := list[Token](ctx, s.db, page)
	for i, t := range rows.Items {
		rows.Items[i].CanCollect = t.TokenHash == nil && t.RevokedAt == nil && t.CreatedBy == auth.MustFromContext(ctx).PrincipalID
	}
	return rows, err
}

type NodePage struct {
	pagination.Result[Runner]
	HasCredentials  bool `json:"has_credentials"`
	HasOnline       bool `json:"has_online"`
	ProtocolVersion int  `json:"protocol_version"`
}

func (s *Service) Nodes(ctx context.Context, page pagination.Request) (NodePage, error) {
	rows, err := list[Runner](ctx, s.db, page)
	if err != nil {
		return NodePage{}, err
	}
	cutoff := time.Now().Add(-s.ttl)
	for i, r := range rows.Items {
		if r.RevokedAt != nil || !r.LastHeartbeatAt.After(cutoff) {
			rows.Items[i].Status = protocol.Offline
		}
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return NodePage{}, err
	}
	tokens, err := tenant.NewTenantRepository[Token](db)
	if err != nil {
		return NodePage{}, err
	}
	hasTokens, err := tokens.Exists("revoked_at IS NULL")
	if err != nil {
		return NodePage{}, err
	}
	nodes, err := tenant.NewTenantRepository[Runner](db)
	if err != nil {
		return NodePage{}, err
	}
	online, err := nodes.Exists("revoked_at IS NULL AND status = ? AND last_heartbeat_at > ?", protocol.Online, cutoff)
	return NodePage{rows, hasTokens, online, protocol.ProtocolVersion}, err
}

// OnlineRunners only reads the tenant established by the caller's authenticated context.
func (s *Service) OnlineRunners(ctx context.Context, tenantID string) ([]protocol.OnlineRunner, error) {
	if tenantID == "" || tenantID != auth.MustFromContext(ctx).TenantID {
		return nil, errs.NewKey(errs.CodeForbidden, protocol.TenantMismatch, "tenant mismatch")
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := tenant.NewTenantRepository[Runner](db)
	if err != nil {
		return nil, err
	}
	rows, err := nodes.Order("id").Find("revoked_at IS NULL AND status = ? AND last_heartbeat_at > ?", protocol.Online, time.Now().Add(-s.ttl))
	if err != nil {
		return nil, err
	}
	out := make([]protocol.OnlineRunner, 0, len(rows))
	for _, r := range rows {
		out = append(out, protocol.OnlineRunner{ID: r.ID, Name: r.Name, Capacity: r.Capacity, Labels: r.Labels})
	}
	return out, nil
}

func (s *Service) Sweep(ctx context.Context) error {
	db, err := s.system(ctx)
	if err != nil {
		return err
	}
	nodes, err := tenant.NewSystemRepository[Runner](db)
	if err != nil {
		return err
	}
	return nodes.Where("status = ? AND last_heartbeat_at <= ?", protocol.Online, time.Now().Add(-s.ttl)).Updates(map[string]any{"status": protocol.Offline}).Error
}
