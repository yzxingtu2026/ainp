package tooling

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var toolCapabilityPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]*$`)

const (
	ToolCatalogChangedEvent     = "ai.tool_catalog.changed.v1"
	ToolInvocationFinishedEvent = "ai.tool_invocation.finished.v1"
	toolCatalogChangedEvent     = ToolCatalogChangedEvent
	toolInvocationFinishedEvent = ToolInvocationFinishedEvent
)
const toolScopeTTL = 30 * time.Minute
const toolHandleTTL = 10 * time.Minute
const conversationToolWorkingSetLimit = 32

type ToolActivationResult struct {
	Definition     aitool.Definition
	NewlyActivated bool
}

type referenceEvidence struct {
	ResolverID      string    `json:"resolver_id"`
	DiscoveryToolID string    `json:"discovery_tool_id"`
	Values          []string  `json:"values,omitempty"`
	Version         string    `json:"version"`
	InvocationID    string    `json:"invocation_id"`
	ReadAt          time.Time `json:"read_at"`
}

type ToolService struct {
	db                        tenantdata.GuardedDatabase
	registry                  *aitool.Registry
	signer                    *aitool.HandleSigner
	writer                    outbox.Writer
	embeddings                aimodelruntime.EmbeddingRuntime
	settings                  *setting.Provider
	catalogProjectionSync     bool
	onConfirmationPending     func(context.Context, *gorm.DB, *ToolConfirmation) error
	onConfirmationApprove     func(context.Context, *ToolConfirmation) error
	onBackgroundTaskRequested func(context.Context, ToolBackgroundTaskPending, *ToolConfirmation) (*aitool.Result, error)
	onConfirmationDecided     func(context.Context, *ToolConfirmation) error
}

func NewToolService(db *gorm.DB, r *aitool.Registry, signer *aitool.HandleSigner, w outbox.Writer) *ToolService {
	if err := registerToolTenantModels(); err != nil {
		panic(err)
	}
	return &ToolService{db: tenantdata.GuardedDB(db), registry: r, signer: signer, writer: w}
}

func (s *ToolService) Registry() *aitool.Registry { return s.registry }

func ModelToolName(id string) string { return modelToolName(id) }

// ActionCallToolID is the always-projected dispatcher that executes any catalog
// action by id, so models that only call tools present in the native tool list
// can still reach every action.
const ActionCallToolID = "meta:action.call"

// UnwrapActionCall reports whether callName is the dispatcher and, when its
// arguments are valid, returns the real target tool id and inner arguments.
// dispatched=true with an empty realID means the dispatcher input was invalid.
func UnwrapActionCall(callName string, args json.RawMessage) (realID string, innerArgs json.RawMessage, dispatched bool) {
	if callName != ActionCallToolID && callName != modelToolName(ActionCallToolID) {
		return "", nil, false
	}
	var input aitool.ActionCallInput
	if json.Unmarshal(args, &input) != nil || strings.TrimSpace(input.ToolID) == "" {
		return "", nil, true
	}
	return input.ToolID, input.Arguments, true
}
func (s *ToolService) SetEmbeddingRuntime(v aimodelruntime.EmbeddingRuntime) { s.embeddings = v }
func (s *ToolService) SetSettingProvider(v *setting.Provider)                { s.settings = v }
func (s *ToolService) SetCatalogProjectionSynchronous(enabled bool) {
	s.catalogProjectionSync = enabled
}
func (s *ToolService) SetConfirmationHooks(pending func(context.Context, *gorm.DB, *ToolConfirmation) error, decided func(context.Context, *ToolConfirmation) error) {
	s.onConfirmationPending, s.onConfirmationDecided = pending, decided
}
func (s *ToolService) SetConfirmationApproveHook(approve func(context.Context, *ToolConfirmation) error) {
	s.onConfirmationApprove = approve
}
func (s *ToolService) SetBackgroundTaskHook(hook func(context.Context, ToolBackgroundTaskPending, *ToolConfirmation) (*aitool.Result, error)) {
	s.onBackgroundTaskRequested = hook
}

func (s *ToolService) ProjectModelTools(ctx context.Context, scopeID string) (string, []aimodelruntime.ToolDefinition, error) {
	if err := s.registry.Refresh(ctx); err != nil {
		return "", nil, err
	}
	ac, err := toolActor(ctx)
	if err != nil {
		return "", nil, err
	}
	scope, err := s.scope(ctx, ac, scopeID)
	if err != nil {
		return "", nil, err
	}
	// Only always-on tools are projected natively; every other registered tool
	// stays callable by name through the governed fallback, with tool.search
	// as the on-demand usage manual.
	ids := decodeStrings(scope.AllowedToolsJSON)
	out := make([]aimodelruntime.ToolDefinition, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if canonical := s.registry.CanonicalID(id); canonical != id && contains(ids, canonical) {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		d, ok := s.registry.Get(id)
		if !ok || d.Status != "enabled" || !scopeAllows(scope, d) || !toolVisible(ac, d) {
			continue
		}
		d, ok, err = s.project(ctx, scope, d)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			continue
		}
		out = append(out, aimodelruntime.ToolDefinition{Name: modelToolName(d.ID), Description: d.DescriptionForLLM, Parameters: d.InputSchema})
	}
	return scope.ID, out, nil
}

type ToolSearchRequest struct {
	ScopeID    string        `json:"scope_id,omitempty"`
	Query      string        `json:"query" validate:"required,max=512"`
	Capability string        `json:"capability,omitempty"`
	Source     aitool.Source `json:"source,omitempty"`
	Limit      int           `json:"limit,omitempty"`
}
type ToolSearchResponse struct {
	ScopeID       string             `json:"scope_id"`
	Items         []aitool.Candidate `json:"items"`
	Degraded      bool               `json:"degraded"`
	DegradeReason string             `json:"degrade_reason,omitempty"`
}

// ModelToolSearchResponse adds activation facts only for the model-facing meta tool.
// Internal Search callers continue to receive candidates without changing Scope.
type ModelToolSearchResponse struct {
	ToolSearchResponse
	Tools                []aitool.Definition     `json:"tools,omitempty"`
	NewlyLoadedToolIDs   []string                `json:"newly_loaded_tool_ids,omitempty"`
	AlreadyLoadedToolIDs []string                `json:"already_loaded_tool_ids,omitempty"`
	ActivationFailures   []ToolActivationFailure `json:"activation_failures,omitempty"`
	Hint                 string                  `json:"hint,omitempty"`
}

type ToolActivationFailure struct {
	ToolID string `json:"tool_id"`
	Reason string `json:"reason"`
}
type ToolLoadRequest struct {
	ScopeID string   `json:"scope_id" validate:"required"`
	ToolIDs []string `json:"tool_ids" validate:"required,min=1,max=3"`
}
type ToolLoadResponse struct {
	ScopeID              string              `json:"scope_id"`
	Tools                []aitool.LoadedTool `json:"tools"`
	NewlyLoadedToolIDs   []string            `json:"newly_loaded_tool_ids"`
	AlreadyLoadedToolIDs []string            `json:"already_loaded_tool_ids"`
}

// ModelToolLoadResult is the model-visible activation response. Handles are
// intentionally omitted; only newly activated definitions need repeating.
type ModelToolLoadResult struct {
	ScopeID              string              `json:"scope_id"`
	Tools                []aitool.Definition `json:"tools"`
	NewlyLoadedToolIDs   []string            `json:"newly_loaded_tool_ids"`
	AlreadyLoadedToolIDs []string            `json:"already_loaded_tool_ids"`
}

func ModelVisibleLoadResult(loaded ToolLoadResponse) ModelToolLoadResult {
	newlyLoaded := make(map[string]bool, len(loaded.NewlyLoadedToolIDs))
	for _, id := range loaded.NewlyLoadedToolIDs {
		newlyLoaded[id] = true
	}
	definitions := make([]aitool.Definition, 0, len(loaded.NewlyLoadedToolIDs))
	for _, item := range loaded.Tools {
		if newlyLoaded[item.Definition.ID] {
			definitions = append(definitions, item.Definition)
		}
	}
	return ModelToolLoadResult{ScopeID: loaded.ScopeID, Tools: definitions,
		NewlyLoadedToolIDs: loaded.NewlyLoadedToolIDs, AlreadyLoadedToolIDs: loaded.AlreadyLoadedToolIDs}
}

type ToolExecuteRequest struct {
	Handle         string          `json:"handle" validate:"required"`
	ToolCallID     string          `json:"tool_call_id" validate:"required,max=128"`
	Arguments      json.RawMessage `json:"arguments" validate:"required"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
}
type ToolConfirmationRequest struct {
	ID string `json:"id" validate:"required"`
}
type ToolConfirmationListRequest struct {
	ScopeID string `json:"scope_id,omitempty"`
}

func (r ToolSearchRequest) Validate(context.Context) error {
	if strings.TrimSpace(r.Query) == "" || utf8.RuneCountInString(r.Query) > 512 {
		return fmt.Errorf("query must contain 1 to 512 characters")
	}
	if r.Source != "" {
		switch r.Source {
		case aitool.SourceMeta, aitool.SourceAction, aitool.SourceBuiltin, aitool.SourcePlugin, aitool.SourceHTTP, aitool.SourceMCP:
		default:
			return fmt.Errorf("unknown tool source")
		}
	}
	if r.Capability != "" && !toolCapabilityPattern.MatchString(r.Capability) {
		return fmt.Errorf("capability must be a stable capability code")
	}
	if r.Limit < 0 || r.Limit > 10 {
		return fmt.Errorf("limit must be between 1 and 10")
	}
	return nil
}
func (r ToolLoadRequest) Validate(context.Context) error {
	if len(r.ToolIDs) == 0 || len(r.ToolIDs) > 3 {
		return fmt.Errorf("tool load requires 1 to 3 IDs")
	}
	seen := map[string]bool{}
	for _, id := range r.ToolIDs {
		if id == "" {
			return fmt.Errorf("tool id is required")
		}
		if seen[id] {
			return fmt.Errorf("duplicate tool id")
		}
		seen[id] = true
	}
	return nil
}

func (s *ToolService) Search(ctx context.Context, r ToolSearchRequest) (any, error) {
	if err := r.Validate(ctx); err != nil {
		return nil, err
	}
	if err := s.registry.Refresh(ctx); err != nil {
		return nil, err
	}
	ac, err := toolActor(ctx)
	if err != nil {
		return nil, err
	}
	scope, err := s.scope(ctx, ac, r.ScopeID)
	if err != nil {
		return nil, err
	}
	definitions := s.registry.List()
	projected := make([]aitool.Definition, 0, len(definitions))
	visibleIDs := make(map[string]bool, len(definitions))
	for _, definition := range definitions {
		var visible bool
		definition, visible, err = s.project(ctx, scope, definition)
		if err != nil {
			return nil, err
		}
		if !visible {
			continue
		}
		projected = append(projected, definition)
		visibleIDs[definition.ID] = true
	}
	requestedLimit := r.Limit
	if requestedLimit <= 0 {
		requestedLimit = 5
	}
	searchRequest := r
	if _, ok := pagecontext.FromContext(ctx); ok {
		searchRequest.Limit = 10
	}
	items, err := aitool.Search(ctx, projected, searchRequest.Query, searchRequest.Capability, searchRequest.Source, searchRequest.Limit, func(d aitool.Definition) bool { return scopeAllows(scope, d) && toolVisible(ac, d) })
	if err != nil {
		return nil, err
	}
	items, degraded, degradeReason := s.mergeHybrid(ctx, ac, scope, searchRequest, items)
	items = slices.DeleteFunc(items, func(item aitool.Candidate) bool { return !visibleIDs[item.ID] })
	items = s.boostPageContextCandidates(ctx, items)
	if len(items) > requestedLimit {
		items = items[:requestedLimit]
	}
	return ToolSearchResponse{ScopeID: scope.ID, Items: items, Degraded: degraded, DegradeReason: degradeReason}, nil
}

// ModelSearch is the sole model-facing discovery path used by the legacy loop,
// the meta executor and Eino. Search and Load retain their internal contracts.
func (s *ToolService) ModelSearch(ctx context.Context, r ToolSearchRequest) (ModelToolSearchResponse, error) {
	if err := r.Validate(ctx); err != nil {
		return ModelToolSearchResponse{}, err
	}
	if strings.HasPrefix(r.Query, "select:") {
		return s.selectModelTools(ctx, r)
	}
	value, err := s.Search(ctx, r)
	if err != nil {
		return ModelToolSearchResponse{}, err
	}
	search := value.(ToolSearchResponse)
	result := ModelToolSearchResponse{ToolSearchResponse: search}
	for _, candidate := range search.Items[:min(3, len(search.Items))] {
		if err := result.activate(ctx, s, candidate.ID); err != nil {
			return ModelToolSearchResponse{}, err
		}
	}
	if len(search.Items) > 3 || len(result.ActivationFailures) > 0 {
		result.Hint = "Remaining candidates can be called directly by name; use tool.search with query select:<name1>,<name2> to fetch their usage (maximum 3)."
	}
	return result, nil
}

func (s *ToolService) selectModelTools(ctx context.Context, r ToolSearchRequest) (ModelToolSearchResponse, error) {
	if err := s.registry.Refresh(ctx); err != nil {
		return ModelToolSearchResponse{}, err
	}
	parts := strings.Split(strings.TrimPrefix(r.Query, "select:"), ",")
	if len(parts) == 0 || len(parts) > 3 {
		return ModelToolSearchResponse{}, errs.Validation("select requires 1 to 3 tool names")
	}
	ids := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		name := strings.TrimSpace(part)
		id := s.registry.ResolveModelToolID(name)
		if id == "" || seen[id] {
			return ModelToolSearchResponse{}, errs.Validation("unknown or duplicate tool name")
		}
		seen[id] = true
		ids = append(ids, id)
	}
	result := ModelToolSearchResponse{ToolSearchResponse: ToolSearchResponse{ScopeID: r.ScopeID, Items: []aitool.Candidate{}}}
	for _, id := range ids {
		if err := result.activate(ctx, s, id); err != nil {
			return ModelToolSearchResponse{}, err
		}
	}
	for _, id := range append(append([]string{}, result.NewlyLoadedToolIDs...), result.AlreadyLoadedToolIDs...) {
		if d, ok := s.registry.Get(id); ok {
			result.Items = append(result.Items, aitool.NewCandidate(d, 1))
		}
	}
	return result, nil
}

func (r *ModelToolSearchResponse) activate(ctx context.Context, s *ToolService, id string) error {
	value, err := s.Load(ctx, ToolLoadRequest{ScopeID: r.ScopeID, ToolIDs: []string{id}})
	if err != nil {
		var appErr *errs.AppError
		if !errors.As(err, &appErr) || (appErr.Code != errs.CodeValidation && appErr.Code != errs.CodeForbidden) {
			return err
		}
		reason := "tool is no longer available"
		if appErr.Code == errs.CodeValidation {
			reason = "scope or schema budget exceeded"
		}
		r.ActivationFailures = append(r.ActivationFailures, ToolActivationFailure{ToolID: id, Reason: reason})
		return nil
	}
	loaded := ModelVisibleLoadResult(value.(ToolLoadResponse))
	r.Tools = append(r.Tools, loaded.Tools...)
	r.NewlyLoadedToolIDs = append(r.NewlyLoadedToolIDs, loaded.NewlyLoadedToolIDs...)
	r.AlreadyLoadedToolIDs = append(r.AlreadyLoadedToolIDs, loaded.AlreadyLoadedToolIDs...)
	return nil
}

func (s *ToolService) boostPageContextCandidates(ctx context.Context, items []aitool.Candidate) []aitool.Candidate {
	snapshot, ok := pagecontext.FromContext(ctx)
	if !ok || len(items) == 0 {
		return items
	}
	capabilities := make(map[string]bool, len(snapshot.ToolHints.Capabilities))
	tags := make(map[string]bool, len(snapshot.ToolHints.Tags))
	for _, value := range snapshot.ToolHints.Capabilities {
		capabilities[value] = true
	}
	for _, value := range snapshot.ToolHints.Tags {
		tags[value] = true
	}
	for i := range items {
		definition, exists := s.registry.Get(items[i].ID)
		if !exists {
			continue
		}
		if capabilities[definition.Capability] {
			items[i].Score += 0.25
		}
		for _, tag := range definition.Tags {
			if tags[strings.ToLower(tag)] || tags[tag] {
				items[i].Score += 0.1
				break
			}
		}
		text := strings.ToLower(strings.Join(append([]string{definition.Name, definition.DescriptionForLLM}, definition.Tags...), " "))
		for _, query := range snapshot.ToolHints.Queries {
			for _, term := range aitool.LexicalTerms(query) {
				if strings.Contains(text, term) {
					items[i].Score += 0.02
					break
				}
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Score == items[j].Score {
			return items[i].ID < items[j].ID
		}
		return items[i].Score > items[j].Score
	})
	return items
}
func (s *ToolService) Load(ctx context.Context, r ToolLoadRequest) (any, error) {
	if err := r.Validate(ctx); err != nil {
		return nil, err
	}
	if err := s.registry.Refresh(ctx); err != nil {
		return nil, err
	}
	ac, err := toolActor(ctx)
	if err != nil {
		return nil, err
	}
	scope, err := s.scope(ctx, ac, r.ScopeID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	out := []aitool.LoadedTool{}
	newlyLoaded := []string{}
	alreadyLoaded := []string{}
	for _, id := range r.ToolIDs {
		activation, activateErr := s.activateIntoScope(ctx, ac, scope, id)
		if activateErr != nil {
			return nil, activateErr
		}
		d := activation.Definition
		if activation.NewlyActivated {
			newlyLoaded = append(newlyLoaded, id)
		} else {
			alreadyLoaded = append(alreadyLoaded, id)
		}
		if err := s.recordWorkingSetActivation(ctx, scope, d, now); err != nil {
			return nil, err
		}
		exp := now.Add(toolHandleTTL)
		if exp.After(scope.ExpiresAt) {
			exp = scope.ExpiresAt
		}
		token, err := s.signer.Sign(aitool.HandleClaims{TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, PrincipalKind: string(toolPrincipal(ac).Kind), ClientSurface: ac.ClientSurface, Audience: ac.Audience, Realm: string(auth.NormalizeRealm(ac.Realm)), SessionID: ac.SessionID, AuthVersion: ac.AuthVersion, ScopeID: scope.ID, ToolID: d.ID, RuntimeRef: d.RuntimeRef, SchemaHash: d.SchemaHash, ExpiresAt: exp.Unix()})
		if err != nil {
			return nil, err
		}
		out = append(out, aitool.LoadedTool{Definition: d, Handle: token, ExpiresAt: exp.Unix()})
	}
	return ToolLoadResponse{ScopeID: scope.ID, Tools: out, NewlyLoadedToolIDs: newlyLoaded, AlreadyLoadedToolIDs: alreadyLoaded}, nil
}

func (s *ToolService) ActivateIntoScope(ctx context.Context, scopeID, toolID string) (ToolActivationResult, error) {
	if err := s.registry.Refresh(ctx); err != nil {
		return ToolActivationResult{}, err
	}
	ac, err := toolActor(ctx)
	if err != nil {
		return ToolActivationResult{}, err
	}
	scope, err := s.scope(ctx, ac, scopeID)
	if err != nil {
		return ToolActivationResult{}, err
	}
	return s.activateIntoScope(ctx, ac, scope, toolID)
}

func (s *ToolService) activateIntoScope(ctx context.Context, ac *auth.Context, scope *ToolScope, toolID string) (ToolActivationResult, error) {
	d, ok := s.registry.Get(toolID)
	if !ok || d.Status != "enabled" || !scopeAllows(scope, d) || !toolVisible(ac, d) {
		return ToolActivationResult{}, errs.New(errs.CodeForbidden, "tool is not visible")
	}
	d, ok, err := s.project(ctx, scope, d)
	if err != nil {
		return ToolActivationResult{}, err
	}
	if !ok {
		return ToolActivationResult{}, errs.New(errs.CodeForbidden, "tool is not visible")
	}
	loaded := decodeStrings(scope.LoadedToolsJSON)
	if contains(loaded, toolID) {
		return ToolActivationResult{Definition: d}, nil
	}
	bytes := scope.SchemaBytes + len(d.InputSchema) + len(d.OutputSchema)
	loaded = append(loaded, toolID)
	if err := s.db.WithContext(ctx).Model(&ToolScope{}).Where("id=? AND principal_id=?", scope.ID, ac.PrincipalID).Updates(map[string]any{"loaded_tools_json": jsonBytes(loaded), "schema_bytes": bytes}).Error; err != nil {
		return ToolActivationResult{}, err
	}
	scope.LoadedToolsJSON = jsonBytes(loaded)
	scope.SchemaBytes = bytes
	return ToolActivationResult{Definition: d, NewlyActivated: true}, nil
}

func (s *ToolService) recordWorkingSetActivation(ctx context.Context, scope *ToolScope, d aitool.Definition, now time.Time) error {
	if scope.ConversationID == nil || *scope.ConversationID == "" {
		return nil
	}
	row := ConversationToolWorkingSet{ID: uuid.NewString(), TenantID: scope.TenantID, ConversationID: *scope.ConversationID, ToolID: d.ID, SchemaHash: d.SchemaHash, ActivatedAt: now}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "conversation_id"}, {Name: "tool_id"}},
			DoUpdates: clause.Assignments(map[string]any{"schema_hash": d.SchemaHash, "activated_at": now, "updated_at": now}),
		}).Create(&row).Error; err != nil {
			return err
		}
		var stale []ConversationToolWorkingSet
		if err := tx.Where("conversation_id=?", *scope.ConversationID).
			Order("COALESCE(last_used_at, activated_at) ASC, use_count ASC, tool_id ASC").
			Offset(conversationToolWorkingSetLimit).Find(&stale).Error; err != nil {
			return err
		}
		if len(stale) == 0 {
			return nil
		}
		ids := make([]string, 0, len(stale))
		for _, item := range stale {
			ids = append(ids, item.ID)
		}
		return tx.Where("conversation_id=? AND id IN ?", *scope.ConversationID, ids).Delete(&ConversationToolWorkingSet{}).Error
	})
}

type ToolCapabilitySummary struct {
	Capability string `json:"capability"`
	Tools      int    `json:"tools"`
}

// CapabilityCatalog summarizes the searchable catalog by capability domain for
// the runtime prompt; it never carries tool names or schemas.
func (s *ToolService) CapabilityCatalog(ctx context.Context, scopeID string) ([]ToolCapabilitySummary, error) {
	if err := s.registry.Refresh(ctx); err != nil {
		return nil, err
	}
	ac, err := toolActor(ctx)
	if err != nil {
		return nil, err
	}
	scope, err := s.scope(ctx, ac, scopeID)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, definition := range s.registry.List() {
		_, visible, err := s.project(ctx, scope, definition)
		if err != nil {
			return nil, err
		}
		if !visible || definition.Capability == "" {
			continue
		}
		counts[definition.Capability]++
	}
	out := make([]ToolCapabilitySummary, 0, len(counts))
	for capability, count := range counts {
		out = append(out, ToolCapabilitySummary{Capability: capability, Tools: count})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Capability < out[j].Capability })
	return out, nil
}

func (s *ToolService) WorkingSetCandidates(ctx context.Context, conversationID string, limit int) ([]ConversationToolWorkingSet, error) {
	if limit <= 0 {
		return nil, nil
	}
	var rows []ConversationToolWorkingSet
	err := s.db.WithContext(ctx).Where("conversation_id=?", conversationID).
		Order("last_used_at DESC NULLS LAST, use_count DESC, activated_at DESC, tool_id ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (s *ToolService) IsLoaded(ctx context.Context, scopeID, toolID string) (bool, error) {
	ac, err := toolActor(ctx)
	if err != nil {
		return false, err
	}
	scope, err := s.scope(ctx, ac, scopeID)
	if err != nil {
		return false, err
	}
	return contains(decodeStrings(scope.LoadedToolsJSON), toolID), nil
}

func (s *ToolService) IsProjected(ctx context.Context, scopeID, toolID string) (bool, error) {
	ac, err := toolActor(ctx)
	if err != nil {
		return false, err
	}
	scope, err := s.scope(ctx, ac, scopeID)
	if err != nil {
		return false, err
	}
	return contains(decodeStrings(scope.AllowedToolsJSON), toolID) || contains(decodeStrings(scope.LoadedToolsJSON), toolID), nil
}

func (s *ToolService) Execute(ctx context.Context, r ToolExecuteRequest) (any, error) {
	if err := s.registry.Refresh(ctx); err != nil {
		return nil, err
	}
	ac, err := toolActor(ctx)
	if err != nil {
		return nil, err
	}
	if len(r.Arguments) == 0 || !json.Valid(r.Arguments) || r.Arguments[0] != '{' {
		return nil, errs.Validation("tool arguments must be a JSON object")
	}
	tool, scope, err := s.resolveLoaded(ctx, ac, r.Handle)
	if err != nil {
		return nil, err
	}
	if err := validateToolArguments(tool.Definition.InputSchema, r.Arguments); err != nil {
		return nil, errs.Validation("invalid tool arguments")
	}
	if r.IdempotencyKey != "" {
		clone := *ac
		clone.IdempotencyKey = r.IdempotencyKey
		ctx = auth.WithContext(ctx, &clone)
		ac = &clone
	}
	return s.execute(ctx, ac, scope, tool, r.ToolCallID, r.Arguments, nil)
}

func (s *ToolService) Approve(ctx context.Context, r ToolConfirmationRequest) (any, error) {
	if err := s.registry.Refresh(ctx); err != nil {
		return nil, err
	}
	ac, err := toolActor(ctx)
	if err != nil {
		return nil, err
	}
	var c ToolConfirmation
	if err = s.db.WithContext(ctx).Where("id=? AND principal_id=?", r.ID, ac.PrincipalID).First(&c).Error; err != nil {
		return nil, err
	}
	if c.Status != ToolConfirmationPending || time.Now().UTC().After(c.ExpiresAt) {
		return nil, confirmationDecisionConflict(c.Status)
	}
	scope, err := s.scope(ctx, ac, c.ScopeID)
	if err != nil {
		return nil, err
	}
	d, ok := s.registry.Get(c.ToolID)
	if !ok || d.SchemaHash != c.SchemaHash || !scopeAllows(scope, d) || !toolVisible(ac, d) {
		return nil, errs.New(errs.CodeConflict, "tool contract changed")
	}
	d, ok, err = s.project(ctx, scope, d)
	if err != nil || !ok {
		return nil, errs.New(errs.CodeConflict, "tool authorization changed")
	}
	if s.onConfirmationApprove != nil {
		if err := s.onConfirmationApprove(ctx, &c); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claimConfirmation := tx.Model(&ToolConfirmation{}).Where("id=? AND principal_id=? AND status=? AND expires_at>?", c.ID, ac.PrincipalID, ToolConfirmationPending, now).Updates(map[string]any{"status": ToolConfirmationApproved, "decided_at": now})
		if claimConfirmation.Error != nil {
			return claimConfirmation.Error
		}
		if claimConfirmation.RowsAffected != 1 {
			return confirmationDecisionConflict("")
		}
		claimInvocation := tx.Model(&ToolInvocation{}).Where("id=? AND principal_id=? AND status=?", c.InvocationID, ac.PrincipalID, ToolInvocationWaitingConfirmation).Update("status", ToolInvocationRunning)
		if claimInvocation.Error != nil {
			return claimInvocation.Error
		}
		if claimInvocation.RowsAffected != 1 {
			return confirmationDecisionConflict("")
		}
		return nil
	}); err != nil {
		return nil, err
	}
	c.Status = ToolConfirmationApproved
	c.DecidedAt = &now
	loaded := aitool.LoadedTool{Definition: d}
	result, err := s.execute(ctx, ac, scope, loaded, c.ToolCallID, c.ArgumentsJSON, &c)
	if err != nil {
		return nil, err
	}
	if pendingResult, ok := result.(*aitool.Result); ok && pendingResult.Status == aitool.ResultStatusBackgroundTaskRequested {
		pending, valid := pendingResult.Data.(ToolBackgroundTaskPending)
		if !valid || s.onBackgroundTaskRequested == nil {
			return nil, fmt.Errorf("background task hook is unavailable")
		}
		result, err = s.onBackgroundTaskRequested(ctx, pending, &c)
		if err != nil {
			return nil, err
		}
	}
	if s.onConfirmationDecided != nil {
		var latest ToolConfirmation
		if s.db.WithContext(ctx).Where("id=?", c.ID).First(&latest).Error == nil {
			if err := s.onConfirmationDecided(ctx, &latest); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}
func (s *ToolService) Reject(ctx context.Context, r ToolConfirmationRequest) (any, error) {
	ac, err := toolActor(ctx)
	if err != nil {
		return nil, err
	}
	var c ToolConfirmation
	if err := s.db.WithContext(ctx).Where("id=? AND principal_id=?", r.ID, ac.PrincipalID).First(&c).Error; err != nil {
		return nil, err
	}
	if c.Status != ToolConfirmationPending {
		return nil, confirmationDecisionConflict(c.Status)
	}
	now := time.Now().UTC()
	var inv ToolInvocation
	if err := s.db.WithContext(ctx).Where("id=?", c.InvocationID).First(&inv).Error; err != nil {
		return nil, err
	}
	rejectedResult := &aitool.Result{CallID: c.ToolCallID, Status: "failed", Summary: ConfirmationResultSummary("confirmation_rejected"), ErrorCategory: "confirmation_rejected"}
	if err := s.finishConfirmedInvocation(ctx, &inv, &c, rejectedResult, ToolInvocationFailed, "confirmation_rejected", ToolConfirmationRejected, now); err != nil {
		return nil, err
	}
	c.Status = ToolConfirmationRejected
	c.DecidedAt = &now
	if s.onConfirmationDecided != nil {
		if err := s.onConfirmationDecided(ctx, &c); err != nil {
			return nil, err
		}
	}
	return map[string]any{"id": r.ID, "status": "rejected"}, nil
}

// ExpireConfirmation records an expired confirmation and its failed
// invocation. It is idempotent so a timeout worker can safely race a resume.
func (s *ToolService) ExpireConfirmation(ctx context.Context, confirmation *ToolConfirmation, decidedAt time.Time) error {
	if confirmation == nil || confirmation.Status != ToolConfirmationPending {
		return nil
	}
	var invocation ToolInvocation
	if err := s.db.WithContext(ctx).Where("id=? AND principal_id=?", confirmation.InvocationID, confirmation.PrincipalID).First(&invocation).Error; err != nil {
		return err
	}
	result := &aitool.Result{
		CallID:        confirmation.ToolCallID,
		Status:        aitool.ResultStatusFailed,
		Summary:       ConfirmationResultSummary("confirmation_expired"),
		ErrorCategory: "confirmation_expired",
	}
	if err := s.finishConfirmedInvocation(ctx, &invocation, confirmation, result, ToolInvocationFailed, result.ErrorCategory, ToolConfirmationExpired, decidedAt); err != nil {
		return err
	}
	confirmation.Status = ToolConfirmationExpired
	confirmation.DecidedAt = &decidedAt
	return nil
}

func confirmationDecisionConflict(_ string) error {
	return errs.New(errs.CodeConflict, "confirmation has already been handled")
}
func (s *ToolService) ListConfirmations(ctx context.Context, r ToolConfirmationListRequest) (any, error) {
	ac, err := toolActor(ctx)
	if err != nil {
		return nil, err
	}
	q := s.db.WithContext(ctx).Where("principal_id=? AND status=? AND expires_at>?", ac.PrincipalID, ToolConfirmationPending, time.Now().UTC())
	if r.ScopeID != "" {
		q = q.Where("scope_id=?", r.ScopeID)
	}
	var rows []ToolConfirmation
	if err = q.Order("created_at desc").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *ToolService) permissionMode(ctx context.Context, scope *ToolScope) (aitool.PermissionMode, error) {
	if scope.AgentRunID == nil || *scope.AgentRunID == "" {
		return aitool.PermissionAsk, nil
	}
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return "", err
	}
	rows, err := tenantdata.TenantRaw[struct{ ToolPermissionMode aitool.PermissionMode }](tdb,
		`SELECT tool_permission_mode FROM ai_agent_runs WHERE tenant_id=? AND id=? AND user_id=?`, *scope.AgentRunID, scope.PrincipalID)
	if err != nil {
		return "", err
	}
	if len(rows) != 1 || !rows[0].ToolPermissionMode.Valid() {
		return "", errs.New(errs.CodeForbidden, "run tool permission unavailable")
	}
	return rows[0].ToolPermissionMode, nil
}

func (s *ToolService) execute(ctx context.Context, ac *auth.Context, scope *ToolScope, loaded aitool.LoadedTool, callID string, args json.RawMessage, approved *ToolConfirmation) (any, error) {
	d := loaded.Definition
	if failure, err := s.validateDynamicReferences(ctx, scope, d, args); err != nil {
		return nil, err
	} else if failure != nil {
		failure.CallID = callID
		if approved != nil {
			var inv ToolInvocation
			if err := s.db.WithContext(ctx).Where("id=? AND principal_id=? AND status=?", approved.InvocationID, ac.PrincipalID, ToolInvocationRunning).First(&inv).Error; err != nil {
				return nil, err
			}
			if err := s.finishApprovedExecution(ctx, &inv, approved, failure, "failed", failure.ErrorCategory); err != nil {
				return nil, err
			}
		}
		return failure, nil
	}
	if d.Risk == aitool.RiskCritical {
		return nil, errs.New(errs.CodeForbidden, "critical tool execution is disabled")
	}
	now := time.Now().UTC()
	var inv ToolInvocation
	var needs bool
	if approved == nil {
		mode, err := s.permissionMode(ctx, scope)
		if err != nil {
			return nil, err
		}
		inv = ToolInvocation{
			ID: uuid.NewString(), TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, ScopeID: scope.ID,
			AgentRunID: scope.AgentRunID, ToolCallID: callID, ToolID: d.ID, Source: string(d.Source), TargetAction: d.RuntimeRef,
			ToolPermissionMode: mode, Risk: string(d.Risk), SideEffect: string(d.SideEffect),
			Status: ToolInvocationRunning, StartedAt: now, RequestID: ac.RequestID, TraceID: ac.TraceID,
		}
		needs, inv.AutoApproved = mode.Confirmation(d)
	}
	if needs {
		hash := hashJSON(args)
		summary := redactArguments(args)
		c := ToolConfirmation{ID: uuid.NewString(), TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, ScopeID: scope.ID, InvocationID: inv.ID, ToolCallID: callID, ToolID: d.ID, SchemaHash: d.SchemaHash, ArgumentsHash: hash, ArgumentsJSON: append(json.RawMessage(nil), args...), ArgumentsSummaryJSON: summary, Risk: string(d.Risk), SideEffect: string(d.SideEffect), Status: ToolConfirmationPending, ExpiresAt: now.Add(10 * time.Minute)}
		inv.Status = ToolInvocationWaitingConfirmation
		inv.ConfirmationID = &c.ID
		presentation, err := s.registry.PrepareConfirmation(ctx, d, args)
		if err != nil {
			return nil, err
		}
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			c.PresentationJSON = jsonBytes(confirmationSnapshot{presentation, presentation.ImpactHash})
			c.PresentationVersion = aitool.ConfirmationPresentationVersion
			c.Presentation = &presentation
			if err := tx.Create(&inv).Error; err != nil {
				return err
			}
			if err := tx.Create(&c).Error; err != nil {
				return err
			}
			if s.onConfirmationPending != nil {
				return s.onConfirmationPending(ctx, tx, &c)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		return &aitool.Result{CallID: callID, Status: "confirmation_required", Summary: "user confirmation is required", Data: c}, nil
	}
	if approved != nil {
		if err := s.db.WithContext(ctx).Where("id=? AND principal_id=? AND status=?", approved.InvocationID, ac.PrincipalID, ToolInvocationRunning).First(&inv).Error; err != nil {
			return nil, err
		}
	} else if err := s.db.WithContext(ctx).Create(&inv).Error; err != nil {
		return nil, err
	}
	if metadata, isSlot := s.registry.SlotMetadata(d.ID); isSlot && metadata.MaxCallsPerRun > 0 && scope.AgentRunID != nil && !(ac.WorkflowNodeRunID != "" && metadata.WorkflowInput != "") {
		var calls int64
		if err := s.db.WithContext(ctx).Model(&ToolInvocation{}).Where("agent_run_id=? AND tool_id=?", *scope.AgentRunID, d.ID).Count(&calls).Error; err != nil {
			if approved != nil {
				result := &aitool.Result{CallID: callID, Status: "failed", Summary: "tool execution failed", ErrorCategory: "execution_failed"}
				if finishErr := s.finishApprovedExecution(ctx, &inv, approved, result, "failed", result.ErrorCategory); finishErr != nil {
					return nil, errors.Join(err, finishErr)
				}
				return result, nil
			} else {
				_ = s.finishInvocation(ctx, &inv, nil, "failed", "budget_check_failed", err)
			}
			return nil, err
		}
		if calls > int64(metadata.MaxCallsPerRun) {
			result := &aitool.Result{CallID: callID, Status: "failed", Summary: metadata.BudgetCategory + " budget exhausted", ErrorCategory: metadata.BudgetCategory + "_budget_exhausted"}
			if err := s.finishExecution(ctx, &inv, approved, result, "failed", result.ErrorCategory); err != nil {
				return nil, err
			}
			return result, nil
		}
	}
	executor, ok := s.registry.ExecutorFor(d)
	if !ok {
		result := &aitool.Result{CallID: callID, Status: "failed", Summary: "tool execution failed", ErrorCategory: "execution_failed"}
		if err := s.finishExecution(ctx, &inv, approved, result, "failed", result.ErrorCategory); err != nil {
			return nil, err
		}
		return result, nil
	}
	loaded.Handle = ""
	executionCtx := ctx
	if current, ok := auth.FromContext(ctx); ok && current != nil {
		invocationContext := *current
		invocationContext.ToolInvocationID = inv.ID
		// The approval path enters from a user request without run scope; the
		// trusted ToolScope carries the run binding for executors and dispatch.
		if scope.AgentRunID != nil {
			invocationContext.AgentRunID = *scope.AgentRunID
		}
		if approved != nil {
			invocationContext.IdempotencyKey = "tool-invocation:" + inv.ID
		}
		executionCtx = auth.WithContext(ctx, &invocationContext)
	}
	if approved != nil && approved.Presentation != nil && approved.Presentation.ImpactHash != "" {
		executionCtx = aitool.WithApprovedImpact(executionCtx, d.ID, approved.Presentation.ImpactHash, approved.ExpiresAt)
	}
	result, execErr := executor.Execute(aitool.WithScopeID(executionCtx, scope.ID), loaded, args)
	if execErr != nil {
		var recoverable bool
		result, recoverable = executorFailure(callID, execErr)
		if approved == nil && !recoverable {
			if finishErr := s.finishInvocation(ctx, &inv, result, "failed", result.ErrorCategory, execErr); finishErr != nil {
				return nil, errors.Join(execErr, finishErr)
			}
			return nil, execErr
		}
	}
	if execErr == nil && result != nil && result.Status == aitool.ResultStatusBackgroundTaskRequested {
		request, ok := result.Data.(aitool.BackgroundTaskRequest)
		mode := request.Mode
		if mode == "" {
			mode = d.AsyncMode
		}
		if !ok || d.AsyncMode == aitool.AsyncNone || (mode != aitool.AsyncWait && mode != aitool.AsyncDetached) || scope.AgentRunID == nil || request.TaskType == "" || !json.Valid(request.Payload) || request.TimeoutSeconds < 1 || request.TimeoutSeconds > 86400 {
			failed := &aitool.Result{CallID: callID, Status: aitool.ResultStatusFailed, Summary: "invalid background task request", ErrorCategory: "execution_failed"}
			if err := s.finishExecution(ctx, &inv, approved, failed, "failed", failed.ErrorCategory); err != nil {
				return nil, err
			}
			return failed, nil
		}
		return &aitool.Result{CallID: callID, Status: aitool.ResultStatusBackgroundTaskRequested, Summary: "background task requested", Data: ToolBackgroundTaskPending{InvocationID: inv.ID, ToolID: d.ID, ToolCallID: callID, Request: request, Mode: mode}}, nil
	}
	if execErr == nil && result != nil && result.Status == aitool.ResultStatusClientFulfillmentRequired {
		metadata, isSlot := s.registry.SlotMetadata(d.ID)
		fulfillment, validFulfillment := result.Data.(aitool.ClientFulfillmentRequest)
		if !isSlot || !metadata.ClientFulfillment || approved != nil || scope.AgentRunID == nil || strings.TrimSpace(fulfillment.Kind) == "" {
			failed := &aitool.Result{CallID: callID, Status: aitool.ResultStatusFailed, Summary: "tool execution failed", ErrorCategory: "execution_failed"}
			if err := s.finishExecution(ctx, &inv, approved, failed, "failed", failed.ErrorCategory); err != nil {
				return nil, err
			}
			return failed, nil
		}
		if !validFulfillment {
			failed := &aitool.Result{CallID: callID, Status: aitool.ResultStatusFailed, Summary: "tool execution failed", ErrorCategory: "execution_failed"}
			if err := s.finishExecution(ctx, &inv, approved, failed, "failed", failed.ErrorCategory); err != nil {
				return nil, err
			}
			return failed, nil
		}
		timeoutSeconds := metadata.FulfillmentTimeoutSecond
		if timeoutSeconds <= 0 {
			timeoutSeconds = 30
		}
		return &aitool.Result{
			CallID:  callID,
			Status:  aitool.ResultStatusClientFulfillmentRequired,
			Summary: result.Summary,
			Data: ToolClientFulfillmentPending{
				InvocationID:   inv.ID,
				ScopeID:        scope.ID,
				ToolID:         d.ID,
				ToolCallID:     callID,
				Kind:           fulfillment.Kind,
				Parameters:     fulfillment.Parameters,
				TimeoutSeconds: timeoutSeconds,
			},
		}, nil
	}
	result.CallID = callID
	if execErr == nil && result.Status != aitool.ResultStatusFailed {
		if err := s.recordReferenceEvidence(executionCtx, scope, d, args, inv.ID); err != nil {
			return nil, err
		}
	}
	budget, err := s.resultBudget(ctx, inv.TenantID)
	if err != nil {
		return nil, err
	}
	aitool.SanitizeResult(result, budget)
	invocationStatus, category := "completed", ""
	if result.Status == aitool.ResultStatusFailed {
		invocationStatus, category = "failed", result.ErrorCategory
		if metadata, isSlot := s.registry.SlotMetadata(d.ID); isSlot && !slices.Contains(metadata.FailureCategories, category) {
			category = "execution_failed"
			result.ErrorCategory = category
		}
	}
	if err := s.finishExecution(ctx, &inv, approved, result, invocationStatus, category); err != nil {
		return nil, err
	}
	return result, nil
}

func executorFailure(callID string, err error) (*aitool.Result, bool) {
	category := "execution_failed"
	summary := "tool execution failed"
	recoverable := false
	var details *errs.SafeDetails
	var appErr *errs.AppError
	if errors.As(err, &appErr) {
		switch appErr.Code {
		case errs.CodeValidation, errs.CodeIdempotencyKeyRequired:
			category, recoverable = "invalid_arguments", true
		case errs.CodeNotFound:
			category, recoverable = "resource_not_found", true
		case errs.CodeConflict:
			category, recoverable = "conflict", true
		case errs.CodeRevisionConflict:
			category, recoverable = "revision_conflict", true
		case errs.CodeIdempotencyConflict:
			category, recoverable = "idempotency_conflict", true
		case errs.CodeOperationInProgress:
			category = "operation_in_progress"
		case errs.CodeResourceLocked:
			category = "resource_locked"
		case errs.CodeUnauthorized, errs.CodeForbidden:
			category = "authorization_failed"
		case errs.CodeActionNotFound:
			category = "tool_unavailable"
		case errs.CodeTooManyRequests:
			category = "rate_limited"
		}
		if recoverable {
			if strings.TrimSpace(appErr.Message) != "" {
				summary = appErr.Message
			} else if category == "invalid_arguments" {
				summary = "tool arguments are invalid; correct them to match the input schema and retry"
			}
			details = appErr.Details
		}
	}
	if stable := errs.StableCategory(err); stable != "" {
		category = stable
	}
	return &aitool.Result{CallID: callID, Status: "failed", Summary: summary, ErrorCategory: category, ErrorDetails: details}, recoverable
}

func (s *ToolService) validateDynamicReferences(ctx context.Context, scope *ToolScope, d aitool.Definition, args json.RawMessage) (*aitool.Result, error) {
	if len(d.DynamicReferences) == 0 {
		return nil, nil
	}
	executor, ok := s.registry.ExecutorFor(d)
	validator, ok := executor.(aitool.ReferenceValidator)
	if !ok {
		return nil, fmt.Errorf("tool %s reference validator is unavailable", d.ID)
	}
	evidence := decodeReferenceEvidence(scope.ReferenceEvidenceJSON)
	for _, ref := range d.DynamicReferences {
		values, err := action.ExtractReferenceValues(args, ref.Field)
		if err != nil {
			return nil, err
		}
		if len(values) == 0 {
			continue
		}
		covered, stale := false, false
		snapshot, err := validator.ResolveReference(ctx, ref.ResolverID)
		if err != nil {
			return nil, err
		}
		invalid := action.InvalidReferenceValues(values, snapshot.Values)
		if len(invalid) > 0 {
			// A value proved against an older snapshot needs rediscovery before we
			// can classify it as invalid in the current snapshot.
			for _, proof := range evidence {
				if proof.ResolverID == ref.ResolverID && referenceEvidenceSource(ref, proof.DiscoveryToolID) && proof.Version != snapshot.Version && (len(proof.Values) == 0 || len(action.InvalidReferenceValues(values, proof.Values)) == 0) {
					failure := referenceFailure(ref, action.ReferenceStale, nil)
					logReferenceFailure(ctx, ref, failure)
					return failure, nil
				}
			}
			failure := referenceFailure(ref, action.InvalidReference, invalid)
			logReferenceFailure(ctx, ref, failure)
			return failure, nil
		}
		for _, proof := range evidence {
			if proof.ResolverID != ref.ResolverID || !referenceEvidenceSource(ref, proof.DiscoveryToolID) {
				continue
			}
			if len(proof.Values) > 0 && len(action.InvalidReferenceValues(values, proof.Values)) > 0 {
				continue
			}
			if proof.Version != snapshot.Version {
				stale = true
				continue
			}
			covered = true
			break
		}
		if ref.RequireEvidence && !covered {
			reason := action.ReferenceRequired
			if stale {
				reason = action.ReferenceStale
			}
			failure := referenceFailure(ref, reason, nil)
			logReferenceFailure(ctx, ref, failure)
			return failure, nil
		}
	}
	return nil, nil
}

func referenceEvidenceSource(ref aitool.DynamicReference, toolID string) bool {
	if toolID == ref.DiscoveryToolID {
		return true
	}
	for _, source := range ref.AdditionalEvidence {
		if source.ToolID == toolID {
			return true
		}
	}
	return false
}

func logReferenceFailure(ctx context.Context, ref aitool.DynamicReference, failure *aitool.Result) {
	invalidCount, truncated := 0, false
	if failure.ErrorDetails != nil {
		invalidCount, truncated = failure.ErrorDetails.InvalidCount, failure.ErrorDetails.ValuesTruncated
	}
	logging.Warn(ctx, "tool dynamic reference rejected", "error_category", failure.ErrorCategory, "resolver_id", ref.ResolverID, "field", ref.Field, "invalid_count", invalidCount, "values_truncated", truncated)
}

func referenceFailure(ref aitool.DynamicReference, reason string, invalid []string) *aitool.Result {
	maxValues, maxBytes := ref.MaxInvalidValues, ref.MaxInvalidBytes
	if maxValues <= 0 {
		maxValues = 8
	}
	if maxBytes <= 0 {
		maxBytes = 512
	}
	count, size, truncated := len(invalid), 0, false
	limited := make([]string, 0, len(invalid))
	for _, value := range invalid {
		if len(limited) >= maxValues || size+len(value) > maxBytes {
			truncated = true
			break
		}
		limited = append(limited, value)
		size += len(value)
	}
	details := &errs.SafeDetails{Field: ref.Field, Reason: reason, InvalidValues: limited, InvalidCount: count, ValuesTruncated: truncated, RefreshAction: strings.TrimPrefix(ref.DiscoveryToolID, "action:"), RefreshRecommended: true}
	return &aitool.Result{Status: "failed", Summary: "dynamic reference validation failed", ErrorCategory: reason, ErrorDetails: details}
}

func decodeReferenceEvidence(raw json.RawMessage) []referenceEvidence {
	var out []referenceEvidence
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func (s *ToolService) recordReferenceEvidence(ctx context.Context, scope *ToolScope, d aitool.Definition, args json.RawMessage, invocationID string) error {
	definitions := s.registry.List()
	needed := map[string]string{}
	for _, candidate := range definitions {
		for _, ref := range candidate.DynamicReferences {
			if ref.DiscoveryToolID == d.ID {
				needed[ref.ResolverID] = ref.DiscoveryValueField
			}
			for _, source := range ref.AdditionalEvidence {
				if source.ToolID == d.ID {
					needed[ref.ResolverID] = source.ValueField
				}
			}
		}
	}
	if len(needed) == 0 {
		return nil
	}
	executor, ok := s.registry.ExecutorFor(d)
	validator, ok := executor.(aitool.ReferenceValidator)
	if !ok {
		return fmt.Errorf("discovery tool reference validator is unavailable")
	}
	evidence := decodeReferenceEvidence(scope.ReferenceEvidenceJSON)
	now := time.Now().UTC()
	for resolverID, valueField := range needed {
		snapshot, err := validator.ResolveReference(ctx, resolverID)
		if err != nil {
			return err
		}
		var values []string
		if valueField != "" {
			values, err = action.ExtractReferenceValues(args, valueField)
			if err != nil {
				return err
			}
			if len(values) == 0 || len(action.InvalidReferenceValues(values, snapshot.Values)) > 0 {
				continue
			}
		}
		evidence = append(evidence, referenceEvidence{ResolverID: resolverID, DiscoveryToolID: d.ID, Values: values, Version: snapshot.Version, InvocationID: invocationID, ReadAt: now})
	}
	if len(evidence) > 16 {
		evidence = evidence[len(evidence)-16:]
	}
	scope.ReferenceEvidenceJSON = jsonBytes(evidence)
	return s.db.WithContext(ctx).Model(&ToolScope{}).Where("id=? AND principal_id=?", scope.ID, scope.PrincipalID).Update("reference_evidence_json", scope.ReferenceEvidenceJSON).Error
}

func (s *ToolService) finishExecution(ctx context.Context, inv *ToolInvocation, approved *ToolConfirmation, result *aitool.Result, status, category string) error {
	if approved != nil {
		return s.finishApprovedExecution(ctx, inv, approved, result, status, category)
	}
	return s.finishInvocation(ctx, inv, result, status, category, nil)
}

func (s *ToolService) finishApprovedExecution(ctx context.Context, inv *ToolInvocation, approved *ToolConfirmation, result *aitool.Result, status, category string) error {
	return s.finishConfirmedInvocation(ctx, inv, approved, result, status, category, ToolConfirmationConsumed, time.Now().UTC())
}

func (s *ToolService) CompleteClientFulfillment(ctx context.Context, tx *gorm.DB, invocationID string, result *aitool.Result) error {
	if tx == nil || result == nil {
		return fmt.Errorf("transaction and result are required")
	}
	var inv ToolInvocation
	if err := tx.WithContext(ctx).Where("id=?", invocationID).First(&inv).Error; err != nil {
		return err
	}
	result.CallID = inv.ToolCallID
	budget, err := s.resultBudget(ctx, inv.TenantID)
	if err != nil {
		return err
	}
	aitool.SanitizeResult(result, budget)
	status, category := ToolInvocationCompleted, ""
	if result.Status == aitool.ResultStatusFailed {
		status, category = ToolInvocationFailed, result.ErrorCategory
		if metadata, isSlot := s.registry.SlotMetadata(inv.ToolID); isSlot && !slices.Contains(metadata.FailureCategories, category) {
			category = "execution_failed"
			result.ErrorCategory = category
		}
	}
	now := time.Now().UTC()
	duration := now.Sub(inv.StartedAt).Milliseconds()
	persistedResult := aitool.Result{
		CallID:        result.CallID,
		Status:        result.Status,
		Summary:       result.Summary,
		Data:          result.Data,
		ResourceRefs:  append([]string(nil), result.ResourceRefs...),
		Truncated:     result.Truncated,
		ErrorCategory: result.ErrorCategory,
		ErrorDetails:  result.ErrorDetails,
	}
	updates := map[string]any{
		"status":         status,
		"finished_at":    now,
		"duration_ms":    duration,
		"error_category": category,
		"result_json":    jsonBytes(persistedResult),
	}
	payload := map[string]any{
		"invocation_id":  inv.ID,
		"tool_id":        inv.ToolID,
		"source":         inv.Source,
		"status":         status,
		"duration_ms":    duration,
		"error_category": category,
	}
	if metadata, ok := s.registry.SlotMetadata(inv.ToolID); ok {
		payload["invocation_class"] = metadata.InvocationClass
		payload["budget_category"] = metadata.BudgetCategory
	}
	res := tx.WithContext(ctx).Model(&ToolInvocation{}).Where("id=? AND status=?", inv.ID, ToolInvocationRunning).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return nil
	}
	if status == ToolInvocationCompleted {
		if err := recordWorkingSetUse(tx.WithContext(ctx), &inv, now); err != nil {
			return err
		}
	}
	if s.writer != nil {
		_, err := s.writer.Append(ctx, tx.WithContext(ctx), outbox.AppendInput{
			EventType:        toolInvocationFinishedEvent,
			AggregateType:    "ai_tool_invocation",
			AggregateID:      inv.ID,
			AggregateVersion: 1,
			Payload:          payload,
		})
		return err
	}
	return nil
}

func (s *ToolService) finishInvocation(ctx context.Context, inv *ToolInvocation, result *aitool.Result, status, category string, cause error) error {
	now := time.Now().UTC()
	duration := now.Sub(inv.StartedAt).Milliseconds()
	updates := map[string]any{"status": status, "finished_at": now, "duration_ms": duration, "error_category": category}
	if result != nil {
		stored := persistedToolResult(result)
		if meta, ok := s.registry.SlotMetadata(inv.ToolID); ok && meta.WorkflowInput != "" {
			if ac, ok := auth.FromContext(ctx); ok && ac.WorkflowNodeRunID != "" {
				stored.Data = nil
			}
		}
		updates["result_json"] = jsonBytes(stored)
	}
	payload := map[string]any{"invocation_id": inv.ID, "tool_id": inv.ToolID, "source": inv.Source, "status": status, "duration_ms": duration, "error_category": category}
	if metadata, ok := s.registry.SlotMetadata(inv.ToolID); ok {
		payload["invocation_class"] = metadata.InvocationClass
		payload["budget_category"] = metadata.BudgetCategory
	}
	finish := func(tx *gorm.DB, w outbox.Writer) error {
		res := tx.Model(&ToolInvocation{}).Where("id=? AND status IN ?", inv.ID, []string{"running", "waiting_confirmation"}).Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if status == ToolInvocationCompleted {
			if err := recordWorkingSetUse(tx, inv, now); err != nil {
				return err
			}
		}
		if w != nil {
			_, err := w.Append(ctx, tx, outbox.AppendInput{EventType: toolInvocationFinishedEvent, AggregateType: "ai_tool_invocation", AggregateID: inv.ID, AggregateVersion: 1, Payload: payload})
			return err
		}
		return nil
	}
	if s.writer == nil {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return finish(tx, nil) })
	}
	return outbox.WithinTx(ctx, s.db.WithContext(ctx), s.writer, finish)
}

func (s *ToolService) finishConfirmedInvocation(ctx context.Context, inv *ToolInvocation, confirmation *ToolConfirmation, result *aitool.Result, invocationStatus, category, confirmationStatus string, decidedAt time.Time) error {
	now := time.Now().UTC()
	duration := now.Sub(inv.StartedAt).Milliseconds()
	invocationUpdates := map[string]any{
		"status": invocationStatus, "finished_at": now, "duration_ms": duration, "error_category": category,
		"result_json": jsonBytes(persistedToolResult(result)),
	}
	confirmationUpdates := map[string]any{"status": confirmationStatus}
	if confirmationStatus == ToolConfirmationConsumed {
		confirmationUpdates["consumed_at"] = decidedAt
	} else {
		confirmationUpdates["decided_at"] = decidedAt
	}
	payload := map[string]any{"invocation_id": inv.ID, "tool_id": inv.ToolID, "source": inv.Source, "status": invocationStatus, "duration_ms": duration, "error_category": category}
	if metadata, ok := s.registry.SlotMetadata(inv.ToolID); ok {
		payload["invocation_class"] = metadata.InvocationClass
		payload["budget_category"] = metadata.BudgetCategory
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		expectedInvocationStatus := ToolInvocationRunning
		if confirmationStatus == ToolConfirmationRejected || confirmationStatus == ToolConfirmationExpired {
			expectedInvocationStatus = ToolInvocationWaitingConfirmation
		}
		resolved := tx.Model(&ToolConfirmation{}).Where("id=? AND status=?", confirmation.ID, confirmation.Status).Updates(confirmationUpdates)
		if resolved.Error != nil {
			return resolved.Error
		}
		if resolved.RowsAffected != 1 {
			return confirmationDecisionConflict("")
		}
		finished := tx.Model(&ToolInvocation{}).Where("id=? AND status=?", inv.ID, expectedInvocationStatus).Updates(invocationUpdates)
		if finished.Error != nil {
			return finished.Error
		}
		if finished.RowsAffected != 1 {
			return confirmationDecisionConflict("")
		}
		if invocationStatus == ToolInvocationCompleted {
			if err := recordWorkingSetUse(tx, inv, now); err != nil {
				return err
			}
		}
		if s.writer != nil {
			_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: toolInvocationFinishedEvent, AggregateType: "ai_tool_invocation", AggregateID: inv.ID, AggregateVersion: 1, Payload: payload})
			return err
		}
		return nil
	})
}

// Persist the already sanitized result for both execution paths. Failure results
// retain only their safe status and error fields, even if an executor supplied data.
func persistedToolResult(result *aitool.Result) aitool.Result {
	stored := aitool.Result{
		CallID: result.CallID, Status: result.Status, Summary: result.Summary,
		ResourceRefs:  append([]string(nil), result.ResourceRefs...),
		ErrorCategory: result.ErrorCategory, ErrorDetails: result.ErrorDetails,
	}
	if result.Status == aitool.ResultStatusCompleted {
		stored.Data = result.Data
		stored.Truncated = result.Truncated
		stored.Truncation = result.Truncation
	}
	return stored
}

func recordWorkingSetUse(tx *gorm.DB, inv *ToolInvocation, now time.Time) error {
	var scope ToolScope
	if err := tx.Select("tenant_id", "conversation_id").Where("id=?", inv.ScopeID).First(&scope).Error; err != nil {
		return err
	}
	if scope.ConversationID == nil || *scope.ConversationID == "" {
		return nil
	}
	return tx.Model(&ConversationToolWorkingSet{}).
		Where("conversation_id=? AND tool_id=?", *scope.ConversationID, inv.ToolID).
		Updates(map[string]any{"last_used_at": now, "use_count": gorm.Expr("use_count + 1"), "updated_at": now}).Error
}

func (s *ToolService) resolveLoaded(ctx context.Context, ac *auth.Context, token string) (aitool.LoadedTool, *ToolScope, error) {
	var zero aitool.LoadedTool
	claims, err := s.signer.Verify(token, time.Now().UTC())
	if err != nil {
		return zero, nil, errs.New(errs.CodeForbidden, err.Error())
	}
	if claims.TenantID != ac.TenantID || claims.PrincipalID != ac.PrincipalID || claims.PrincipalKind != string(toolPrincipal(ac).Kind) || claims.ClientSurface != ac.ClientSurface || claims.Audience != ac.Audience || claims.SessionID != ac.SessionID || claims.AuthVersion != ac.AuthVersion || claims.Realm != string(auth.NormalizeRealm(ac.Realm)) {
		return zero, nil, errs.New(errs.CodeForbidden, "tool handle actor mismatch")
	}
	scope, err := s.scope(ctx, ac, claims.ScopeID)
	if err != nil {
		return zero, nil, err
	}
	if !contains(decodeStrings(scope.LoadedToolsJSON), claims.ToolID) {
		return zero, nil, errs.New(errs.CodeForbidden, "tool is not loaded")
	}
	d, ok := s.registry.Get(claims.ToolID)
	if !ok || d.SchemaHash != claims.SchemaHash || d.RuntimeRef != claims.RuntimeRef || !scopeAllows(scope, d) || !toolVisible(ac, d) {
		return zero, nil, errs.New(errs.CodeConflict, "tool contract changed")
	}
	d, ok, err = s.project(ctx, scope, d)
	if err != nil {
		return zero, nil, err
	}
	if !ok {
		return zero, nil, errs.New(errs.CodeForbidden, "tool is no longer available")
	}
	return aitool.LoadedTool{Definition: d, Handle: token, ExpiresAt: claims.ExpiresAt}, scope, nil
}
func (s *ToolService) project(ctx context.Context, scope *ToolScope, d aitool.Definition) (aitool.Definition, bool, error) {
	runtimeScope := aitool.RuntimeScope{ID: scope.ID, TenantID: scope.TenantID, PrincipalID: scope.PrincipalID, PrincipalKind: scope.PrincipalKind, ClientSurface: scope.ClientSurface, Audience: scope.Audience, Realm: scope.Realm, SessionID: scope.SessionID, AuthVersion: scope.AuthVersion}
	if scope.AgentRunID != nil {
		runtimeScope.AgentRunID = *scope.AgentRunID
	}
	projected, visible, err := s.registry.Project(ctx, runtimeScope, d)
	if actor := auth.MustFromContext(ctx); actor.WorkflowNodeRunID != "" && actor.Client == "agent" {
		needs, _ := aitool.PermissionAsk.Confirmation(projected)
		meta, _ := s.registry.SlotMetadata(projected.ID)
		if needs || projected.Risk == aitool.RiskCritical || projected.AsyncMode != aitool.AsyncNone || meta.ClientFulfillment || !projected.VisibleToActor(actor) {
			return projected, false, err
		}
	}
	return projected, visible, err
}
func (s *ToolService) scope(ctx context.Context, ac *auth.Context, id string) (*ToolScope, error) {
	now := time.Now().UTC()
	if id == "" {
		v := &ToolScope{ID: uuid.NewString(), TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, PrincipalKind: string(toolPrincipal(ac).Kind), ClientSurface: ac.ClientSurface, Audience: ac.Audience, Realm: string(auth.NormalizeRealm(ac.Realm)), SessionID: ac.SessionID, AuthVersion: ac.AuthVersion, AllowedSourcesJSON: jsonBytes([]string{}), AllowedCapabilitiesJSON: jsonBytes([]string{}), AllowedToolsJSON: jsonBytes([]string{}), LoadedToolsJSON: jsonBytes([]string{}), ReferenceEvidenceJSON: jsonBytes([]referenceEvidence{}), ExpiresAt: now.Add(toolScopeTTL)}
		if err := s.db.WithContext(ctx).Create(v).Error; err != nil {
			return nil, err
		}
		return v, nil
	}
	var v ToolScope
	if err := s.db.WithContext(ctx).Where("id=? AND principal_id=?", id, ac.PrincipalID).First(&v).Error; err != nil {
		return nil, err
	}
	if v.WorkflowActionsJSON != nil && (v.AgentRunID == nil || *v.AgentRunID != ac.AgentRunID || ac.WorkflowNodeRunID == "" || ac.Client != "agent") {
		return nil, errs.New(errs.CodeForbidden, "workflow tool scope unavailable")
	}
	if v.PrincipalKind != string(toolPrincipal(ac).Kind) || v.ClientSurface != ac.ClientSurface || v.Audience != ac.Audience || v.SessionID != ac.SessionID || v.AuthVersion != ac.AuthVersion || v.Realm != string(auth.NormalizeRealm(ac.Realm)) || !v.ExpiresAt.After(now) {
		return nil, errs.New(errs.CodeForbidden, "tool scope expired or actor changed")
	}
	return &v, nil
}
func (s *ToolService) mergeFTS(ctx context.Context, ac *auth.Context, scope *ToolScope, r ToolSearchRequest, current []aitool.Candidate) []aitool.Candidate {
	if strings.TrimSpace(r.Query) == "" {
		return current
	}
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return current
	}
	lexicalQuery := strings.Join(aitool.LexicalTerms(r.Query), " ")
	if lexicalQuery == "" {
		return current
	}
	rows, err := tenantdata.TenantRaw[struct {
		ToolID string `gorm:"column:tool_id"`
	}](tdb, "SELECT tool_id FROM ai_tool_search_documents WHERE tenant_id = ? AND index_status = 'ready' AND to_tsvector('simple', search_text) @@ plainto_tsquery('simple', ?) ORDER BY ts_rank(to_tsvector('simple', search_text), plainto_tsquery('simple', ?)) DESC LIMIT 10", lexicalQuery, lexicalQuery)
	if err != nil {
		return current
	}
	seen := map[string]bool{}
	for _, item := range current {
		seen[item.ID] = true
	}
	for _, row := range rows {
		id := row.ToolID
		if seen[id] {
			continue
		}
		d, ok := s.registry.Get(id)
		if !ok || !scopeAllows(scope, d) || !toolVisible(ac, d) {
			continue
		}
		extra, _ := aitool.Search(ctx, []aitool.Definition{d}, "", r.Capability, r.Source, 1, func(aitool.Definition) bool { return true })
		if len(extra) > 0 {
			extra[0].Score = .5
			current = append(current, extra[0])
			seen[id] = true
		}
	}
	limit := r.Limit
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
	}
	if len(current) > limit {
		current = current[:limit]
	}
	return current
}

func validateToolArguments(schema, arguments json.RawMessage) error {
	if err := aitool.ValidateArguments(schema, arguments); err != nil {
		return errs.Validation("arguments do not match tool schema")
	}
	return nil
}

func toolActor(ctx context.Context) (*auth.Context, error) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" || ac.SessionID == "" {
		return nil, errs.New(errs.CodeUnauthorized, "authenticated tenant actor is required")
	}
	return ac, nil
}
func toolPrincipal(ac *auth.Context) auth.PrincipalRef {
	if ac.Principal.Valid() {
		return ac.Principal
	}
	return auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: ac.PrincipalID}
}
func toolVisible(ac *auth.Context, d aitool.Definition) bool {
	return d.VisibleToActor(ac)
}
func scopeAllows(s *ToolScope, d aitool.Definition) bool {
	sources := decodeStrings(s.AllowedSourcesJSON)
	capabilities := decodeStrings(s.AllowedCapabilitiesJSON)
	tools := decodeStrings(s.AllowedToolsJSON)
	// A workflow selection is an additional filter. It cannot authorize
	// an Action outside the source and capability checks below.
	if s.WorkflowActionsJSON != nil && d.Source == aitool.SourceAction && (!contains(decodeStrings(s.WorkflowActionsJSON), d.ID) || len(sources) == 0 || len(capabilities) == 0) {
		return false
	}
	if len(sources) == 0 && len(capabilities) == 0 && len(tools) == 0 {
		return true
	}
	// Actions are progressively authorized only by the Contract's source and
	// capability scope. A stale AgentToolBinding must never make one exact.
	if contains(tools, d.ID) && d.Source != aitool.SourceAction {
		return true
	}
	return len(sources) > 0 && contains(sources, string(d.Source)) && (len(capabilities) == 0 || contains(capabilities, d.Capability))
}
func contains(v []string, x string) bool {
	for _, item := range v {
		if item == x {
			return true
		}
	}
	return false
}
func decodeStrings(v json.RawMessage) []string {
	var out []string
	_ = json.Unmarshal(v, &out)
	return out
}
func jsonBytes(v any) json.RawMessage   { b, _ := json.Marshal(v); return b }
func hashJSON(v json.RawMessage) string { sum := sha256.Sum256(v); return hex.EncodeToString(sum[:]) }
func redactArguments(v json.RawMessage) json.RawMessage {
	var obj map[string]any
	if json.Unmarshal(v, &obj) != nil {
		return jsonBytes(map[string]any{})
	}
	out := map[string]any{}
	for k, val := range obj {
		lower := strings.ToLower(k)
		if strings.Contains(lower, "secret") || strings.Contains(lower, "token") || strings.Contains(lower, "password") || strings.Contains(lower, "key") {
			out[k] = "[REDACTED]"
		} else {
			switch x := val.(type) {
			case string:
				if len(x) > 80 {
					out[k] = x[:80] + "..."
				} else {
					out[k] = x
				}
			case float64, bool, nil:
				out[k] = x
			default:
				out[k] = "[complex value]"
			}
		}
	}
	return jsonBytes(out)
}
func modelToolName(id string) string {
	return aitool.ModelToolName(id)
}

// SandboxActions projects only Actions actually loaded by this invocation's
// run. Search candidates and local tools do not delegate platform API access.
func (s *ToolService) SandboxActions(ctx context.Context, scopeID, runID string) ([]string, error) {
	ac := auth.MustFromContext(ctx)
	scope, err := s.scope(ctx, ac, scopeID)
	if err != nil || scope.AgentRunID == nil || *scope.AgentRunID != runID {
		return nil, auth.ErrAuthorizationInvalid
	}
	loaded := decodeStrings(scope.LoadedToolsJSON)
	if len(loaded) > 0 {
		if err := s.registry.Refresh(ctx); err != nil {
			return nil, err
		}
	}
	ids := []string{}
	for _, id := range loaded {
		d, ok := s.registry.Get(id)
		if !ok || d.Source != aitool.SourceAction || !scopeAllows(scope, d) || !toolVisible(ac, d) {
			continue
		}
		d, ok, err = s.project(ctx, scope, d)
		if err != nil {
			return nil, err
		}
		if ok && !d.RequiresConfirmation && (d.Risk == aitool.RiskLow || d.Risk == aitool.RiskMedium) && (d.SideEffect == aitool.SideEffectRead || d.SideEffect == aitool.SideEffectNone) {
			ids = append(ids, d.RuntimeRef)
		}
	}
	return ids, nil
}
