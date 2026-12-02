package attachment

import (
	"context"
	"fmt"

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
