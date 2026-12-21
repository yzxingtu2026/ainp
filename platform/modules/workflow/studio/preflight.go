package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type ValidateRequest struct {
	RevisionRequest
	Mode string `json:"mode" validate:"required,oneof=draft run publish" title:"预检目标"`
}
type Diagnostic struct {
	Code string `json:"code" title:"稳定诊断编码"`
	NodeLocator
	Field      string   `json:"field" title:"图或节点字段"`
	Message    string   `json:"message" title:"诊断说明"`
	Suggestion string   `json:"suggestion" title:"下一步操作"`
	OpIndex    *int     `json:"op_index,omitempty" title:"相关编辑操作索引"`
	Candidates []string `json:"candidates,omitempty" title:"同级可用引用路径"`
}
type ValidationResult struct {
	Revision  int64        `json:"revision" title:"检查的修订号"`
	Mode      string       `json:"mode" title:"预检目标"`
	Valid     bool         `json:"valid" title:"是否通过当前目标的静态检查"`
	Errors    []Diagnostic `json:"errors" title:"阻止当前目标的错误"`
	Warnings  []Diagnostic `json:"warnings" title:"草稿待补事项"`
	Deferred  []Diagnostic `json:"deferred" title:"执行时才能确认的条件"`
	ReadyFor  []string     `json:"ready_for" title:"已检查且通过的目标"`
	Truncated bool         `json:"truncated" title:"诊断或候选已截断"`
}

func (s *Service) Validate(ctx context.Context, req ValidateRequest) (any, error) {
	target := map[string]string{"draft": "workflow.get", "run": "workflow.draft_run", "publish": "workflow.publish"}[req.Mode]
	for _, id := range []string{"workflow.get", target} {
		a, ok := s.app.Actions.Get(id)
		if !ok || !action.AllowsActor(auth.MustFromContext(ctx), a.Meta, id) {
			return nil, errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权检查此工作流")
		}
	}
	v, err := s.Get(ctx, req.CodeRequest)
	if err != nil {
		return nil, err
	}
	detail := v.(Detail)
	if detail.Revision != req.Revision {
		return nil, editConflict()
	}
	if req.Mode != "draft" && detail.Version.Status != Draft {
		report := newValidationResult(req.Revision, req.Mode)
		report.Errors = append(report.Errors, newDiagnostic(ctx, "no_draft", "", "status"))
		return report, nil
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	report, _ := s.preflight(ctx, db, detail.Workflow, detail.Version.GraphJSON, req.Mode, false)
	return report, nil
}

func newValidationResult(revision int64, mode string) ValidationResult {
	return ValidationResult{Revision: revision, Mode: mode, Errors: []Diagnostic{}, Warnings: []Diagnostic{}, Deferred: []Diagnostic{}, ReadyFor: []string{}}
}
func newDiagnostic(ctx context.Context, code, node, field string) Diagnostic {
	return Diagnostic{Code: code, NodeLocator: NodeLocator{Scope: []string{}, NodeID: node}, Field: field,
		Message:    i18n.T(i18n.FromCtx(ctx), "workflow.preflight."+code),
		Suggestion: i18n.T(i18n.FromCtx(ctx), "workflow.preflight.repair")}
}

type fieldError struct {
	field string
	cause error
}

func (e *fieldError) Error() string { return e.cause.Error() }
func (e *fieldError) Unwrap() error { return e.cause }
func locatedError(node, field string, err error) error {
	return &workflow.GraphNodeError{NodeID: node, Cause: &fieldError{field, err}}
}

var diagnosticKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]{0,63}$`)

// preflight runs the same admission checks for the candidate and for the locked
// version. Only the real entry points request server-owned agent snapshots.
func (s *Service) preflight(ctx context.Context, db tenant.TenantDatabase, w Workflow, g workflow.Graph, mode string, freeze bool) (ValidationResult, error) {
	out := newValidationResult(w.Revision, mode)
	schemas := s.visibleSchemas(ctx)
	var first error
	record := func(code string, err error) {
		if err == nil {
			return
		}
		if first == nil {
			first = err
		}
		d := s.diagnose(ctx, g, schemas, code, err, &out.Truncated)
		out.Errors = append(out.Errors, d)
	}
	if err := ValidateDraft(g, s.nodes, schemas, i18n.FromCtx(ctx)); err != nil {
		record("graph", err)
		out.normalize()
		return out, first
	}
	_, err := workflowgraph.Compile(ctx, g, s.nodes, nil, nil, schemas)
	var incomplete *workflowgraph.IncompleteTopology
	if errors.As(err, &incomplete) && mode == "draft" {
		out.Warnings = append(out.Warnings, s.diagnose(ctx, g, schemas, "graph", err, &out.Truncated))
	} else {
		record("graph", err)
	}
	record("policy", s.validateExecution(ctx, w, g, freeze))

	for _, n := range g.Nodes {
		if mode == "publish" && n.Type == "trigger.action_event" {
			_, err := s.publishedTriggerConfig(ctx, w, n)
			if err != nil {
				record("trigger", locatedError(n.ID, "config", err))
			}
		}
	}
	s.checkNodeResources(ctx, db, g, nil, nil, schemas, &out, record)
	if mode == "run" {
		record("admission", s.runAdmission(ctx))
		schema, err := g.ManualInputSchema()
		record("input", err)
		if schema != nil && len(schema.Properties) > 0 {
			out.Deferred = append(out.Deferred, newDiagnostic(ctx, "input_values", "", "input"))
		}
	}
	out.Valid = first == nil
	if out.Valid {
		out.ReadyFor = append(out.ReadyFor, mode)
	}
	out.normalize()
	return out, first
}

func (s *Service) checkNodeResources(ctx context.Context, db tenant.TenantDatabase, g workflow.Graph, scope []string, item *workflow.ItemScope, schemas workflow.ActionSchema, out *ValidationResult, record func(string, error)) {
	for _, n := range g.Nodes {
		if n.Type == "iteration" {
			cfg, err := workflow.ReadIteration(n)
			if err == nil {
				inner := s.nodes.IterationScope(g, cfg.Input, schemas)
				inner.VariableSchema = map[string]map[string]any{}
				for key, v := range cfg.Variables {
					inner.VariableSchema[key] = v.Schema()
				}
				s.checkNodeResources(ctx, db, cfg.Body(g.Sandbox, n.ID), append(slices.Clone(scope), n.ID), inner, schemas, out, record)
			}
			continue
		}
		refs, err := (workflow.Graph{Nodes: []workflow.Node{n}}).FixedMedia()
		if err == nil {
			err = s.checkFixedMedia(ctx, refs)
		}
		if err != nil {
			record("media", &workflow.GraphNodeError{Scope: scope, NodeID: n.ID, Cause: &fieldError{"config.arguments.references", err}})
		}
		var contract json.RawMessage
		var code string
		switch n.Type {
		case "action":
			id, _ := n.Config["action_id"].(string)
			a, ok := s.app.Actions.Get(id)
			if !ok || !action.AllowsActor(auth.MustFromContext(ctx), a.Meta, id) {
				continue
			}
			if a.Meta.AI != nil {
				contract = a.Meta.AI.InputSchema
			}
		case "connector.call":
			if !s.canInspectConnector(ctx) {
				record("connector", &workflow.GraphNodeError{Scope: scope, NodeID: n.ID, Cause: &fieldError{"config.capability", errs.New(errs.CodeForbidden, "无权查看连接器能力")}})
				continue
			}
			_, cap, err := connectorBinding(db, n)
			if err != nil {
				record("connector", &workflow.GraphNodeError{Scope: scope, NodeID: n.ID, Cause: &fieldError{"config.capability", err}})
				continue
			}
			contract = cap.InputSchema
		}
		if n.Type == "action" || n.Type == "connector.call" {
			dynamic, err := s.nodes.CheckStaticArguments(g, n, item, schemas, contract)
			if err != nil {
				record("arguments", &workflow.GraphNodeError{Scope: scope, NodeID: n.ID, Cause: err})
			}
			if dynamic {
				code = "dynamic"
			}
		}

		switch n.Type {
		case "connector.call", "http":
			code = "external"
		case "agent":
			code = "model"
		case "script":
			code = "dynamic"
		}
		if k, ok := workflow.MediaKindForNode(n.Type); ok {
			code = k.DeferredCode
		}
		if code != "" {
			d := newDiagnostic(ctx, code, n.ID, "config")
			d.Scope = append([]string{}, scope...)
			out.Deferred = append(out.Deferred, d)
		}
	}
}
func (s *Service) diagnose(ctx context.Context, g workflow.Graph, schemas workflow.ActionSchema, code string, err error, truncated *bool) Diagnostic {
	d := newDiagnostic(ctx, code, "", "graph_json")
	var draft *draftNodeError
	if errors.As(err, &draft) {
		d.NodeID, d.Field = draft.node, draft.field
		d.Scope = append(d.Scope, draft.scope.path...)
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if n, ok := cause.(*workflow.GraphNodeError); ok {
			if draft == nil {
				d.Scope = append(d.Scope, n.Scope...)
			}
			if n.NodeID != "" {
				d.NodeID = n.NodeID
			}
		}
	}
	var edge *workflow.GraphEdgeError
	if errors.As(err, &edge) {
		d.NodeID = edge.NodeID
		d.Field = edge.Field
	}
	var field *fieldError
	if errors.As(err, &field) {
		d.Field = field.field
	}
	var media *mediaFieldError
	if errors.As(err, &media) {
		d.NodeID = media.node
		d.Field = "config.arguments." + media.parameter
	}
	var missing *workflowgraph.IncompleteTopology
	if errors.As(err, &missing) {
		d = newDiagnostic(ctx, missing.Reason, missing.NodeID, "edges")
		d.Scope = append(d.Scope, missing.Scope...)
	}
	var check *admissionCheckError
	if errors.As(err, &check) {
		d.Code, d.Message, d.Suggestion = check.code, check.message, check.suggestion
	}
	// MediaFailure has already removed provider payloads, credentials and URLs.
	var failure *aimodelruntime.MediaFailure
	if errors.As(err, &failure) {
		d.Code = "model_parameters"
		if failure.Category == aimodelruntime.ErrorCapabilityNotSupported {
			d.Code = "model_capability"
		}
		d.Message = fmt.Sprintf(i18n.T(i18n.FromCtx(ctx), "workflow.preflight."+d.Code), failure.Model, failure.Parameter, strings.TrimSpace(failure.Size+" "+failure.Reason))
		d.Suggestion = strings.TrimSpace(failure.Suggestion + " " + failure.Recommended)
	} else if appErr, ok := errs.AsAppError(err); ok {
		switch appErr.Key() {
		case "workflow.write_disabled", "workflow.destructive_disabled", "workflow.node_risk_denied", "workflow.node_public_denied", "workflow.node_side_effect_denied":
			d.Code = "policy"
			d.Message = i18n.T(i18n.FromCtx(ctx), appErr.Key())
			d.Suggestion = i18n.T(i18n.FromCtx(ctx), "workflow.preflight.policy_fix")
		}
	}
	var binding *workflow.BindingError
	if errors.As(err, &binding) {
		if binding.Path == "" {
			d.Field = "config." + binding.Field
			return d
		}
		d.Code = "binding"
		d.Message = i18n.T(i18n.FromCtx(ctx), "workflow.preflight.binding")
		d.Field = "config." + binding.Field
		d.Candidates = s.bindingCandidates(g, d.NodeLocator, binding.Path, schemas, truncated)
	}
	return d
}

func (s *Service) bindingCandidates(g workflow.Graph, loc NodeLocator, path string, schemas workflow.ActionSchema, truncated *bool) []string {
	local, scope, err := s.inspectScope(g, loc.Scope, schemas)
	i := strings.LastIndex(path, "/")
	if err != nil || i < 0 {
		return nil
	}
	parent := path[:i]
	if source, mapped := workflow.PathSource(parent); mapped {
		reachable := local.Ancestors()[loc.NodeID][source]
		if scope != nil {
			reachable = slices.ContainsFunc(local.Edges, func(e workflow.Edge) bool { return e.Source == source && e.Target == loc.NodeID })
		}
		if !reachable {
			return nil
		}
	}
	spec, valid := s.nodes.ScopedPathSchema(local, parent, scope, schemas)
	if !valid {
		return nil
	}
	props, _ := spec["properties"].(map[string]any)
	var candidates []string
	for _, key := range sortedKeys(props) {
		candidate := parent + "/" + pointerPart(key)
		if copilotSensitive(key) || copilotURL.MatchString(candidate) {
			continue
		}
		if len(candidates) == 12 {
			*truncated = true
			break
		}
		if len(candidate) > 384 {
			*truncated = true
			continue
		}
		candidates = append(candidates, candidate)
	}
	return candidates
}

// Keep identifiers as locations only. Graph data, free-form errors and provider
// payloads never become diagnostic messages.
func (d *Diagnostic) bound(truncated *bool) {
	short := func(value string) string {
		value = copilotURL.ReplaceAllString(value, "[REDACTED]")
		if len([]rune(value)) > 128 {
			*truncated = true
			return string([]rune(value)[:128]) + "…"
		}
		return value
	}
	d.Field = short(d.Field)
	d.NodeID = short(d.NodeID)
	for i := range d.Scope {
		d.Scope[i] = short(d.Scope[i])
	}
}

func (out *ValidationResult) normalize() {
	for _, group := range []*[]Diagnostic{&out.Errors, &out.Warnings, &out.Deferred} {
		compare := func(a, b Diagnostic) int {
			if c := slices.Compare(a.Scope, b.Scope); c != 0 {
				return c
			}
			if c := strings.Compare(a.NodeID, b.NodeID); c != 0 {
				return c
			}
			if c := strings.Compare(a.Field, b.Field); c != 0 {
				return c
			}
			return strings.Compare(a.Code, b.Code)
		}
		for i := range *group {
			(*group)[i].bound(&out.Truncated)
		}
		slices.SortFunc(*group, compare)
		*group = slices.CompactFunc(*group, func(a, b Diagnostic) bool { return compare(a, b) == 0 })
		if len(*group) > 24 {
			*group = (*group)[:24]
			out.Truncated = true
		}
	}
}
