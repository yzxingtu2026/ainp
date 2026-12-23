package action

import (
	"context"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
)

// NormalizeActor fills historical Account defaults on a copy of the trusted
// AuthContext. It must not mutate the caller's context; Tool Scope compares
// the original PrincipalKind/ClientSurface across search/load/execute.
func NormalizeActor(ac *auth.Context) *auth.Context {
	if ac == nil {
		return &auth.Context{}
	}
	normalized := *ac
	if !normalized.Principal.Valid() && normalized.PrincipalID != "" {
		normalized.Principal = auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: normalized.PrincipalID}
	}
	if normalized.Authenticated && normalized.Principal.Kind == "" {
		normalized.Principal.Kind = auth.PrincipalKindAccount
	}
	if normalized.ClientSurface == "" && normalized.Principal.Kind == auth.PrincipalKindAccount {
		normalized.ClientSurface = auth.TenantConsoleSurface
	}
	return &normalized
}

// InteractiveAccount recognizes user-facing requests, including assistant calls on behalf of an account.
func InteractiveAccount(ac *auth.Context) bool {
	ac = NormalizeActor(ac)
	return ac.Authenticated && ac.TenantID != "" && ac.PrincipalID != "" && auth.NormalizeRealm(ac.Realm) == auth.RealmTenant &&
		ac.Principal.Kind == auth.PrincipalKindAccount && ac.ClientSurface == auth.TenantConsoleSurface &&
		ac.WorkflowRunID == "" && ac.WorkflowNodeRunID == "" && ac.WorkflowDepth == 0 && ac.ActionScope == nil &&
		ac.MCPClientID == "" && (ac.Client == "" || ac.Client == "web" || ac.Client == "agent")
}

// AllowsAccessSurface reports whether the current actor may see or invoke the
// Action on this realm, PrincipalKind and Client Surface. Public Actions skip
// kind/surface matching. Permission is checked separately.
func AllowsAccessSurface(ac *auth.Context, meta Metadata) bool {
	ac = NormalizeActor(ac)
	if meta.InteractiveOnly && !InteractiveAccount(ac) {
		return false
	}
	for _, permission := range meta.AdditionalPermissions {
		if !ac.HasPermission(permission) {
			return false
		}
	}
	if auth.NormalizeRealm(ac.Realm) != meta.Surface {
		return false
	}
	if meta.AccessMode() == AccessPublic {
		return true
	}
	if !ac.Authenticated {
		return false
	}
	// Run principals carry the trigger's live permissions as the only boundary;
	// per-action kind/surface declarations do not gate the run surface (#371).
	if ac.Principal.Kind == auth.PrincipalKindRun && ac.ClientSurface == auth.RunSurface {
		return true
	}
	kindAllowed := false
	for _, kind := range meta.PrincipalKinds {
		if ac.Principal.Kind == kind {
			kindAllowed = true
			break
		}
	}
	surfaceAllowed := false
	for _, surface := range meta.ClientSurfaces {
		if ac.ClientSurface == surface {
			surfaceAllowed = true
			break
		}
	}
	return kindAllowed && surfaceAllowed
}

// AllowsActor is the shared search/load/invoke gate: realm + PrincipalKind +
// ClientSurface + permission. Authenticated Actions without permission refs
// still require a matching access surface.
func AllowsActor(ac *auth.Context, meta Metadata, actionID string) bool {
	if !allowsScope(ac, meta, actionID) || !AllowsAccessSurface(ac, meta) {
		return false
	}
	if meta.AccessMode() == AccessPublic {
		return true
	}
	ac = NormalizeActor(ac)
	if !ac.Authenticated {
		return false
	}
	if meta.AccessMode() == AccessPermission && !ac.HasPermission(meta.PermissionCode(actionID)) {
		return false
	}
	return true
}

// RunSafe restricts in-process workflow extension scope and workflow agent
// candidates to delegable read-only Actions. The Run API surface is a full
// read/write projection bounded only by the trigger's live permissions (#371).
func RunSafe(meta Metadata) bool {
	ai := meta.AI
	return ai != nil && !ai.RequiresConfirmation && (ai.Risk == "low" || ai.Risk == "medium") && (ai.SideEffect == "read" || ai.SideEffect == "none") && meta.AccessMode() != AccessPublic
}

func allowsScope(ac *auth.Context, meta Metadata, id string) bool {
	if ac == nil || (ac.Principal.Kind != auth.PrincipalKindRun && ac.ActionScope == nil) {
		return true
	}
	if !slices.Contains(ac.ActionScope, id) {
		return false
	}
	return ac.Principal.Kind == auth.PrincipalKindRun || RunSafe(meta)
}

func checkInvocationScope(ctx context.Context, ac *auth.Context, a Action, nodePolicy func(context.Context, Metadata) error) error {
	if nodePolicy == nil {
		if allowsScope(ac, a.Meta, a.ID) {
			return nil
		}
	} else if ac.Authenticated && ac.Principal.Kind == auth.PrincipalKindAccount && ac.TenantID != "" && auth.NormalizeRealm(ac.Realm) == auth.RealmTenant &&
		ac.WorkflowRunID != "" && ac.WorkflowNodeRunID != "" &&
		len(ac.ActionScope) == 1 && ac.ActionScope[0] == a.ID && a.Meta.AccessMode() != AccessPublic {
		if err := nodePolicy(ctx, a.Meta); err != nil {
			return errs.Validation(err.Error())
		}
		return nil
	}
	return errs.New(errs.CodeForbidden, "action is outside the run grant")
}
