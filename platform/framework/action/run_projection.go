package action

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

// RunAction exposes only the public input contract of a callable Action.
type RunAction struct {
	ID                    string          `json:"id"`
	Title                 string          `json:"title"`
	Description           string          `json:"description"`
	InputSchema           json.RawMessage `json:"input_schema"`
	PermissionCode        string          `json:"permission_code"`
	Risk                  string          `json:"risk"`
	SideEffect            string          `json:"side_effect"`
	additionalPermissions []string
}

type RunProjection []RunAction

// ProjectRunActions evaluates the delegated surface against the trigger's
// current permissions. A request that already represents a Run must also
// respect the scope resolved by its authorization provider.
func ProjectRunActions(registry *Registry, ac *auth.Context) RunProjection {
	out := RunProjection{}
	if registry == nil || ac == nil || !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" || auth.NormalizeRealm(ac.Realm) != auth.RealmTenant {
		return out
	}
	actor := *ac
	actor.Principal = auth.PrincipalRef{Kind: auth.PrincipalKindRun, ID: ac.PrincipalID}
	actor.ClientSurface = auth.RunSurface
	for id, a := range registry.items {
		m := a.Meta
		if !RunSafe(m) || !AllowsAccessSurface(&actor, m) {
			continue
		}
		if ac.Principal.Kind == auth.PrincipalKindRun && !slices.Contains(ac.ActionScope, id) {
			continue
		}
		permission := ""
		if m.AccessMode() == AccessPermission {
			permission = m.PermissionCode(id)
			if !actor.HasPermission(permission) {
				continue
			}
		}
		out = append(out, RunAction{
			ID: id, Title: runText(ac.Language, m.NameKey, m.Name),
			Description: runText(ac.Language, m.DescriptionKey, m.Description),
			InputSchema: m.AI.InputSchema, Risk: m.AI.Risk, SideEffect: m.AI.SideEffect,
			PermissionCode: permission, additionalPermissions: m.AdditionalPermissions,
		})
	}
	slices.SortFunc(out, func(a, b RunAction) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func runText(lang, key, fallback string) string {
	if key != "" {
		if localized := i18n.T(lang, key); localized != key {
			return localized
		}
	}
	return fallback
}

func (p RunProjection) IDs() []string {
	ids := make([]string, 0, len(p))
	for _, item := range p {
		ids = append(ids, item.ID)
	}
	return ids
}

// Permissions returns only the codes needed by the projected Actions,
// including their additional access checks. Never pass through an admin "*".
func (p RunProjection) Permissions() []string {
	var codes []string
	for _, item := range p {
		if item.PermissionCode != "" {
			codes = append(codes, item.PermissionCode)
		}
		codes = append(codes, item.additionalPermissions...)
	}
	slices.Sort(codes)
	return slices.Compact(codes)
}
