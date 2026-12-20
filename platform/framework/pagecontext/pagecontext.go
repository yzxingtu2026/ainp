package pagecontext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const (
	SchemaVersion = "1.0"
	MaxBytes      = 8 << 10
)

var stableCode = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

type ResourceRef struct {
	ResourceType string `json:"resource_type" validate:"required,max=64"`
	ResourceID   string `json:"resource_id" validate:"required,max=128"`
	Revision     string `json:"revision,omitempty" validate:"max=64"`
}

type ToolHints struct {
	Capabilities []string `json:"capabilities,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Queries      []string `json:"queries,omitempty"`
}

type Envelope struct {
	SchemaVersion string         `json:"schema_version" validate:"required,max=16"`
	PageType      string         `json:"page_type" validate:"required,max=64"`
	RouteName     string         `json:"route_name" validate:"required,max=64"`
	Mode          string         `json:"mode" validate:"required,oneof=list detail create edit"`
	ResourceRefs  []ResourceRef  `json:"resource_refs,omitempty" validate:"max=8,dive"`
	UIState       map[string]any `json:"ui_state,omitempty"`
	Title         string         `json:"title,omitempty" validate:"max=128"`
	Summary       string         `json:"summary,omitempty" validate:"max=512"`
	ToolHints     ToolHints      `json:"tool_hints,omitempty"`
}

func (e Envelope) Validate() error {
	if e.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported page context schema")
	}
	if !stableCode.MatchString(e.PageType) || !stableCode.MatchString(e.RouteName) {
		return fmt.Errorf("invalid page context code")
	}
	if e.Mode != "list" && e.Mode != "detail" && e.Mode != "create" && e.Mode != "edit" {
		return fmt.Errorf("invalid page context mode")
	}
	if len(e.ResourceRefs) > 8 || len(e.Title) > 128 || len(e.Summary) > 512 {
		return fmt.Errorf("page context exceeds field budget")
	}
	for _, ref := range e.ResourceRefs {
		if !stableCode.MatchString(ref.ResourceType) || strings.TrimSpace(ref.ResourceID) == "" || len(ref.ResourceID) > 128 || len(ref.Revision) > 64 {
			return fmt.Errorf("invalid page context resource reference")
		}
	}
	if len(e.UIState) > 16 {
		return fmt.Errorf("page context ui state exceeds field budget")
	}
	for key, value := range e.UIState {
		if !stableCode.MatchString(key) || !validUIValue(value) {
			return fmt.Errorf("invalid page context ui state")
		}
	}
	if err := validateHints(e.ToolHints); err != nil {
		return err
	}
	body, err := json.Marshal(e)
	if err != nil || len(body) > MaxBytes {
		return fmt.Errorf("page context exceeds byte budget")
	}
	return nil
}

func validUIValue(value any) bool {
	switch v := value.(type) {
	case nil, bool, float64, float32, int, int32, int64:
		return true
	case string:
		return len(v) <= 256
	case []any:
		if len(v) > 8 {
			return false
		}
		for _, item := range v {
			if _, nested := item.([]any); nested || !validUIValue(item) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func validateHints(h ToolHints) error {
	if len(h.Capabilities) > 8 || len(h.Tags) > 8 || len(h.Queries) > 8 {
		return fmt.Errorf("page context tool hints exceed item budget")
	}
	for _, code := range append(append([]string{}, h.Capabilities...), h.Tags...) {
		if !stableCode.MatchString(code) {
			return fmt.Errorf("invalid page context tool hint")
		}
	}
	for _, query := range h.Queries {
		if strings.TrimSpace(query) == "" || len(query) > 128 {
			return fmt.Errorf("invalid page context query hint")
		}
	}
	return nil
}

type Snapshot struct {
	SchemaVersion string        `json:"schema_version"`
	PageType      string        `json:"page_type"`
	RouteName     string        `json:"route_name"`
	Mode          string        `json:"mode"`
	TrustedRefs   []ResourceRef `json:"trusted_refs,omitempty"`
	SafeSummary   string        `json:"safe_summary"`
	ToolHints     ToolHints     `json:"tool_hints,omitempty"`
	HelpRef       *HelpRef      `json:"help_ref,omitempty"`
	Warnings      []string      `json:"warnings,omitempty"`
}

type HelpRef struct {
	MenuID   string   `json:"menu_id"`
	UseCases []string `json:"use_cases"`
	Version  string   `json:"version"`
	Locale   string   `json:"locale,omitempty"`
}

type Resolver interface {
	Resolve(context.Context, Envelope) (Snapshot, error)
}

var ErrUnknownPageType = errors.New("unknown page context type")

type Registry struct {
	mu        sync.RWMutex
	resolvers map[string]Resolver
	aliases   map[string]string
	menus     *menuContext
}

func NewRegistry() *Registry {
	return &Registry{resolvers: map[string]Resolver{}, aliases: map[string]string{}}
}

func (r *Registry) Register(pageType string, resolver Resolver) error {
	if !stableCode.MatchString(pageType) || resolver == nil {
		return fmt.Errorf("invalid page context resolver")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.resolvers[pageType]; exists {
		return fmt.Errorf("page context resolver already registered: %s", pageType)
	}
	if _, exists := r.aliases[pageType]; exists {
		return fmt.Errorf("page context resolver conflicts with alias: %s", pageType)
	}
	r.resolvers[pageType] = resolver
	return nil
}

// RegisterAlias keeps a legacy page type resolvable without publishing it in
// PageTypes, which is the discovery manifest consumed by frontend contracts.
func (r *Registry) RegisterAlias(alias, target string) error {
	if !stableCode.MatchString(alias) || !stableCode.MatchString(target) || alias == target {
		return fmt.Errorf("invalid page context alias")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.resolvers[alias]; exists {
		return fmt.Errorf("page context alias conflicts with resolver: %s", alias)
	}
	if _, exists := r.aliases[alias]; exists {
		return fmt.Errorf("page context alias already registered: %s", alias)
	}
	if _, exists := r.resolvers[target]; !exists {
		return fmt.Errorf("page context alias target not registered: %s", target)
	}
	r.aliases[alias] = target
	return nil
}

func (r *Registry) Resolve(ctx context.Context, envelope Envelope) (Snapshot, error) {
	if err := envelope.Validate(); err != nil {
		return Snapshot{}, err
	}
	r.mu.RLock()
	pageType := envelope.PageType
	if target, ok := r.aliases[pageType]; ok {
		pageType = target
	}
	resolver := r.resolvers[pageType]
	r.mu.RUnlock()
	if resolver == nil {
		if r.menus == nil {
			return Snapshot{}, ErrUnknownPageType
		}
		resolver = r.menus
	}
	snapshot, err := resolver.Resolve(ctx, envelope)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot.SchemaVersion = SchemaVersion
	snapshot.PageType = pageType
	snapshot.RouteName = envelope.RouteName
	snapshot.Mode = envelope.Mode
	if r.menus != nil {
		r.menus.enrich(ctx, &snapshot, resolver != r.menus)
	}
	if err := validateSnapshot(snapshot); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

func validateSnapshot(snapshot Snapshot) error {
	if len(snapshot.TrustedRefs) > 8 || len(snapshot.SafeSummary) > 1024 || len(snapshot.Warnings) > 8 {
		return fmt.Errorf("resolved page context exceeds field budget")
	}
	for _, ref := range snapshot.TrustedRefs {
		if !stableCode.MatchString(ref.ResourceType) || strings.TrimSpace(ref.ResourceID) == "" || len(ref.ResourceID) > 128 || len(ref.Revision) > 64 {
			return fmt.Errorf("invalid resolved page context reference")
		}
	}
	if err := validateHints(snapshot.ToolHints); err != nil {
		return err
	}
	if err := validateHelpRef(snapshot.HelpRef); err != nil {
		return err
	}
	for _, warning := range snapshot.Warnings {
		if !stableCode.MatchString(warning) {
			return fmt.Errorf("invalid page context warning")
		}
	}
	body, err := json.Marshal(snapshot)
	if err != nil || len(body) > MaxBytes {
		return fmt.Errorf("resolved page context exceeds byte budget")
	}
	return nil
}

var (
	helpVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	helpMenuID  = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,127}$`)
	helpLocale  = regexp.MustCompile(`^[a-zA-Z0-9-]{1,16}$`)
)

func validateHelpRef(ref *HelpRef) error {
	if ref == nil {
		return nil
	}
	if !helpMenuID.MatchString(ref.MenuID) || !helpVersion.MatchString(ref.Version) || len(ref.Version) > 32 || ref.Locale != "" && !helpLocale.MatchString(ref.Locale) || len(ref.UseCases) == 0 || len(ref.UseCases) > 20 {
		return fmt.Errorf("invalid page context help reference")
	}
	seen := map[string]bool{}
	for _, useCase := range ref.UseCases {
		if strings.TrimSpace(useCase) == "" || len([]rune(useCase)) > 160 || seen[useCase] {
			return fmt.Errorf("invalid page context help use case")
		}
		seen[useCase] = true
	}
	return nil
}

func (r *Registry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.resolvers)
}

// PageTypes returns a stable manifest of registered server-side resolvers for
// frontend-provider contract checks. Resolver implementations remain private.
func (r *Registry) PageTypes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	pageTypes := make([]string, 0, len(r.resolvers))
	for pageType := range r.resolvers {
		pageTypes = append(pageTypes, pageType)
	}
	sort.Strings(pageTypes)
	return pageTypes
}

type snapshotKey struct{}

func WithSnapshot(ctx context.Context, snapshot *Snapshot) context.Context {
	return context.WithValue(ctx, snapshotKey{}, snapshot)
}

func FromContext(ctx context.Context) (*Snapshot, bool) {
	snapshot, ok := ctx.Value(snapshotKey{}).(*Snapshot)
	return snapshot, ok && snapshot != nil
}
