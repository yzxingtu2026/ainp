package attachment

import (
	"context"
	"errors"
	"fmt"

	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"gorm.io/gorm"
)

type ResourceLinkRequest struct {
	AttachmentID string `json:"attachment_id"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	Field        string `json:"field"`
}

func (r ResourceLinkRequest) Validate() error {
	if r.AttachmentID == "" || r.ResourceType == "" || r.ResourceID == "" {
		return fmt.Errorf("attachment_id, resource_type and resource_id are required")
	}
	return nil
}

type ResourceLink struct {
	ID           string
	AttachmentID string
	ResourceType string
	ResourceID   string
	Field        string
}

// ResourceLinker binds business resources without exposing attachment persistence details.
// The supplied transaction is mandatory so the business row and link commit atomically.
type ResourceLinker interface {
	BindResource(context.Context, *gorm.DB, ResourceLinkRequest) (ResourceLink, error)
	UnbindResource(context.Context, *gorm.DB, ResourceLinkRequest) error
}

// ImageResourceLinker checks an owned, ready image and binds it inside the
// caller's transaction. Implementations must enforce uploader kind and policy.
type ImageResourceLinker interface {
	ResourceLinker
	ValidateOwnedImage(context.Context, *gorm.DB, string) error
}

// EnsureBoundImage is the default one-call path for image write actions.
// The caller must write its business row in the same transaction and return
// every error from the transaction callback so neither write survives alone.
func EnsureBoundImage(ctx context.Context, tx *gorm.DB, linker ImageResourceLinker, req ResourceLinkRequest) (ResourceLink, error) {
	if tx == nil || linker == nil {
		return ResourceLink{}, fmt.Errorf("attachment image binding requires a transaction and linker")
	}
	if err := req.Validate(); err != nil {
		return ResourceLink{}, err
	}
	if err := linker.ValidateOwnedImage(ctx, tx, req.AttachmentID); err != nil {
		return ResourceLink{}, err
	}
	link, err := linker.BindResource(ctx, tx, req)
	if err == nil {
		return link, nil
	}
	var appErr *errs.AppError
	if errors.As(err, &appErr) {
		switch appErr.Key() {
		case "attachment.policy_not_registered":
			return ResourceLink{}, errs.ValidationKey("attachment.binding_policy_required", "register an attachment access policy for this resource before binding")
		case "attachment.resource_forbidden":
			return ResourceLink{}, errs.ValidationKey("attachment.binding_denied", "check the resource ID and field, and confirm permission to bind this attachment")
		case "attachment.not_found":
			return ResourceLink{}, errs.ValidationKey("attachment.image_unavailable", "select a ready image attachment before writing")
		}
	}
	return ResourceLink{}, err
}

type ResourceLinkCleanupResult struct {
	Deleted int `json:"deleted"`
	Missing int `json:"missing"`
}

type ResourceLinkCleanupScope struct {
	ResourceType string   `json:"resource_type"`
	ResourceID   string   `json:"resource_id"`
	Fields       []string `json:"fields,omitempty"`
}

func (s ResourceLinkCleanupScope) Validate() error {
	if s.ResourceType == "" || s.ResourceID == "" {
		return fmt.Errorf("resource_type and resource_id are required")
	}
	for _, field := range s.Fields {
		if field == "" {
			return fmt.Errorf("cleanup fields must not be empty")
		}
	}
	return nil
}

// ResourceLinkCleaner removes every link in the supplied business-resource scopes.
// The transaction is mandatory. Fields empty means all fields for that resource.
// Missing counts scopes which matched no links; Deleted counts removed link rows.
// Callers must return any error from their transaction callback to roll back the batch.
type ResourceLinkCleaner interface {
	UnbindByResourceScopes(context.Context, *gorm.DB, []ResourceLinkCleanupScope) (ResourceLinkCleanupResult, error)
}

type resourceTransactionKey struct{}
type resourceLinkOperationKey struct{}

type ResourceLinkOperation string

const (
	ResourceLinkBind    ResourceLinkOperation = "bind"
	ResourceLinkUnbind  ResourceLinkOperation = "unbind"
	ResourceLinkCleanup ResourceLinkOperation = "cleanup"
)

// WithResourceTransaction lets a resource policy observe business rows written in
// the same transaction. Only ResourceLinker/Cleaner implementations should attach it.
func WithResourceTransaction(ctx context.Context, tx *gorm.DB) context.Context {
	if tx == nil {
		return ctx
	}
	return context.WithValue(ctx, resourceTransactionKey{}, tx)
}

// ResourceTransaction returns the controlled transaction or the provided fallback.
func ResourceTransaction(ctx context.Context, fallback *gorm.DB) *gorm.DB {
	if tx, ok := ctx.Value(resourceTransactionKey{}).(*gorm.DB); ok && tx != nil {
		return tx
	}
	return fallback
}

func WithResourceLinkOperation(ctx context.Context, operation ResourceLinkOperation) context.Context {
	return context.WithValue(ctx, resourceLinkOperationKey{}, operation)
}

func ResourceLinkOperationFromContext(ctx context.Context) ResourceLinkOperation {
	operation, _ := ctx.Value(resourceLinkOperationKey{}).(ResourceLinkOperation)
	return operation
}

// RetentionPolicy marks links that only protect a resource from deletion.
// They neither grant download access nor replace uploader/other link checks.
type RetentionPolicy interface {
	AccessPolicy
	RetentionOnly() bool
}
