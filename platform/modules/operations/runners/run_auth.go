package runners

import (
	"context"
	"errors"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
)

func (s *Service) Kind() auth.PrincipalKind { return auth.PrincipalKindRun }

func (s *Service) LoadAuthorization(ctx context.Context, req auth.AuthorizationRequest) (*auth.AuthorizationSnapshot, error) {
	b := req.Run
	if req.Realm != auth.RealmTenant || req.TenantID == "" || b == nil || !b.Owner.Valid() || b.Owner.Kind == auth.PrincipalKindRun || req.Principal.Kind != s.Kind() || req.Principal.ID == "" || req.AuthVersion == 0 || req.SessionID != "" || req.Audience != auth.RunAudience || req.ClientSurface != auth.RunSurface {
		return nil, auth.ErrAuthorizationInvalid
	}
	// The tenant comes only from the verified dedicated-audience signature.
	ac := &auth.Context{TenantID: req.TenantID, Realm: req.Realm, Authenticated: true, Principal: b.Owner, PrincipalID: b.Owner.ID, RequestID: auth.MustFromContext(ctx).RequestID}
	ctx = auth.WithContext(ctx, ac)
	fail := func(reason error) (*auth.AuthorizationSnapshot, error) {
		if s.auditor != nil {
			_ = s.auditor.Write(ctx, runAudit(ac, req.Principal.ID, *b, "operations.run_token_invalid", "failure"))
		}
		if errors.Is(reason, auth.ErrAuthorizationStale) {
			return nil, auth.ErrAuthorizationStale
		}
		return nil, auth.ErrAuthorizationInvalid
	}
	// Jobless workflow credentials may only be consumed internally by Create.
	if b.JobID == "" || b.StepID == "" {
		return fail(nil)
	}
	var row Job
	now := time.Now()
	if err := s.db.WithContext(ctx).
		Select("owner_type", "run_id", "invocation_id", "workflow_run_id", "node_run_id").
		First(&row, "id=? AND status=? AND deadline>? AND lease_expires_at>?", b.JobID, protocol.Running, now, now).Error; err != nil {
		return fail(nil)
	}
	runID, step := row.binding()
	if row.OwnerType != b.Type || runID != req.Principal.ID || step != b.StepID {
		return fail(nil)
	}
	acct, err := s.jobs.Principals.LoadAuthorization(ctx, auth.AuthorizationRequest{TenantID: req.TenantID, Realm: req.Realm, Principal: b.Owner, AuthVersion: req.AuthVersion})
	if err != nil || acct == nil || acct.TenantID != req.TenantID || acct.Principal != b.Owner {
		return fail(err)
	}
	if acct.AuthVersion != req.AuthVersion {
		return fail(auth.ErrAuthorizationStale)
	}
	ac.Permissions = acct.Permissions
	sink := s.events(b.Type)
	if sink == nil {
		return fail(nil)
	}
	owner, err := sink.ValidateJob(ctx, req.Principal.ID, b.StepID)
	if err != nil || owner.Principal != b.Owner || owner.AuthVersion != req.AuthVersion {
		return fail(err)
	}
	projection := action.ProjectRunActions(s.jobs.Actions, ac)
	return &auth.AuthorizationSnapshot{
		TenantID: req.TenantID, Principal: req.Principal, PrincipalID: req.Principal.ID,
		AuthVersion: req.AuthVersion, ClientSurface: auth.RunSurface, Audience: auth.RunAudience, WorkflowDepth: owner.WorkflowDepth,
		ActionScope: projection.IDs(), Permissions: projection.Permissions(),
	}, nil
}

func (row Job) binding() (string, string) {
	if row.OwnerType == auth.WorkflowRun {
		return row.WorkflowRunID, row.NodeRunID
	}
	return row.RunID, row.InvocationID
}

func runAudit(ac *auth.Context, runID string, b auth.RunBinding, actionID, result string) audit.Record {
	rec := audit.Record{TenantID: ac.TenantID, Realm: string(auth.RealmTenant), ActorID: runID, ActorType: b.Type, PrincipalKind: string(auth.PrincipalKindRun), OnBehalfOf: b.Owner.ID, Client: b.Type, Audience: auth.RunAudience, ClientSurface: auth.RunSurface, ActionID: actionID, ResourceType: "sandbox_job", ResourceID: b.JobID, RequestID: ac.RequestID, Result: result}
	if b.Type == auth.WorkflowRun {
		rec.WorkflowRunID = &runID
	} else {
		rec.AgentRunID = &runID
		rec.ToolInvocationID = &b.StepID
	}
	return rec
}
