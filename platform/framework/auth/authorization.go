package auth

import (
	"context"
	"errors"
)

var (
	ErrAuthorizationInvalid = errors.New("authorization identity is invalid")
	ErrAuthorizationStale   = errors.New("authorization version is stale")
)

// AuthorizationRequest contains only identity data verified from a signed token.
type AuthorizationRequest struct {
	Run           *RunBinding
	TenantID      string
	Principal     PrincipalRef
	PrincipalID   string
	SessionID     string
	Realm         Realm
	AuthVersion   uint64
	Audience      string
	ClientSurface string
}

// AuthorizationSnapshot is the current server-side authorization state.
type AuthorizationSnapshot struct {
	ActionScope   []string
	WorkflowDepth int
	TenantID      string
	Principal     PrincipalRef
	PrincipalID   string
	SessionID     string
	OrgID         string
	DeptID        string
	Roles         []string
	Permissions   []string
	AuthVersion   uint64
	Audience      string
	ClientSurface string
}

func (r AuthorizationRequest) PrincipalRef() PrincipalRef {
	if r.Principal.Valid() {
		return r.Principal
	}
	return PrincipalRef{Kind: PrincipalKindAccount, ID: r.PrincipalID}
}

// AuthorizationProvider validates identity state and loads current authorization.
// Implementations must fail closed and scope every lookup by tenant and principal.
type AuthorizationProvider interface {
	LoadAuthorization(context.Context, AuthorizationRequest) (*AuthorizationSnapshot, error)
}
