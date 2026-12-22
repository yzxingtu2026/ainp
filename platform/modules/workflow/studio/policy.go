package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func (s *Service) actionOutputSchema(id string) json.RawMessage {
	a, ok := s.app.Actions.Get(id)
	if !ok || a.Meta.AI == nil {
		return nil
	}
	return a.Meta.AI.OutputSchema
}

func (s *Service) validateExecution(ctx context.Context, w Workflow, g workflow.Graph, freeze bool) error {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	if w.OwnerID != ac.PrincipalID {
		if err := s.validateExecutionActor(ctx, ac, g, false); err != nil {
			return err
		}
		provider, _ := s.app.Principals.Get(auth.PrincipalKindAccount)
		lookup, ok := provider.(interface {
			CurrentAccountPermissions(context.Context, string) ([]string, error)
		})
		if !ok {
			return admissionCheck(ctx, "permission", "owner_permissions", nil)
		}
		perms, err := lookup.CurrentAccountPermissions(ctx, w.OwnerID)
		if err != nil {
			return admissionCheck(ctx, "permission", "owner_permissions", err)
		}
		ac = &auth.Context{Realm: auth.RealmTenant, TenantID: ac.TenantID, Authenticated: true, PrincipalID: w.OwnerID, Permissions: perms, ClientSurface: auth.TenantConsoleSurface}
	}
	return s.validateExecutionActor(ctx, ac, g, freeze)
}

// validateCallerExecution verifies that the account performing an isolated
// execution can run the selected nodes itself. Publishing still uses the
// workflow owner's permissions through validateExecution.
func (s *Service) validateCallerExecution(ctx context.Context, g workflow.Graph) error {
	return s.validateExecutionActor(ctx, action.NormalizeActor(auth.MustFromContext(ctx)), g, true)
}

// Keep the actual graph path, including the parent of an iteration body.
// Isolated debugging selects a subgraph, so resolve indexes in the full graph.
type mediaFieldError struct {
	error
	node, parent, parameter string
}

func (e *mediaFieldError) Unwrap() error { return e.error }

func graphValidation(err error, g workflow.Graph) error {
	key, field := "workflow.invalid_graph", "graph_json"
	if validation, ok := errs.AsAppError(err); ok && validation.Code == errs.CodeValidation {
		key = validation.Key()
	}
	var media *mediaFieldError
	if errors.As(err, &media) {
		nodes := g.Nodes
		if media.parent != "" {
			for i, n := range nodes {
				if n.ID == media.parent {
					cfg, readErr := workflow.ReadIteration(n)
					if readErr == nil {
						nodes = cfg.Body(g.Sandbox, n.ID).Nodes
						field += fmt.Sprintf(".nodes[%d].config.graph", i)
					}
					break
				}
			}
		}
		for i, n := range nodes {
			if n.ID == media.node {
				field += fmt.Sprintf(".nodes[%d].config.arguments.%s", i, media.parameter)
				break
			}
		}
	}
	return errs.ValidationKey(key, err.Error(), errs.FieldError{Field: field, Message: err.Error()})
}

func (s *Service) validateExecutionActor(ctx context.Context, ac *auth.Context, g workflow.Graph, freeze bool) error {
	if err := s.validateSandbox(ac, g.Sandbox); err != nil {
		if !ac.HasPermission(scriptPermission) {
			return admissionCheck(ctx, "permission", "action_permission", err, scriptPermission)
		}
		return admissionCheck(ctx, "policy", "sandbox_policy", err)
	}
	for _, n := range g.Nodes {
		if n.Type == "iteration" {
			cfg, err := workflow.ReadIteration(n)
			if err != nil {
				return err
			}
			body := cfg.Body(g.Sandbox, n.ID)
			if err := s.validateExecutionActor(ctx, ac, body, freeze); err != nil {
				if field, ok := err.(*mediaFieldError); ok {
					field.parent = n.ID
				}
				return &workflow.GraphNodeError{Scope: []string{n.ID}, Cause: err}
			}
			if !freeze {
				continue
			}
			// ReadIteration decodes a copy. Carry server-owned binding snapshots
			// back to the graph without replacing optional iteration settings.
			graph, _ := n.Config["graph"].(map[string]any)
			nodes, _ := graph["nodes"].([]any)
			for i, child := range body.Nodes {
				if child.Type == "agent" && i < len(nodes) {
					if raw, ok := nodes[i].(map[string]any); ok {
						raw["config"] = child.Config
					}
				}
			}
			continue
		}
		if !freeze && n.Type == "agent" {
			n.Config = maps.Clone(n.Config)
		}
		if err := s.validateAINode(auth.WithContext(ctx, ac), n, freeze); err != nil {
			var failure *aimodelruntime.MediaFailure
			if errors.As(err, &failure) && failure.Parameter != "" {
				if workflow.IsMediaNode(n) {
					return &mediaFieldError{error: err, node: n.ID, parameter: failure.Parameter}
				}
				field := "config." + failure.Parameter
				if failure.Parameter == "model_alias" || failure.Parameter == "references" || failure.Parameter == "message" {
					field = "config.arguments." + failure.Parameter
				}
				return locatedError(n.ID, field, err)
			}
			field := "config"
			var check *admissionCheckError
			if errors.As(err, &check) && check.field != "" {
				field = check.field
			}
			// Validation of generation parameters uses a field-prefixed domain error.
			if workflow.IsMediaNode(n) {
				prefix := strings.TrimPrefix(err.Error(), fmt.Sprintf("节点 %s：", n.ID))
				key, _, ok := strings.Cut(prefix, "：")
				if ok && diagnosticKey.MatchString(key) {
					field = "config.arguments." + key
				}
			}
			return locatedError(n.ID, field, err)
		}
		e, _ := s.nodes.Extension(n.Type)
		if n.Type != "action" && e.ActionID == "" {
			continue
		}
		a, err := s.checkAction(ctx, n)
		if err != nil {
			if e.Paid && n.Config["waive_confirmation"] != true {
				return locatedError(n.ID, "config.waive_confirmation", err)
			}
			return locatedError(n.ID, "config.action_id", err)
		}
		if !action.AllowsActor(ac, a.Meta, a.ID) {
			return locatedError(n.ID, "config.action_id", admissionCheck(ctx, "permission", "action_permission", errs.ValidationKey("workflow.node_permission_denied", "当前账号无权执行所选节点的动作"), a.Meta.PermissionCode(a.ID)))
		}
	}
	return nil
}

func (s *Service) checkAction(ctx context.Context, n workflow.Node) (action.Action, error) {
	id, _ := n.Config["action_id"].(string)
	e, custom := s.nodes.Extension(n.Type)
	if custom {
		id = e.ActionID
	}
	a, ok := s.app.Actions.Get(id)
	if !ok {
		return a, admissionCheck(ctx, "policy", "action_unavailable", nil)
	}
	if e.Paid {
		if !paidExtensionAllowed(a.Meta) {
			return a, admissionCheck(ctx, "policy", "action_unavailable", nil)
		}
		if n.Config["waive_confirmation"] != true {
			return a, admissionCheck(ctx, "policy", "paid_extension", nil)
		}
		return a, nil
	}
	if err := s.allowNodeAction(ctx, a.Meta); err != nil {
		return a, fmt.Errorf("节点 %s：%w", n.ID, err)
	}
	return a, nil
}

// A grant is installed only on the bound InvokeWorkflowNode callback after
// checkAction verified the immutable node. Nested Invoke and generic action
// nodes remain subject to their original, stricter delegation policies.
type paidExtensionGrant struct{}

func paidExtensionAllowed(meta action.Metadata) bool {
	return meta.WorkflowRiskAllowed() && meta.AccessMode() != action.AccessPublic && meta.AI.SideEffect == "paid" && meta.AI.RequiresConfirmation
}

func (s *Service) allowNodeAction(ctx context.Context, meta action.Metadata) error {
	if id, ok := ctx.Value(paidExtensionGrant{}).(string); ok && id != "" && paidExtensionAllowed(meta) {
		ac := auth.MustFromContext(ctx)
		if len(ac.ActionScope) == 1 && ac.ActionScope[0] == id {
			return nil
		}
	}
	var policy workflow.ExecutionPolicy
	if meta.AI != nil && (meta.AI.SideEffect == "write" || meta.AI.SideEffect == "destructive") {
		var err error
		policy, err = workflow.ReadExecutionPolicy(ctx, s.app.SettingValues)
		if err != nil {
			return admissionCheck(ctx, "policy", "execution_settings", err)
		}
	}
	return workflow.NodeAllowed(meta, policy)
}

// Only locally constructed, localized guidance may be projected verbatim.
// Errors from runtime implementations retain their cause for classification.
type admissionCheckError struct {
	code, field, message, suggestion string
	cause                            error
}

func (e *admissionCheckError) Error() string { return e.message }
func (e *admissionCheckError) Unwrap() error { return e.cause }
func admissionCheck(ctx context.Context, code, reason string, cause error, args ...any) *admissionCheckError {
	message := i18n.T(i18n.FromCtx(ctx), "workflow.preflight."+reason)
	if len(args) > 0 {
		message = fmt.Sprintf(message, args...)
	}
	return &admissionCheckError{code: code, message: message,
		suggestion: i18n.T(i18n.FromCtx(ctx), "workflow.preflight."+reason+"_fix"), cause: cause}
}
