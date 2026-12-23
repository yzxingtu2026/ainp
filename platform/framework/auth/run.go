package auth

import (
	"context"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	PrincipalKindRun PrincipalKind = "ainp.run"
	RunSurface                     = "ainp.run-api"
	RunAudience                    = "ainp:run-api"
	RunPrefix                      = "/api/run/v1/"
	WorkflowRun                    = "workflow"
	AgentRun                       = "agent"
)

// RunBinding contains identity references only. Owner identifies the trigger
// represented by the Run. Jobless workflow credentials are for dispatch only.
type RunBinding struct {
	Type   string       `json:"type"`
	StepID string       `json:"step_id,omitempty"`
	JobID  string       `json:"job_id,omitempty"`
	Owner  PrincipalRef `json:"owner"`
}

// OnRunSurface reports requests authenticated through the dedicated run
// surface. Only run credentials reach it, including handler contexts whose
// business identity was normalized to the delegating account.
func (c *Context) OnRunSurface() bool {
	return c != nil && c.ClientSurface == RunSurface && c.Audience == RunAudience
}

func (b *RunBinding) valid() bool {
	return b != nil && b.Owner.Valid() && b.Owner.Kind != PrincipalKindRun && ((b.Type == AgentRun && b.JobID != "" && b.StepID != "") ||
		(b.Type == WorkflowRun && ((b.JobID == "" && b.StepID == "") || (b.JobID != "" && b.StepID != ""))))
}

func (s *TokenService) IssueRun(tenantID, runID string, binding RunBinding, version uint64, deadline time.Time) (string, error) {
	now := time.Now().UTC()
	if s == nil || !binding.valid() || tenantID == "" || runID == "" || version == 0 || !deadline.After(now) || deadline.Sub(now) > time.Hour+time.Minute {
		return "", ErrAuthorizationInvalid
	}
	claims := TokenClaims{TenantID: tenantID, PrincipalKind: PrincipalKindRun, ClientSurface: RunSurface, Run: &binding, Realm: RealmTenant, AuthVersion: version,
		RegisteredClaims: jwt.RegisteredClaims{Subject: runID, Issuer: s.issuer, Audience: jwt.ClaimStrings{RunAudience}, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(deadline)}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
}

// WithWorkflowCredential keeps the worker's root credential out of the
// serializable AuthContext, graph, checkpoints and queue envelopes.
type workflowCredentialKey struct{}

func WithWorkflowCredential(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, workflowCredentialKey{}, token)
}
func WorkflowCredential(ctx context.Context) string {
	token, _ := ctx.Value(workflowCredentialKey{}).(string)
	return token
}
