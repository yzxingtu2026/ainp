package runners

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

type binding struct {
	TenantID string
	TokenID  string
}
type bindingKey struct{}

func (s *Service) authenticate(ctx context.Context, secret string) (context.Context, error) {
	invalid := errs.NewKey(errs.CodeUnauthorized, protocol.InvalidToken, "invalid credential")
	if len(secret) != 46 || secret[:3] != "sr_" {
		return nil, invalid
	}
	db, err := s.system(ctx)
	if err != nil {
		return nil, err
	}
	// Resolve tenant from the stored digest. Never authorize from a request's tenant_id.
	rows, err := tenant.SystemRaw[struct {
		TenantID  string
		TokenID   string
		RevokedAt *time.Time
	}](db, `
 SELECT t.tenant_id,t.id AS token_id,t.revoked_at FROM sandbox_runner_tokens t
 JOIN tenants ON tenants.id=t.tenant_id AND tenants.status=?
 WHERE t.token_hash=?`, status.ActivationEnabled, digest(secret))
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, invalid
	}
	row := rows[0]
	if row.RevokedAt != nil {
		return nil, errs.NewKey(errs.CodeUnauthorized, protocol.RevokedToken, "credential revoked")
	}
	prior := auth.MustFromContext(ctx)
	ac := auth.Context{Realm: auth.RealmTenant, TenantID: row.TenantID, PrincipalID: row.TokenID, Authenticated: true, Client: "sandbox-runner", RequestID: prior.RequestID, Language: prior.Language}
	return context.WithValue(auth.WithContext(ctx, &ac), bindingKey{}, binding{row.TenantID, row.TokenID}), nil
}

func (s *Service) withNode(ctx context.Context, h protocol.Handshake, fn func(*gorm.DB, binding, time.Time) error) error {
	b, ok := ctx.Value(bindingKey{}).(binding)
	if !ok || b.TenantID == "" {
		return errs.NewKey(errs.CodeUnauthorized, protocol.InvalidToken, "invalid credential")
	}
	if h.TenantID != "" && h.TenantID != b.TenantID {
		return errs.NewKey(errs.CodeForbidden, protocol.TenantMismatch, "tenant mismatch")
	}
	if h.ProtocolVersion != protocol.ProtocolVersion {
		return errs.NewKey(errs.CodeConflict, protocol.VersionMismatch, "upgrade your runner")
	}
	// This conditional write serializes declare/heartbeat with token revocation.
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		update := tx.Model(&Token{}).Where("id = ? AND revoked_at IS NULL", b.TokenID).Update("last_used_at", now)
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return errs.NewKey(errs.CodeUnauthorized, protocol.RevokedToken, "credential revoked")
		}
		return fn(tx, b, now)
	})
}

func unavailable() error {
	return errs.NewKey(errs.CodeForbidden, protocol.NodeUnavailable, "runner unavailable")
}

func (s *Service) Declare(ctx context.Context, req protocol.Declare) (protocol.Acknowledgement, error) {
	var id string
	err := s.withNode(ctx, req.Handshake, func(tx *gorm.DB, b binding, now time.Time) error {
		var node Runner
		err := tx.Where("token_id = ?", b.TokenID).First(&node).Error
		fresh := errors.Is(err, gorm.ErrRecordNotFound)
		if !fresh && err != nil {
			return err
		}
		if node.RevokedAt != nil {
			return unavailable()
		}
		node.TokenID = b.TokenID
		node.Name = req.Name
		node.Status = protocol.Online
		node.ProtocolVersion = req.ProtocolVersion
		node.Capacity = req.Capacity
		node.Labels = req.Labels
		node.LastHeartbeatAt = now
		if node.Labels == nil {
			node.Labels = []string{}
		}
		if fresh {
			node.ID = uuid.NewString()
			if err := tx.Create(&node).Error; err != nil {
				return err
			}
			recorder, ok := s.auditor.(audit.TransactionalRecorder)
			if !ok {
				return errors.New("runner registration requires transactional audit")
			}
			if err := recorder.WithDB(tx).Write(ctx, audit.Record{TenantID: b.TenantID, Realm: "tenant", ActorType: "runner", ActorID: b.TokenID, ActionID: "operations.runner_declare", Result: "success", Client: "sandbox-runner", ResourceType: "sandbox_runner", ResourceID: node.ID, RequestID: auth.MustFromContext(ctx).RequestID}); err != nil {
				return err
			}
		} else {
			r := tx.Model(&node).Where("revoked_at IS NULL").Select("name", "status", "protocol_version", "capacity", "labels", "last_heartbeat_at").Updates(&node)
			if r.Error != nil {
				return r.Error
			}
			if r.RowsAffected == 0 {
				return unavailable()
			}
		}
		id = node.ID
		return nil
	})
	return protocol.Acknowledgement{RunnerID: id, ProtocolVersion: protocol.ProtocolVersion}, err
}

func (s *Service) Heartbeat(ctx context.Context, req protocol.Heartbeat) (protocol.Acknowledgement, error) {
	err := s.withNode(ctx, req.Handshake, func(tx *gorm.DB, b binding, now time.Time) error {
		result := tx.Model(&Runner{}).Where("id = ? AND token_id = ? AND revoked_at IS NULL", req.RunnerID, b.TokenID).Updates(map[string]any{"status": protocol.Online, "last_heartbeat_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return unavailable()
		}
		return nil
	})
	return protocol.Acknowledgement{RunnerID: req.RunnerID, ProtocolVersion: protocol.ProtocolVersion}, err
}
