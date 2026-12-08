package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/authentication"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/platformresource"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

type Service struct {
	Resources platformresource.Services
	DB        *gorm.DB
}

// CreateWithImage keeps the order and its image link in one transaction.
func (s Service) CreateWithImage(ctx context.Context, req orderImageCreateRequest) (any, error) {
	id := uuid.NewString()
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		tdb, err := tenant.TenantDB(ctx, tx)
		if err != nil {
			return err
		}
		// The policy observes this row through the same transaction.
		if err := tenant.TenantExec(tdb, `INSERT INTO downstream_orders (tenant_id, id, created_at) VALUES (?, ?, ?)`, id, time.Now().UTC()); err != nil {
			return err
		}
		_, err = attachment.EnsureBoundImage(ctx, tx, s.Resources.AttachmentLinks, attachment.ResourceLinkRequest{AttachmentID: req.AttachmentID, ResourceType: "example.order", ResourceID: id, Field: "image"})
		return err
	})
	if err != nil {
		return nil, err
	}
	ac := auth.MustFromContext(ctx)
	ac.AuditResourceType, ac.AuditResourceID, ac.AuditSummary = "example.order", id, "order created; image bound"
	return orderImageCreateResponse{ID: id, AttachmentID: req.AttachmentID}, nil
}

func (Service) List(context.Context, json.RawMessage) (any, error) {
	return []string{}, nil
}

func (Service) BatchCreate(_ context.Context, request orderBatchCreateRequest) (any, error) {
	items := make([]orderCreateResponse, len(request.Items))
	for index, item := range request.Items {
		items[index] = orderCreateResponse{Reference: item.Reference}
	}
	return orderBatchCreateResponse{CreatedCount: len(items), Items: items}, nil
}

func (Service) Sync(context.Context, job.Envelope, json.RawMessage, job.Reporter) error {
	return nil
}

func (s Service) ReadAttachment(ctx context.Context, req attachmentResourceRequest) (any, error) {
	content, err := s.Resources.Attachments.Open(ctx, req.openRequest())
	if err != nil {
		return nil, err
	}
	defer content.Reader.Close()
	bytes, err := io.ReadAll(io.LimitReader(content.Reader, content.Metadata.Size+1))
	if err != nil || int64(len(bytes)) != content.Metadata.Size {
		return nil, fmt.Errorf("orders: read attachment: %w", platformresource.ErrUnavailable)
	}
	return attachmentResourceResponse{Attachment: content.Metadata, BytesRead: len(bytes)}, nil
}

func (s Service) AttachmentBindingExists(ctx context.Context, req attachmentResourceRequest) (any, error) {
	exists, err := s.Resources.Attachments.BindingExists(ctx, req.openRequest())
	if err != nil {
		return nil, err
	}
	return map[string]bool{"exists": exists}, nil
}

func (s Service) Principal(ctx context.Context, req principalResourceRequest) (any, error) {
	return s.Resources.Principals.Get(ctx, auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: req.PrincipalID})
}

func (s Service) InvalidatePrincipal(ctx context.Context, req principalInvalidationRequest) (any, error) {
	return s.Resources.Principals.Invalidate(ctx, platformresource.PrincipalInvalidation{
		Principal:        auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: req.PrincipalID},
		ExpectedRevision: req.ExpectedRevision, RequiredPermission: "orders:manage", Reason: req.Reason,
	})
}

func (s Service) ListAccountIdentities(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.Resources.AccountIdentities.List(ctx)
}

// BindVerifiedAccountIdentity is called only after the downstream OAuth
// adapter has verified credentials. Provider and subject must never be decoded
// directly from an account-authenticated client request.
func (s Service) BindVerifiedAccountIdentity(ctx context.Context, identity authentication.VerifiedIdentity) (*platformresource.AccountIdentity, error) {
	return s.Resources.AccountIdentities.Bind(ctx, platformresource.AccountIdentityBindRequest{
		Provider: identity.Provider, Subject: identity.Subject, NormalizedIdentifier: identity.NormalizedIdentifier,
	})
}

func (s Service) UnbindAccountIdentity(ctx context.Context, req platformresource.AccountIdentityUnbindRequest) (any, error) {
	if err := s.Resources.AccountIdentities.Unbind(ctx, req); err != nil {
		return nil, err
	}
	return map[string]bool{"unbound": true}, nil
}
