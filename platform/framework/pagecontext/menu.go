package pagecontext

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
)

type menuContext struct {
	registry *menu.Registry
	help     *menu.HelpRegistry
	actions  *action.Registry
}

// NewMenuRegistry wires the host-owned fallback and post-resolve metadata projection.
// All registries remain live so downstream modules registered later inherit it.
func NewMenuRegistry(menus *menu.Registry, help *menu.HelpRegistry, actions *action.Registry) *Registry {
	r := NewRegistry()
	r.menus = &menuContext{registry: menus, help: help, actions: actions}
	return r
}

func (m *menuContext) Resolve(ctx context.Context, envelope Envelope) (Snapshot, error) {
	if envelope.PageType != strings.ReplaceAll(envelope.RouteName, "_", ".") {
		return Snapshot{}, ErrUnknownPageType
	}
	if len(envelope.ResourceRefs) != 0 || len(envelope.UIState) != 0 {
		return Snapshot{}, fmt.Errorf("generic page context cannot validate resource state")
	}
	item, ok := m.page(ctx, envelope.RouteName, false)
	if !ok {
		return Snapshot{Warnings: []string{"page_unavailable"}}, nil
	}
	return Snapshot{SafeSummary: "Current menu " + item.ID}, nil
}

func (m *menuContext) enrich(ctx context.Context, snapshot *Snapshot, specialized bool) {
	// Help pointers always come from the host registry after resource resolution.
	snapshot.HelpRef = nil
	item, ok := m.page(ctx, snapshot.RouteName, specialized)
	if !ok {
		return
	}
	if len(snapshot.ToolHints.Capabilities)+len(snapshot.ToolHints.Tags)+len(snapshot.ToolHints.Queries) == 0 {
		snapshot.ToolHints = m.toolHints(ctx, item)
	}
	ac := auth.MustFromContext(ctx)
	if document, exists := m.help.Get(item.ID, ac.Language); exists {
		snapshot.HelpRef = &HelpRef{MenuID: document.MenuID, Version: document.Version, Locale: document.Locale, UseCases: append([]string(nil), document.UseCases...)}
		// Keep the pointer within the shared snapshot budget even when a help
		// document declares the maximum number of multibyte use cases.
		for len(snapshot.HelpRef.UseCases) > 0 {
			body, err := json.Marshal(snapshot)
			if err == nil && len(body) <= MaxBytes {
				return
			}
			snapshot.HelpRef.UseCases = snapshot.HelpRef.UseCases[:len(snapshot.HelpRef.UseCases)-1]
		}
		snapshot.HelpRef = nil
	}
}

func (m *menuContext) page(ctx context.Context, routeName string, includeDetail bool) (menu.Menu, bool) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" {
		return menu.Menu{}, false
	}
	route, ok := m.registry.ResolveRoute(routeName, ac.Realm, ac.HasPermission)
	if !ok {
		return menu.Menu{}, false
	}
	if route.BindAction != "" {
		bound, exists := m.actions.Get(route.BindAction)
		if !exists || !action.AllowsActor(ac, bound.Meta, bound.ID) {
			return menu.Menu{}, false
		}
	}
	var best menu.Menu
	for _, item := range menu.NewSearchService(m.registry).AuthorizedMenus(ac.Realm, ac.HasPermission) {
		if item.BindAction != "" {
			bound, exists := m.actions.Get(item.BindAction)
			if !exists || !action.AllowsActor(ac, bound.Meta, bound.ID) {
				continue
			}
		}
		if item.ID == route.ID {
			return item, true
		}
		// A specialized detail/editor resolver may inherit its list page's help.
		// Require the same module and a complete path-segment prefix.
		if includeDetail && route.HideInMenu && item.Module == route.Module && strings.HasPrefix(route.Path, strings.TrimRight(item.Path, "/")+"/") && len(item.Path) > len(best.Path) {
			best = item
		}
	}
	return best, best.ID != ""
}

func (m *menuContext) toolHints(ctx context.Context, item menu.Menu) ToolHints {
	ac := auth.MustFromContext(ctx)
	seed, exists := m.actions.Get(item.BindAction)
	if !exists {
		return ToolHints{}
	}
	hints := ToolHints{}
	actions := m.actions.List()
	sort.Slice(actions, func(i, j int) bool { return actions[i].ID < actions[j].ID })
	for _, candidate := range actions {
		meta := candidate.Meta
		if meta.Capability != seed.Meta.Capability || seed.Meta.PermissionGroup != "" && meta.PermissionGroup != seed.Meta.PermissionGroup || meta.AI == nil || !meta.AI.ExposeTool || !action.AllowsActor(ac, meta, candidate.ID) {
			continue
		}
		hints.Capabilities = appendHint(hints.Capabilities, meta.Capability, true)
		for _, tag := range meta.AI.Tags {
			hints.Tags = appendHint(hints.Tags, tag, true)
		}
		hints.Queries = appendHint(hints.Queries, candidate.ID, false)
	}
	return hints
}

func appendHint(values []string, value string, code bool) []string {
	if len(values) >= 8 || strings.TrimSpace(value) == "" || len(value) > 128 || code && !stableCode.MatchString(value) {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
