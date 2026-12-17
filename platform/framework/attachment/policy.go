package attachment

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// AccessPolicy decides whether a user may access attachments bound to a resource.
// Unregistered resource types are denied by default.
type AccessPolicy interface {
	ResourceType() string
	CanAccess(ctx context.Context, tenantID, userID, resourceID, field string) error
}

// BindingField describes a permitted field for AI tool guidance. Authorization
// remains in CanAccess; this metadata never grants access on its own.
type BindingField struct {
	ResourceType string `json:"resource_type"`
	Field        string `json:"field"`
	Meaning      string `json:"meaning"`
}

type BindingFieldProvider interface{ BindingFields() []BindingField }

// CleanupPolicy authorizes administrative, resource-scoped link cleanup.
// It is deliberately separate from ordinary attachment access and uploader ownership.
type CleanupPolicy interface {
	ResourceType() string
	CanCleanup(ctx context.Context, tenantID, operatorID, resourceID string, fields []string) error
}

// PolicyRegistry holds code-registered attachment access policies.
type PolicyRegistry struct {
	mu              sync.RWMutex
	policies        map[string]AccessPolicy
	cleanupPolicies map[string]CleanupPolicy
}

func NewPolicyRegistry() *PolicyRegistry {
	return &PolicyRegistry{policies: make(map[string]AccessPolicy), cleanupPolicies: make(map[string]CleanupPolicy)}
}

func (r *PolicyRegistry) RegisterCleanup(policy CleanupPolicy) error {
	if policy == nil || policy.ResourceType() == "" {
		return fmt.Errorf("attachment cleanup policy and resource_type required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.cleanupPolicies[policy.ResourceType()]; ok {
		return fmt.Errorf("duplicate attachment cleanup policy: %s", policy.ResourceType())
	}
	r.cleanupPolicies[policy.ResourceType()] = policy
	return nil
}

func (r *PolicyRegistry) AllowCleanup(ctx context.Context, resourceType, tenantID, operatorID, resourceID string, fields []string) error {
	r.mu.RLock()
	p, ok := r.cleanupPolicies[resourceType]
	r.mu.RUnlock()
	if !ok {
		return fmt.Errorf("attachment cleanup policy not registered: %s", resourceType)
	}
	return p.CanCleanup(ctx, tenantID, operatorID, resourceID, append([]string(nil), fields...))
}

func (r *PolicyRegistry) Register(policy AccessPolicy) error {
	if policy == nil {
		return fmt.Errorf("attachment access policy is nil")
	}
	rt := policy.ResourceType()
	if rt == "" {
		return fmt.Errorf("attachment access policy resource_type required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.policies[rt]; ok {
		return fmt.Errorf("duplicate attachment access policy: %s", rt)
	}
	r.policies[rt] = policy
	return nil
}

func (r *PolicyRegistry) Get(resourceType string) (AccessPolicy, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.policies[resourceType]
	return p, ok
}

// ResourceTypes lists registered resource type names for tool guidance; it
// never grants access on its own.
func (r *PolicyRegistry) ResourceTypes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	types := make([]string, 0, len(r.policies))
	for resourceType := range r.policies {
		types = append(types, resourceType)
	}
	sort.Strings(types)
	return types
}

func (r *PolicyRegistry) BindingFields() []BindingField {
	r.mu.RLock()
	defer r.mu.RUnlock()
	fields := []BindingField{}
	for resourceType, policy := range r.policies {
		provider, ok := policy.(BindingFieldProvider)
		if !ok {
			continue
		}
		for _, field := range provider.BindingFields() {
			if field.ResourceType == resourceType && field.Field != "" {
				fields = append(fields, field)
			}
		}
	}
	sort.Slice(fields, func(i, j int) bool {
		if fields[i].ResourceType == fields[j].ResourceType {
			return fields[i].Field < fields[j].Field
		}
		return fields[i].ResourceType < fields[j].ResourceType
	})
	return fields
}

func (r *PolicyRegistry) Allow(ctx context.Context, resourceType, tenantID, userID, resourceID, field string) error {
	p, ok := r.Get(resourceType)
	if !ok {
		return fmt.Errorf("attachment resource_type not registered: %s", resourceType)
	}
	return p.CanAccess(ctx, tenantID, userID, resourceID, field)
}

// FuncPolicy adapts a function into an AccessPolicy for demos and tests.
type FuncPolicy struct {
	Type   string
	Fn     func(ctx context.Context, tenantID, userID, resourceID, field string) error
	Fields []BindingField
}

func (p FuncPolicy) BindingFields() []BindingField { return append([]BindingField(nil), p.Fields...) }

type FuncCleanupPolicy struct {
	Type string
	Fn   func(ctx context.Context, tenantID, operatorID, resourceID string, fields []string) error
}

func (p FuncCleanupPolicy) ResourceType() string { return p.Type }

func (p FuncCleanupPolicy) CanCleanup(ctx context.Context, tenantID, operatorID, resourceID string, fields []string) error {
	if p.Fn == nil {
		return fmt.Errorf("attachment cleanup policy fn is nil")
	}
	return p.Fn(ctx, tenantID, operatorID, resourceID, fields)
}

func (p FuncPolicy) ResourceType() string { return p.Type }

func (p FuncPolicy) CanAccess(ctx context.Context, tenantID, userID, resourceID, field string) error {
	if p.Fn == nil {
		return fmt.Errorf("attachment access policy fn is nil")
	}
	return p.Fn(ctx, tenantID, userID, resourceID, field)
}

// DefaultVideoSizeBytes fits a single generated clip in the shared attachment player.
const DefaultVideoSizeBytes = 50 << 20

// UploadPolicy contains tenant-overridable upload constraints.

type UploadPolicy struct {
	MaxVideoSizeBytes int64
	MaxSizeBytes      int64
	AllowedMIME       []string
	AllowedExt        []string
	TempRetain        time.Duration
	TransferTTL       time.Duration
	MaxUploadsOnce    int
}

func DefaultUploadPolicy() UploadPolicy {
	return UploadPolicy{
		MaxVideoSizeBytes: DefaultVideoSizeBytes,
		MaxSizeBytes:      20 << 20, // 20 MiB
		AllowedMIME: []string{
			"image/png", "image/jpeg", "image/gif", "image/webp",
			"video/mp4", "video/webm", "video/quicktime",
			"audio/mpeg", "audio/wav", "audio/ogg", "audio/mp4", "audio/flac",
			"application/pdf", "text/plain", "text/markdown",
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			"application/vnd.openxmlformats-officedocument.presentationml.presentation",
			"application/zip", "application/octet-stream",
		},
		AllowedExt: []string{
			".png", ".jpg", ".jpeg", ".gif", ".webp",
			".mp4", ".webm", ".mov",
			".mp3", ".wav", ".ogg", ".m4a", ".flac",
			".pdf", ".txt", ".md", ".docx", ".xlsx", ".pptx", ".zip",
		},
		TempRetain:     24 * time.Hour,
		TransferTTL:    15 * time.Minute,
		MaxUploadsOnce: 10,
	}
}

// PolicyProvider resolves effective upload policy for a tenant.
type PolicyProvider interface {
	UploadPolicy(ctx context.Context, tenantID string) (UploadPolicy, error)
}

// StaticPolicyProvider always returns code defaults (Phase 1; #13 override later).
type StaticPolicyProvider struct {
	Policy UploadPolicy
}

func (p StaticPolicyProvider) UploadPolicy(context.Context, string) (UploadPolicy, error) {
	pol := p.Policy
	if pol.MaxSizeBytes <= 0 {
		pol = DefaultUploadPolicy()
	}
	return pol, nil
}
