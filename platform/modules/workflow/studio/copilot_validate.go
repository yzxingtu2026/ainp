package studio

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type draftNodeError struct {
	scope       *draftScope
	node, field string
	cause       error
}

func (e *draftNodeError) Error() string { return fmt.Sprintf("node %q: %v", e.node, e.cause) }

func (e *draftNodeError) Unwrap() error { return e.cause }

// ValidateDraft is the shared structural validation entry point for edit and preflight.
func ValidateDraft(g workflow.Graph, r *workflow.Registry, actions workflow.ActionSchema, lang string) error {
	return validateDraft(newScope(g), nil, r, actions, lang)
}

// Drafts may be incomplete (including an unconnected node or an unused
// branch port). Any connections and data references already present must work.
func validateDraft(s *draftScope, scope *workflow.ItemScope, r *workflow.Registry, actions workflow.ActionSchema, lang string) error {
	g := s.graph
	if scope == nil {
		if err := g.ValidateLanguage(r, lang); err != nil {
			var nodeErr *workflow.GraphNodeError
			if errors.As(err, &nodeErr) {
				local := s
				for _, id := range nodeErr.Scope {
					child, e := local.child(id)
					if e != nil {
						return err
					}
					local = child
				}
				return &draftNodeError{local, nodeErr.NodeID, "config", err}
			}
			return err
		}
	}
	if _, _, err := draftOrder(g); err != nil {
		return err
	}
	ancestors := g.Ancestors()
	parents := map[string]map[string]bool{}
	edges := map[string][]workflow.Edge{}
	for _, e := range g.Edges {
		if parents[e.Target] == nil {
			parents[e.Target] = map[string]bool{}
		}
		parents[e.Target][e.Source] = true
		edges[e.Source] = append(edges[e.Source], e)
	}
	trigger, end := false, false
	for _, n := range g.Nodes {
		fail := func(field string, err error) error { return &draftNodeError{s, n.ID, field, err} }
		if strings.HasPrefix(n.Type, "trigger.") {
			if trigger || len(parents[n.ID]) != 0 {
				return fail("to", fmt.Errorf("expected one trigger with no incoming edge"))
			}
			trigger = true
		}
		if n.Type == "end" {
			if end {
				return fail("type", fmt.Errorf("multiple end nodes"))
			}
			end = true
		}
		ports := map[string]bool{}
		targets := map[string]bool{}
		for _, e := range edges[n.ID] {
			if n.Type == "end" || n.Type == "iteration.break" || n.Type == "iteration.continue" {
				return fail("from", fmt.Errorf("terminal node has outgoing edge"))
			}
			if targets[e.Target] {
				return fail("to", fmt.Errorf("duplicate target"))
			}
			targets[e.Target] = true
			if n.Type == "branch" {
				if ports[e.SourceHandle] || e.SourceHandle != "true" && e.SourceHandle != "false" {
					return fail("handle", fmt.Errorf("invalid or duplicate branch handle"))
				}
				ports[e.SourceHandle] = true
			} else if e.SourceHandle != "" && e.SourceHandle != "default" {
				return fail("handle", fmt.Errorf("invalid source handle"))
			}
		}
		sources := ancestors[n.ID]
		if scope != nil {
			sources = parents[n.ID]
		}
		if sources == nil {
			sources = map[string]bool{}
		}
		if mapping, ok := n.Config["mapping"].(map[string]any); ok {
			for _, field := range sortedKeys(mapping) {
				if !r.AllowsArgument(n.Type, field) {
					return fail("config.mapping."+field, fmt.Errorf("unknown argument %q", field))
				}
			}
		}
		if n.Type != "trigger.action_event" {
			if err := r.ValidateBindings(g, n, sources, scope, actions, lang); err != nil {
				return fail("source", err)
			}
		}
		if n.Type == "aggregate" {
			if err := r.ValidateAggregate(g, n, sources, actions, lang); err != nil {
				return fail("source", err)
			}
		}
		if n.Type == "iteration" {
			if len(parents[n.ID]) > 1 || len(edges[n.ID]) > 1 {
				return fail("edges", workflow.IterationError(lang, "ports", n.ID))
			}
			cfg, err := workflow.ReadIteration(n)
			if err != nil {
				return fail("config", err)
			}
			if err = cfg.ValidatePaths(n, g, parents[n.ID], r, actions, lang); err != nil {
				return fail("source", err)
			}
			child, err := s.child(n.ID)
			if err != nil {
				return err
			}
			inner := r.IterationScope(g, cfg.Input, actions)
			inner.VariableDecls = cfg.Variables
			inner.VariableSchema = map[string]map[string]any{}
			for k, v := range cfg.Variables {
				inner.VariableSchema[k] = v.Schema()
			}
			if err = validateDraft(child, inner, r, actions, lang); err != nil {
				return err
			}
		}
		if n.Type == "iteration.set_variable" {
			cfg, err := workflow.ReadSetVariable(n)
			if err != nil {
				return fail("config", err)
			}
			if err = cfg.Validate(n, scope.VariableDecls, scope); err != nil {
				return fail("config", err)
			}
			if cfg.Source != "" {
				src, mapped := workflow.PathSource(cfg.Source)
				_, valid := r.ScopedPathSchema(g, cfg.Source, scope, actions)
				if !valid || mapped && !sources[src] {
					return fail("source", fmt.Errorf("invalid variable source"))
				}
			}
		}
	}
	return nil
}
