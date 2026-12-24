package action

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/diagnostic"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/permission"
)

type Handler func(ctx context.Context, input json.RawMessage) (any, error)

type AccessMode string

const (
	AccessPublic        AccessMode = "public"
	AccessAuthenticated AccessMode = "authenticated"
	AccessPermission    AccessMode = "permission"
)

type HTTPMeta struct {
	Method  string
	Path    string
	Enabled *bool
}

func (h *HTTPMeta) IsEnabled() bool {
	if h == nil {
		return false
	}
	if h.Enabled == nil {
		return true
	}
	return *h.Enabled
}

type AIMeta struct {
	ExposeTool           bool
	ExclusionReason      string
	Operation            AIOperation
	Batch                *AIBatchMeta
	ToolTitle            string
	Risk                 string
	SideEffect           string
	RequiresConfirmation bool
	AlwaysConfirm        bool
	Summary              string
	HumanDescription     string
	Tags                 []string
	ResultSummary        string
	InputSchema          json.RawMessage
	OutputSchema         json.RawMessage
	AsyncMode            string
	DynamicReferences    []DynamicReference
}

const (
	AIExcludePendingSafetyReview  = "pending-safety-review"
	AIExcludePublicAuthentication = "public-authentication-entry"
	AIExcludeSetupOperation       = "installation-operation"
	AIExcludeInternalRuntime      = "internal-runtime-operation"
	AIExcludeSensitiveCredential  = "sensitive-credential-boundary"
)

func ExcludeFromAI(reason string) *AIMeta {
	return &AIMeta{ExclusionReason: reason}
}

// IdempotencyMeta 控制 Action 的幂等策略。
type IdempotencyMeta struct {
	Mode                string        // "none" | "optional" | "required"
	TTL                 time.Duration // 幂等记录保留时间，默认 24h
	InProgressTimeout   time.Duration // processing 超时，默认 30s
	CacheBusinessErrors bool          // 是否缓存业务错误响应
}

type Metadata struct {
	// CompletionFields declares scalar business facts safe to persist in an Action event.
	CompletionFields       CompletionFields
	Capability             string
	Access                 AccessMode
	PermissionGroup        string
	PermissionGroupName    string
	PermissionGroupNameKey string
	Surface                auth.Realm
	PrincipalKinds         []auth.PrincipalKind
	ClientSurfaces         []string
	Permission             string
	Name                   string // 兜底文案
	NameKey                string // i18n key，如 action.system.auth_login.name
	Description            string
	DescriptionKey         string // i18n key，如 action.system.auth_login.description
	Audit                  *bool
	HTTP                   *HTTPMeta
	AI                     *AIMeta
	AdditionalPermissions  []string // Existing permissions required alongside the primary permission.
	InteractiveOnly        bool     // Requires an interactive tenant account and excludes delegated workflow/MCP calls.
	WorkflowExcluded       bool     // Opt out of the editor palette only; execution is unchanged.
	Idempotency            *IdempotencyMeta
}

// WorkflowRiskAllowed is the static risk check shared by the palette and node execution.
func (m Metadata) WorkflowRiskAllowed() bool {
	return !m.InteractiveOnly && m.AI != nil && (m.AI.Risk == "low" || m.AI.Risk == "medium")
}

// WorkflowCandidate controls palette visibility only. Execution checks authorization and tenant policy separately.
func (m Metadata) WorkflowCandidate() bool {
	return m.WorkflowRiskAllowed() && m.AI.ExposeTool && !m.WorkflowExcluded
}

func (m Metadata) AccessMode() AccessMode {
	if m.Access == "" {
		return AccessPermission
	}
	return m.Access
}

func (m Metadata) PermissionCode(actionID string) string {
	if m.Permission != "" {
		return m.Permission
	}
	return actionID
}

func (m Metadata) ShouldAudit() bool {
	if m.Audit == nil {
		return true
	}
	return *m.Audit
}

// IdempotencyMode 返回幂等模式，未声明时默认 "none"。
func (m Metadata) IdempotencyMode() string {
	if m.Idempotency == nil {
		return "none"
	}
	return m.Idempotency.Mode
}

func validateIdempotency(meta *IdempotencyMeta) error {
	if meta == nil {
		return nil
	}
	switch meta.Mode {
	case "none":
		if meta.TTL != 0 || meta.InProgressTimeout != 0 {
			return fmt.Errorf("idempotency mode=none must not set TTL or InProgressTimeout")
		}
	case "optional", "required":
		// defaults are fine
	default:
		return fmt.Errorf("idempotency mode must be none/optional/required, got %q", meta.Mode)
	}
	if meta.TTL < 0 {
		return fmt.Errorf("idempotency TTL must be >= 0")
	}
	if meta.InProgressTimeout < 0 {
		return fmt.Errorf("idempotency InProgressTimeout must be >= 0")
	}
	return nil
}

type Action struct {
	ID      string
	Handler Handler
	// IsPreview identifies validated read-only branches of mutation handlers.
	IsPreview func(json.RawMessage) bool
	Meta      Metadata
}

// Alias provides an explicit compatibility entry point for a canonical Action.
// Aliases are intentionally excluded from List and Get so they cannot become
// permissions, AI tools, or dynamic-reference discovery targets.
type Alias struct {
	ID       string
	TargetID string
	HTTP     *HTTPMeta
}

// HTTPRoute projects an additional first-class HTTP path to one canonical Action.
// It does not create another Action identity, permission, catalog item, or compatibility warning.
type HTTPRoute struct {
	ActionID string
	HTTP     *HTTPMeta
}

type Registry struct {
	nodePolicy          func(context.Context, Metadata) error
	onCompleted         CompletionHandler
	items               map[string]Action
	aliases             map[string]Alias
	httpRoutes          []HTTPRoute
	resolvers           map[string]ReferenceResolver
	checker             *permission.Checker
	auditor             audit.Recorder
	idempotencyExecutor IdempotencyExecutor
}

func (r *Registry) RegisterHTTPRoute(route HTTPRoute) error {
	if strings.TrimSpace(route.ActionID) == "" || route.HTTP == nil || !route.HTTP.IsEnabled() || strings.TrimSpace(route.HTTP.Method) == "" || strings.TrimSpace(route.HTTP.Path) == "" {
		return fmt.Errorf("action HTTP route requires action, method and path")
	}
	if _, ok := r.items[route.ActionID]; !ok {
		return fmt.Errorf("action HTTP route target not registered: %s", route.ActionID)
	}
	method, path := strings.ToUpper(strings.TrimSpace(route.HTTP.Method)), strings.TrimSpace(route.HTTP.Path)
	for _, item := range r.items {
		if item.Meta.HTTP != nil && item.Meta.HTTP.IsEnabled() && strings.ToUpper(item.Meta.HTTP.Method) == method && item.Meta.HTTP.Path == path {
			return fmt.Errorf("action HTTP route conflicts with canonical route: %s %s", method, path)
		}
	}
	for _, alias := range r.aliases {
		if alias.HTTP != nil && alias.HTTP.IsEnabled() && strings.ToUpper(alias.HTTP.Method) == method && alias.HTTP.Path == path {
			return fmt.Errorf("action HTTP route conflicts with alias route: %s %s", method, path)
		}
	}
	for _, existing := range r.httpRoutes {
		if strings.ToUpper(existing.HTTP.Method) == method && existing.HTTP.Path == path {
			return fmt.Errorf("action HTTP route already registered: %s %s", method, path)
		}
	}
	route.HTTP = &HTTPMeta{Method: method, Path: path, Enabled: route.HTTP.Enabled}
	r.httpRoutes = append(r.httpRoutes, route)
	return nil
}

func (r *Registry) HTTPRoutes() []HTTPRoute {
	out := make([]HTTPRoute, 0, len(r.httpRoutes))
	for _, route := range r.httpRoutes {
		copy := route
		if route.HTTP != nil {
			httpMeta := *route.HTTP
			copy.HTTP = &httpMeta
		}
		out = append(out, copy)
	}
	return out
}

// IdempotencyExecutor is the interface for idempotent execution.
type IdempotencyExecutor interface {
	Execute(ctx context.Context, actionID string, input json.RawMessage, handler Handler, mode string, cacheBusinessErrors bool, ttl, inProgressTimeout time.Duration) (any, bool, error)
}

func NewRegistry(checker *permission.Checker, auditor audit.Recorder) *Registry {
	return &Registry{
		items:     make(map[string]Action),
		aliases:   make(map[string]Alias),
		resolvers: make(map[string]ReferenceResolver),
		checker:   checker,
		auditor:   auditor,
	}
}

func (r *Registry) RegisterAlias(alias Alias) error {
	if strings.TrimSpace(alias.ID) == "" {
		return fmt.Errorf("action alias id is required")
	}
	if strings.TrimSpace(alias.TargetID) == "" {
		return fmt.Errorf("action alias target id is required: %s", alias.ID)
	}
	if alias.ID == alias.TargetID {
		return fmt.Errorf("action alias must not target itself: %s", alias.ID)
	}
	if _, exists := r.items[alias.ID]; exists {
		return fmt.Errorf("action alias conflicts with registered action: %s", alias.ID)
	}
	if _, exists := r.aliases[alias.ID]; exists {
		return fmt.Errorf("action alias already registered: %s", alias.ID)
	}
	if _, exists := r.items[alias.TargetID]; !exists {
		return fmt.Errorf("action alias target not registered: %s", alias.TargetID)
	}
	if alias.HTTP != nil && alias.HTTP.IsEnabled() {
		if strings.TrimSpace(alias.HTTP.Method) == "" || strings.TrimSpace(alias.HTTP.Path) == "" {
			return fmt.Errorf("action alias %s: HTTP method and path are required", alias.ID)
		}
		method, path := strings.ToUpper(strings.TrimSpace(alias.HTTP.Method)), strings.TrimSpace(alias.HTTP.Path)
		for _, route := range r.httpRoutes {
			if strings.ToUpper(route.HTTP.Method) == method && route.HTTP.Path == path {
				return fmt.Errorf("action alias HTTP route conflicts with projected route: %s %s", method, path)
			}
		}
		alias.HTTP = &HTTPMeta{Method: method, Path: path, Enabled: alias.HTTP.Enabled}
	}
	r.aliases[alias.ID] = alias
	return nil
}

// HTTPAliases returns compatibility routes only. Callers must not project
// these entries into catalogs or discovery surfaces.
func (r *Registry) HTTPAliases() []Alias {
	out := make([]Alias, 0, len(r.aliases))
	for _, alias := range r.aliases {
		if alias.HTTP != nil && alias.HTTP.IsEnabled() {
			out = append(out, alias)
		}
	}
	return out
}

func (r *Registry) Register(a Action) error {
	if a.ID == "" {
		return fmt.Errorf("action id is required")
	}
	if a.Handler == nil {
		return fmt.Errorf("action handler is required: %s", a.ID)
	}
	if a.Meta.Capability == "" {
		return fmt.Errorf("action capability is required: %s", a.ID)
	}
	a.Meta.Surface = auth.NormalizeRealm(a.Meta.Surface)
	if !a.Meta.Surface.Valid() {
		return fmt.Errorf("invalid action surface: %s", a.Meta.Surface)
	}
	if len(a.Meta.PrincipalKinds) == 0 {
		a.Meta.PrincipalKinds = []auth.PrincipalKind{auth.PrincipalKindAccount}
	}
	if len(a.Meta.ClientSurfaces) == 0 {
		a.Meta.ClientSurfaces = []string{auth.TenantConsoleSurface}
	}
	for _, kind := range a.Meta.PrincipalKinds {
		if !kind.Valid() {
			return fmt.Errorf("action %s: invalid principal kind %q", a.ID, kind)
		}
	}
	for _, surface := range a.Meta.ClientSurfaces {
		if strings.TrimSpace(surface) == "" {
			return fmt.Errorf("action %s: client surface is required", a.ID)
		}
	}
	a.Meta.Access = a.Meta.AccessMode()
	switch a.Meta.Access {
	case AccessPublic, AccessAuthenticated:
		if a.Meta.Permission != "" {
			return fmt.Errorf("action %s: %s access must not declare permission", a.ID, a.Meta.Access)
		}
	case AccessPermission:
	default:
		return fmt.Errorf("action %s: invalid access mode %q", a.ID, a.Meta.Access)
	}
	if err := validateIdempotency(a.Meta.Idempotency); err != nil {
		return fmt.Errorf("action %s: %w", a.ID, err)
	}
	if a.Meta.Capability != "demo" || a.Meta.AI != nil {
		if err := ValidateAIContract(a.ID, a.Meta); err != nil {
			return err
		}
	}
	if err := validateDynamicReferenceShapes(a); err != nil {
		return err
	}
	if _, exists := r.items[a.ID]; exists {
		return fmt.Errorf("action already registered: %s", a.ID)
	}
	if _, exists := r.aliases[a.ID]; exists {
		return fmt.Errorf("action conflicts with registered alias: %s", a.ID)
	}
	if a.Meta.HTTP != nil && a.Meta.HTTP.IsEnabled() {
		method, path := strings.ToUpper(strings.TrimSpace(a.Meta.HTTP.Method)), strings.TrimSpace(a.Meta.HTTP.Path)
		for _, route := range r.httpRoutes {
			if strings.ToUpper(route.HTTP.Method) == method && route.HTTP.Path == path {
				return fmt.Errorf("action HTTP route conflicts with projected route: %s %s", method, path)
			}
		}
	}
	r.items[a.ID] = a
	return nil
}

func ValidateAIClassification(actionID string, meta *AIMeta) error {
	if meta == nil {
		return fmt.Errorf("action %s: AI classification is required", actionID)
	}
	reason := strings.TrimSpace(meta.ExclusionReason)
	if meta.ExposeTool {
		if reason != "" {
			return fmt.Errorf("action %s: exposed AI action must not declare an exclusion reason", actionID)
		}
		return validateAIMeta(actionID, meta)
	}
	if reason == "" {
		return fmt.Errorf("action %s: excluded AI action requires an exclusion reason", actionID)
	}
	return nil
}

// ValidateAIContract validates both exposure classification and operation-specific
// contracts. Callers registering a full Action should use this entry point.
func ValidateAIContract(actionID string, metadata Metadata) error {
	if err := ValidateAIClassification(actionID, metadata.AI); err != nil {
		return err
	}
	return validateAICreateContract(actionID, metadata)
}

func validateAIMeta(actionID string, meta *AIMeta) error {
	if strings.TrimSpace(meta.ToolTitle) == "" || strings.TrimSpace(meta.Summary) == "" || strings.TrimSpace(meta.HumanDescription) == "" {
		return fmt.Errorf("action %s: AI tool title, summary and human description are required", actionID)
	}
	if strings.TrimSpace(meta.ResultSummary) == "" {
		return fmt.Errorf("action %s: AI result summary is required", actionID)
	}
	switch meta.Risk {
	case "low", "medium", "high", "critical":
	default:
		return fmt.Errorf("action %s: invalid AI risk", actionID)
	}
	switch meta.SideEffect {
	case "none", "read", "write", "external", "paid", "destructive":
	default:
		return fmt.Errorf("action %s: invalid AI side effect", actionID)
	}
	if (meta.Risk == "high" || meta.Risk == "critical" || meta.SideEffect == "write" || meta.SideEffect == "external" || meta.SideEffect == "paid" || meta.SideEffect == "destructive") && !meta.RequiresConfirmation {
		return fmt.Errorf("action %s: high-risk and side-effecting AI actions must require confirmation", actionID)
	}
	if len(meta.InputSchema) == 0 || !json.Valid(meta.InputSchema) {
		return fmt.Errorf("action %s: valid AI input schema is required", actionID)
	}
	if !HasExplicitInputContract(meta.InputSchema) {
		return fmt.Errorf("action %s: AI input schema requires an explicit input contract", actionID)
	}
	if len(meta.OutputSchema) > 0 && !json.Valid(meta.OutputSchema) {
		return fmt.Errorf("action %s: AI output schema is invalid", actionID)
	}
	return nil
}

func (r *Registry) Get(id string) (Action, bool) {
	a, ok := r.items[id]
	return a, ok
}

func (r *Registry) List() []Action {
	out := make([]Action, 0, len(r.items))
	for _, a := range r.items {
		out = append(out, a)
	}
	return out
}

func (r *Registry) SetIdempotencyExecutor(executor IdempotencyExecutor) {
	r.idempotencyExecutor = executor
}

func (r *Registry) Invoke(ctx context.Context, actionID string, input json.RawMessage) (any, error) {
	return r.invoke(ctx, actionID, input, nil)
}

// SetWorkflowNodePolicy installs the workflow module's tenant policy during assembly.
func (r *Registry) SetWorkflowNodePolicy(policy func(context.Context, Metadata) error) {
	r.nodePolicy = policy
}

// InvokeWorkflowNode rechecks the tenant policy at the point of invocation.
// Only the native node callback uses this entry point. Nested and sandbox calls use Invoke.
func (r *Registry) InvokeWorkflowNode(ctx context.Context, actionID string, input json.RawMessage) (any, error) {
	if r.nodePolicy == nil {
		return nil, errs.New(errs.CodeForbidden, "缺少工作流节点执行策略")
	}
	return r.invoke(ctx, actionID, input, r.nodePolicy)
}

func (r *Registry) invoke(ctx context.Context, actionID string, input json.RawMessage, nodePolicy func(context.Context, Metadata) error) (any, error) {
	start := time.Now()
	if alias, ok := r.aliases[actionID]; ok {
		logging.Warn(ctx, "identity compatibility alias used", "compatibility_kind", "action", "alias_id", alias.ID, "canonical_id", alias.TargetID)
	}
	a, ok := r.resolve(actionID)
	if !ok {
		err := errs.New(errs.CodeActionNotFound, "action not found")
		logActionFailure(ctx, actionID, "", false, start, "action.lookup", err)
		return nil, err
	}
	ac := NormalizeActor(auth.MustFromContext(ctx))
	if err := checkInvocationScope(ctx, ac, a, nodePolicy); err != nil {
		r.writeAudit(ctx, a, a.Meta.PermissionCode(a.ID), "failure", err)
		return nil, err
	}
	if auth.NormalizeRealm(ac.Realm) != a.Meta.Surface {
		err := errs.New(errs.CodeForbidden, "action is not available in current realm")
		r.writeAudit(ctx, a, a.Meta.PermissionCode(a.ID), "failure", err)
		logActionFailure(ctx, a.ID, a.Meta.Capability, false, start, "action.realm", err)
		return nil, err
	}
	if a.Meta.AccessMode() != AccessPublic && ac.Authenticated && !AllowsAccessSurface(ac, a.Meta) {
		err := errs.New(errs.CodeForbidden, "action is not available for current principal or client surface")
		r.writeAudit(ctx, a, a.Meta.PermissionCode(a.ID), "failure", err)
		logActionFailure(ctx, a.ID, a.Meta.Capability, false, start, "action.client_surface", err)
		return nil, err
	}
	perm := a.Meta.PermissionCode(a.ID)
	if a.Meta.AccessMode() != AccessPublic {
		if err := RequireAuthenticated(ctx); err != nil {
			r.writeAudit(ctx, a, perm, "failure", err)
			logActionFailure(ctx, a.ID, a.Meta.Capability, false, start, "action.authentication", err)
			return nil, err
		}
		if a.Meta.AccessMode() == AccessPermission && r.checker != nil && !r.checker.Allow(ac, perm) {
			err := errs.New(errs.CodeForbidden, "forbidden")
			r.writeAudit(ctx, a, perm, "failure", err)
			logActionFailure(ctx, a.ID, a.Meta.Capability, false, start, "action.authorization", err)
			return nil, err
		}
	}
	if err := r.validateActionReferences(ctx, a, input); err != nil {
		logActionFailure(ctx, a.ID, a.Meta.Capability, false, start, "action.reference_validation", err)
		r.writeAudit(ctx, a, perm, "failure", err)
		return nil, err
	}

	// Run credentials delegate the trigger: business ownership (attachments,
	// knowledge, memory) attributes to the delegating account while gates and
	// platform audit keep the run actor.
	ctx = r.withTransactionAudit(ctx, a, perm)
	execCtx := ctx
	if ac.Principal.Kind == auth.PrincipalKindRun && ac.OnBehalfOf != "" {
		business := *ac
		business.PrincipalID = ac.OnBehalfOf
		business.Principal = auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: ac.OnBehalfOf}
		execCtx = auth.WithContext(ctx, &business)
	}

	var data any
	var isReplay bool

	// Idempotency execution path
	preview := a.IsPreview != nil && a.IsPreview(input)
	if !preview && a.Meta.Idempotency != nil && a.Meta.Idempotency.Mode != "none" && r.idempotencyExecutor != nil {
		ttl := a.Meta.Idempotency.TTL
		if ttl == 0 {
			ttl = 24 * time.Hour
		}
		ipt := a.Meta.Idempotency.InProgressTimeout
		if ipt == 0 {
			ipt = 30 * time.Second
		}
		var execErr error
		data, isReplay, execErr = r.idempotencyExecutor.Execute(execCtx, a.ID, input, a.Handler, a.Meta.Idempotency.Mode, a.Meta.Idempotency.CacheBusinessErrors, ttl, ipt)
		if execErr != nil {
			logActionFailure(ctx, a.ID, a.Meta.Capability, isReplay, start, "action.idempotency_or_handler", execErr)
			r.writeAuditWithReplay(ctx, a, perm, "failure", execErr, isReplay)
			return nil, execErr
		}
		r.writeAuditWithReplay(ctx, a, perm, "success", nil, isReplay)
		if !isReplay {
			r.completed(ctx, a, input, data)
		}
		logging.Info(ctx, "action finished", "action_id", a.ID, "capability", a.Meta.Capability, "duration_ms", time.Since(start).Milliseconds(), "ok", true, "replay", isReplay)
		return data, nil
	}

	// Normal execution path
	data, err := a.Handler(execCtx, input)
	if err != nil {
		logActionFailure(ctx, a.ID, a.Meta.Capability, false, start, "action.handler", err)
		r.writeAudit(ctx, a, perm, "failure", err)
		return nil, err
	}
	r.writeAudit(ctx, a, perm, "success", nil)
	if !preview {
		r.completed(ctx, a, input, data)
	}
	logging.Info(ctx, "action finished", "action_id", a.ID, "capability", a.Meta.Capability, "duration_ms", time.Since(start).Milliseconds(), "ok", true, "replay", false)
	return data, nil
}

func (r *Registry) resolve(id string) (Action, bool) {
	if a, ok := r.items[id]; ok {
		return a, true
	}
	alias, ok := r.aliases[id]
	if !ok {
		return Action{}, false
	}
	a, ok := r.items[alias.TargetID]
	return a, ok
}

func logActionFailure(ctx context.Context, actionID, capability string, replay bool, started time.Time, fallbackStage string, err error) {
	meta := diagnostic.Describe(err, fallbackStage)
	code, messageKey := errs.CodeInternal, "common.internal_error"
	if appErr, ok := errs.AsAppError(err); ok {
		code, messageKey = appErr.Code, appErr.Key()
		if code != errs.CodeInternal {
			meta.SafeSummary = appErr.Message
		}
	}
	if meta.Category == diagnostic.Internal {
		switch code {
		case errs.CodeValidation:
			meta.Category = diagnostic.Validation
		case errs.CodeUnauthorized:
			meta.Category = diagnostic.Authentication
		case errs.CodeForbidden:
			meta.Category = diagnostic.Authorization
		case errs.CodeNotFound, errs.CodeActionNotFound:
			meta.Category = diagnostic.NotFound
		case errs.CodeConflict:
			meta.Category = diagnostic.Conflict
		case errs.CodeTooManyRequests:
			meta.Category = diagnostic.RateLimited
		}
	}
	attrs := []any{"action_id", actionID, "capability", capability, "duration_ms", time.Since(started).Milliseconds(), "ok", false, "replay", replay, "error_code", code, "message_key", messageKey, "error_category", meta.Category, "error_stage", meta.Stage, "safe_summary", meta.SafeSummary}
	for key, value := range meta.Attributes {
		attrs = append(attrs, key, value)
	}
	logging.Error(ctx, "action finished", err, attrs...)
}

// AuditRejected records a transport adapter rejection for a registered Action
// that was resolved but intentionally not passed to Invoke.
func (r *Registry) AuditRejected(ctx context.Context, actionID string, err error) {
	a, ok := r.resolve(actionID)
	if !ok {
		return
	}
	r.writeAudit(ctx, a, a.Meta.PermissionCode(a.ID), "failure", err)
}

func (r *Registry) AuditDeferred(ctx context.Context, actionID, summary string) {
	a, ok := r.resolve(actionID)
	if !ok {
		return
	}
	ac := auth.MustFromContext(ctx)
	copyContext := *ac
	copyContext.AuditSummary = summary
	r.writeAudit(auth.WithContext(ctx, &copyContext), a, a.Meta.PermissionCode(a.ID), "failure", nil)
}

// RequireAuthenticated is the shared access policy for authenticated-only endpoints.
func RequireAuthenticated(ctx context.Context) error {
	ac, ok := auth.FromContext(ctx)
	if !ok || ac == nil || !ac.Authenticated {
		return errs.New(errs.CodeUnauthorized, "unauthorized")
	}
	return nil
}

func (r *Registry) writeAudit(ctx context.Context, a Action, perm, result string, err error) {
	r.writeAuditWithReplay(ctx, a, perm, result, err, false)
}

func (r *Registry) writeAuditWithReplay(ctx context.Context, a Action, perm, result string, err error, replay bool) {
	if r.auditor == nil || (!a.Meta.ShouldAudit() && auth.MustFromContext(ctx).OnBehalfOf == "") {
		return
	}
	if !replay && err == nil && transactionAuditCommitted(ctx) {
		return
	}
	if werr := r.auditor.Write(ctx, actionAuditRecord(ctx, a, perm, result, err, replay)); werr != nil {
		logging.Error(ctx, "audit write failed", werr, "action_id", a.ID)
	}
}

func actionAuditRecord(ctx context.Context, a Action, perm, result string, err error, replay bool) audit.Record {
	ac := auth.MustFromContext(ctx)
	principal := ac.Principal
	if !principal.Valid() && ac.PrincipalID != "" {
		principal = auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: ac.PrincipalID}
	}
	rec := audit.Record{
		OccurredAt: time.Now().UTC(),
		TenantID:   ac.TenantID,
		Realm:      string(auth.NormalizeRealm(ac.Realm)),
		ActorID:    ac.PrincipalID,
		OnBehalfOf: ac.OnBehalfOf, WorkflowRunID: optionalAuditValue(ac.WorkflowRunID),
		ActorType:        actorType(ac),
		PrincipalKind:    string(principal.Kind),
		ClientSurface:    ac.ClientSurface,
		Audience:         ac.Audience,
		ActionID:         a.ID,
		Result:           result,
		RequestID:        ac.RequestID,
		TraceID:          optionalAuditValue(ac.TraceID),
		AgentRunID:       optionalAuditValue(ac.AgentRunID),
		ToolInvocationID: optionalAuditValue(ac.ToolInvocationID),
		Permission:       perm,
		Client:           ac.Client,
		MCPClientID:      ac.MCPClientID,
		MCPGrantID:       ac.MCPGrantID,
		ResourceType:     ac.AuditResourceType,
		ResourceID:       ac.AuditResourceID,
		Replay:           replay,
	}
	if replay && err == nil {
		rec.Summary = "replay"
	} else if err != nil {
		if ae, ok := errs.AsAppError(err); ok {
			rec.ErrorCode = ae.Code
			rec.Summary = ae.Message
		} else {
			rec.ErrorCode = errs.CodeInternal
			rec.Summary = "internal error"
		}
	} else {
		rec.Summary = ac.AuditSummary
		if rec.Summary == "" {
			rec.Summary = "ok"
		}
	}
	return rec
}

func optionalAuditValue(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func actorType(ac *auth.Context) string {
	if ac == nil {
		return "system"
	}
	if ac.Client != "" {
		switch ac.Client {
		case "agent", "job", "mcp", "system", "workflow":
			return ac.Client
		}
	}
	if ac.PrincipalID == "" {
		return "system"
	}
	return "account"
}
