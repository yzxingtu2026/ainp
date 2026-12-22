package aimemory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// Namespace identifies the owner of a memory directory. Tenant and user are
// mandatory; agent, project and organization are optional dimensions of the
// same namespace. A namespace never implies sharing with another namespace.
type Namespace struct {
	TenantID       string
	UserID         string
	AgentID        *string
	ProjectID      *string
	OrganizationID *string
}

func (n Namespace) Validate() error {
	if !validNamespaceID(n.TenantID) || !validNamespaceID(n.UserID) {
		return fmt.Errorf("%w: tenant and user are required", ErrInvalidMemory)
	}
	for _, value := range []*string{n.AgentID, n.ProjectID, n.OrganizationID} {
		if value != nil && !validNamespaceID(*value) {
			return fmt.Errorf("%w: namespace identifiers cannot be empty", ErrInvalidMemory)
		}
	}
	return nil
}

func validNamespaceID(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && strings.IndexByte(value, 0) < 0 && len(value) <= 128
}

// Key is stable and safe for use as a coordination key. It deliberately does
// not expose the key as a filesystem path.
func (n Namespace) Key() string {
	return strings.Join([]string{n.TenantID, n.UserID, optional(n.AgentID), optional(n.ProjectID), optional(n.OrganizationID)}, "\x00")
}

func optional(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ValidatePath accepts relative POSIX paths only. The backend uses this for
// both reads and writes so a caller cannot escape its virtual memory root.
func ValidatePath(value string) error {
	if value == "" || strings.TrimSpace(value) != value || strings.IndexByte(value, 0) >= 0 || strings.Contains(value, "\\") || strings.HasPrefix(value, "/") {
		return fmt.Errorf("%w: invalid memory path", ErrInvalidMemory)
	}
	clean := path.Clean(value)
	if clean == "." || clean != value || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("%w: memory path escapes namespace", ErrInvalidMemory)
	}
	if clean != "MEMORY.md" && !strings.HasSuffix(clean, ".md") {
		return fmt.Errorf("%w: memory topics must be markdown files", ErrInvalidMemory)
	}
	return nil
}

// ValidateTopicPath reserves MEMORY.md for the generated index.
func ValidateTopicPath(value string) error {
	if err := ValidatePath(value); err != nil {
		return err
	}
	if value == "MEMORY.md" {
		return fmt.Errorf("%w: memory index is a projection", ErrInvalidMemory)
	}
	return nil
}

type File struct {
	ItemID       string    `json:"-"`
	ItemRevision uint64    `json:"-"`
	Path         string    `json:"path"`
	Content      string    `json:"content"`
	Revision     uint64    `json:"revision"`
	ContentHash  string    `json:"content_hash"`
	Status       string    `json:"status,omitempty"`
	ModifiedAt   time.Time `json:"modified_at"`
	Index        bool      `json:"index"`
}

type Topic struct {
	Path        string    `json:"path"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Kind        string    `json:"kind"`
	Content     string    `json:"content"`
	Revision    uint64    `json:"revision"`
	ContentHash string    `json:"content_hash"`
	ModifiedAt  time.Time `json:"modified_at"`
}

type TopicWriteRequest struct {
	Path             string
	Name             string
	Description      string
	Kind             string
	Content          string
	ExpectedRevision uint64
	IdempotencyKey   string
}

func (r TopicWriteRequest) Validate() error {
	if err := ValidateTopicPath(r.Path); err != nil {
		return err
	}
	if strings.TrimSpace(r.Name) == "" || strings.TrimSpace(r.Content) == "" || strings.TrimSpace(r.IdempotencyKey) == "" {
		return fmt.Errorf("%w: topic name, content and idempotency key are required", ErrInvalidMemory)
	}
	return nil
}

type EditRequest struct {
	Path             string
	OldString        string
	NewString        string
	ReplaceAll       bool
	ExpectedRevision uint64
	IdempotencyKey   string
}

func (r EditRequest) Validate() error {
	if err := ValidateTopicPath(r.Path); err != nil {
		return err
	}
	if r.ExpectedRevision == 0 || r.OldString == "" || r.OldString == r.NewString || strings.TrimSpace(r.IdempotencyKey) == "" {
		return fmt.Errorf("%w: invalid topic edit", ErrInvalidMemory)
	}
	return nil
}

type Change struct {
	Path           string    `json:"path"`
	Operation      string    `json:"operation"`
	Revision       uint64    `json:"revision"`
	PreviousHash   string    `json:"previous_hash,omitempty"`
	ContentHash    string    `json:"content_hash"`
	Content        string    `json:"content"`
	IdempotencyKey string    `json:"idempotency_key,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type Lease struct {
	Key       string    `json:"key"`
	Owner     string    `json:"owner"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Cursor struct {
	Stream   string `json:"stream"`
	Position uint64 `json:"position"`
	Revision uint64 `json:"revision"`
}

var (
	ErrPathNotFound     = errors.New("memory path not found")
	ErrRevisionConflict = errors.New("memory revision conflict")
	ErrLeaseUnavailable = errors.New("memory lease unavailable")
	ErrUnauthorized     = errors.New("memory namespace unauthorized")
)

type Backend interface {
	Read(context.Context, Namespace, string) (File, error)
	List(context.Context, Namespace, string) ([]File, error)
	Write(context.Context, Namespace, TopicWriteRequest) (File, Change, error)
	Edit(context.Context, Namespace, EditRequest) (File, Change, error)
}

// NamespaceAuthorizer resolves the namespace from server-side identity and
// checks current agent/project grants on every operation. The requested
// dimensions are selectors, never proof of ownership.
type NamespaceAuthorizer interface {
	Resolve(context.Context, *string, *string) (Namespace, error)
	Authorize(context.Context, Namespace) error
}

// Coordinator is the durable cross-worker boundary for extraction and Dream.
// A lease release must compare the owner token; cursors may only advance.
type Coordinator interface {
	Acquire(context.Context, Namespace, string, string, time.Duration) (Lease, bool, error)
	Release(context.Context, Namespace, Lease) error
	LoadCursor(context.Context, Namespace, string) (Cursor, error)
	AdvanceCursor(context.Context, Namespace, Cursor, uint64) (Cursor, error)
}

// NativeCoordinationStore supplies the atomic operations required by Eino's
// AutoMemory and Dream. Implementations must persist them across workers.
type NativeCoordinationStore interface {
	AcquireLock(context.Context, Namespace, string, time.Duration) (func(context.Context) error, bool, error)
	Get(context.Context, Namespace, string) ([]byte, bool, error)
	Set(context.Context, Namespace, string, []byte, time.Duration) error
	GetAndDelete(context.Context, Namespace, string) ([]byte, bool, error)
	RecordSessionTouch(context.Context, Namespace, string, time.Time) error
	ListSessionsTouchedSince(context.Context, Namespace, time.Time) ([]string, error)
}

func ContentHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}
