package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type graphImpact struct {
	Added, Changed, Removed int
	Writes, External        []string
	ConnectorRevisions      map[string]int64
}

func graphNodes(g workflow.Graph, prefix string, nodes map[string]workflow.Node) error {
	for _, n := range g.Nodes {
		path := prefix + "/" + pointerPart(n.ID)
		nodes[path] = n
		if n.Type == "iteration" {
			cfg, err := workflow.ReadIteration(n)
			if err != nil {
				return err
			}
			if err := graphNodes(cfg.Body(g.Sandbox, n.ID), path, nodes); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *Service) deploymentGraphImpact(tx tenant.TenantDatabase, online, target workflow.Graph, publish, admit bool) (graphImpact, error) {
	var out graphImpact
	before, after := map[string]workflow.Node{}, map[string]workflow.Node{}
	if err := graphNodes(online, "", before); err != nil {
		return out, err
	}
	if err := graphNodes(target, "", after); err != nil {
		return out, err
	}
	for path, n := range after {
		if publish {
			old, exists := before[path]
			if !exists {
				out.Added++
			} else if !reflect.DeepEqual(old, n) {
				out.Changed++
			}
			delete(before, path)
		}
		id, _ := n.Config["action_id"].(string)
		if e, ok := s.nodes.Extension(n.Type); ok {
			id = e.ActionID
			if id == "" && admit {
				return out, errs.ValidationKey("workflow.deploy.unknown_effect", "无法核实扩展节点的影响")
			}
		}
		if n.Type == "action" || id != "" && n.Type != "trigger.action_event" {
			if a, ok := s.app.Actions.Get(id); ok && a.Meta.AI != nil {
				switch a.Meta.AI.SideEffect {
				case "external", "paid":
					out.External = append(out.External, id)
				case "write", "destructive":
					out.Writes = append(out.Writes, id)
				}
			}
		}
		if workflow.IsMediaNode(n) {
			out.External = append(out.External, n.Type)
		}
		switch n.Type {
		case "connector.call":
			out.External = append(out.External, n.Type)
			if admit {
				row, cap, err := connectorBinding(tx, n)
				if err != nil {
					return out, err
				}
				if out.ConnectorRevisions == nil {
					out.ConnectorRevisions = map[string]int64{}
				}
				out.ConnectorRevisions[row.ID] = row.Revision
				if cap.SideEffect != "read" && cap.SideEffect != "none" {
					out.Writes = append(out.Writes, n.Type)
				}
			}
		case "http":
			method, _ := n.Config["method"].(string)
			out.External = append(out.External, n.Type+" "+method)
			if method != "GET" && method != "HEAD" {
				out.Writes = append(out.Writes, n.Type+" "+method)
			}
		case "agent", "script":
			out.External = append(out.External, n.Type)
		}
	}
	if publish {
		out.Removed = len(before)
	}
	slices.Sort(out.Writes)
	slices.Sort(out.External)
	return out, nil
}

func (s *Service) deploymentConfirmation(ctx context.Context, r aitool.ConfirmationPresentationRequest) (aitool.ConfirmationPresentation, error) {
	var card aitool.ConfirmationPresentation
	if err := aitool.ValidateArguments(r.Definition.InputSchema, r.Arguments); err != nil {
		return card, err
	}
	var input SetEnabledRequest
	if err := json.Unmarshal(r.Arguments, &input); err != nil {
		return card, err
	}
	if err := input.CodeRequest.Validate(ctx); err != nil {
		return card, err
	}
	if deployAction(input.Enabled) != r.Definition.RuntimeRef || !r.Definition.VisibleToActor(auth.MustFromContext(ctx)) {
		return card, errs.NewKey(errs.CodeForbidden, "common.forbidden", "无权核对发布影响")
	}
	if err := s.authorizeDeployment(ctx, input.Enabled); err != nil {
		return card, err
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return card, err
	}
	err = db.Transaction(func(tx tenant.TenantDatabase) error {
		w, err := workflowByCode(tx, input.Code)
		if err != nil {
			return err
		}
		if w.Revision != input.Revision {
			return editConflict()
		}
		p, err := s.planDeployment(ctx, tx, w, input.RevisionRequest, input.Enabled)
		if err != nil {
			return err
		}
		// All graph and trigger changes advance the parent revision.
		current, err := workflowByCode(tx, input.Code)
		if err != nil {
			return err
		}
		if current.ID != w.ID || current.Revision != w.Revision {
			return editConflict()
		}
		card, err = p.card(ctx, r.Definition, w, input.Enabled)
		return err
	})
	return card, err
}

func (p deploymentPlan) card(ctx context.Context, d aitool.Definition, w Workflow, enabled *bool) (aitool.ConfirmationPresentation, error) {
	var missingText bool
	text := func(key string) string {
		value := localized(ctx, "workflow.deploy."+key, "")
		if value == "" {
			missingText = true
		}
		return value
	}
	key := "publish_stopped"
	if enabled != nil {
		key = "stop"
		if *enabled {
			key = "start"
		}
	} else if p.afterEnabled {
		key = "publish_live"
	}
	c := aitool.ConfirmationPresentation{Tool: aitool.PresentationFor(d), ImpactHash: p.hash, Summary: fmt.Sprintf(text(key), w.Code, w.Revision, p.target.Number)}
	add := func(key, value string) {
		c.Details = append(c.Details, aitool.ConfirmationPresentationDetail{Label: text(key), Value: value})
	}
	state := func(v bool) string {
		if v {
			return text("on")
		}
		return text("off")
	}
	add("versions", fmt.Sprintf(text("versions_value"), p.online.Number, p.edit.Number, p.edit.Status))
	add("switch", state(w.Enabled)+" → "+state(p.afterEnabled))
	add("nodes", fmt.Sprintf("+%d / ~%d / −%d", p.effects.Added, p.effects.Changed, p.effects.Removed))
	list := func(items []string) string {
		if len(items) == 0 {
			return text("none")
		}
		return strings.Join(slices.Compact(slices.Clone(items)), ", ")
	}
	add("writes", list(p.effects.Writes))
	add("external", list(p.effects.External))
	add("test", text(p.test))
	old := make([]string, 0, len(p.bindings))
	for _, b := range p.bindings {
		old = append(old, b.ActionID+" ("+state(b.Enabled)+")")
	}
	if len(old) == 0 {
		add("existing", text("none"))
	} else {
		add("existing", strings.Join(old, ", "))
	}
	if enabled != nil {
		add("bindings", text("keep"))
	} else if p.event == nil {
		add("bindings", fmt.Sprintf(text("remove"), len(old)))
	} else {
		effect := "create"
		if len(old) > 0 {
			effect = "refresh"
			if !p.bindings[0].Enabled {
				effect = "reactivate"
			}
		}
		add("bindings", fmt.Sprintf(text(effect), p.event.ActionID, max(0, len(old)-1)))
		cfg := p.event
		add("conditions", fmt.Sprintf(text("conditions_value"), len(cfg.Filters), len(cfg.Mapping), state(cfg.AllowWorkflow)))
		if len(p.bindings) > 0 && !reflect.DeepEqual(p.bindings[0].Config, *cfg) {
			add("config_change", text("config_replaced"))
		}
	}
	if missingText {
		return aitool.ConfirmationPresentation{}, errs.NewKey(errs.CodeConflict, "workflow.deploy.preview_unavailable", "确认卡文案不可用，请在编辑器核对")
	}
	return c, nil
}
