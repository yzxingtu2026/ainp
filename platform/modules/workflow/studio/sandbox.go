package studio

import (
	"context"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

const scriptPermission = "workflow.script_execute"
const sandboxEvent = "workflow.sandbox_event.v1"

func (s *Service) validateSandbox(ac *auth.Context, grant *workflow.SandboxGrant) error {
	if grant == nil {
		return nil
	}
	if !ac.HasPermission(scriptPermission) {
		return errs.New(errs.CodeForbidden, "缺少工作流脚本执行权限")
	}
	for _, id := range grant.Actions {
		a, ok := s.app.Actions.Get(id)
		if !ok || !action.RunSafe(a.Meta) || !slices.Contains(a.Meta.PrincipalKinds, auth.PrincipalKindRun) || !slices.Contains(a.Meta.ClientSurfaces, auth.RunSurface) || !action.AllowsActor(ac, a.Meta, id) {
			return errs.New(errs.CodeForbidden, "沙箱授权包含不可用或需确认的动作")
		}
	}
	return nil
}

func (s *Service) currentOwner(ctx context.Context, id string) (*auth.AuthorizationSnapshot, error) {
	p, _ := s.app.Principals.Get(auth.PrincipalKindAccount)
	lookup, ok := p.(interface {
		CurrentAccountAuthorization(context.Context, string) (*auth.AuthorizationSnapshot, error)
	})
	if !ok {
		return nil, auth.ErrAuthorizationInvalid
	}
	snap, err := lookup.CurrentAccountAuthorization(ctx, id)
	if err != nil {
		return nil, err
	}
	if snap == nil || snap.TenantID != auth.MustFromContext(ctx).TenantID || snap.Principal != (auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: id}) || snap.AuthVersion == 0 {
		return nil, auth.ErrAuthorizationInvalid
	}
	return snap, nil
}

func (s *Service) ValidateJob(ctx context.Context, runID, nodeID string) (protocol.JobOwner, error) {
	var result protocol.JobOwner
	r, err := s.getRun(ctx, runID)
	if err != nil {
		return result, err
	}
	if r.Status != Running {
		return result, auth.ErrAuthorizationInvalid
	}
	var w Workflow
	var version WorkflowVersion
	db := s.db.WithContext(ctx)
	if err = db.First(&w, "id = ?", r.WorkflowID).Error; err != nil {
		return result, err
	}
	if err = db.First(&version, "id = ? AND workflow_id = ?", r.VersionID, w.ID).Error; err != nil {
		return result, err
	}
	if isDebugSource(r.TriggerSource) {
		if r.GraphSnapshot == nil {
			return result, auth.ErrAuthorizationInvalid
		}
		version.GraphJSON = *r.GraphSnapshot
	} else if version.Status != Published {
		return result, auth.ErrAuthorizationInvalid
	}
	grant := nodeDebugGraph(version.GraphJSON, r.NodeDebugSnapshot).Sandbox
	if grant == nil {
		return result, auth.ErrAuthorizationInvalid
	}
	if nodeID != "" {
		var node WorkflowNodeRun
		if err = db.First(&node, "id = ? AND run_id = ? AND status = ?", nodeID, runID, Running).Error; err != nil {
			return result, auth.ErrAuthorizationInvalid
		}
		if node.ParentRunID != nil {
			var parent WorkflowNodeRun
			if err = db.First(&parent, "id = ? AND run_id = ? AND status = ?", *node.ParentRunID, runID, Running).Error; err != nil {
				return result, auth.ErrAuthorizationInvalid
			}
			node = parent
		}
		if !slices.Contains(grant.Nodes, node.NodeID) {
			return result, auth.ErrAuthorizationInvalid
		}
	}
	owner, err := s.currentOwner(ctx, w.OwnerID)
	if err != nil || owner.AuthVersion != r.OwnerAuthVersion {
		return result, auth.ErrAuthorizationInvalid
	}
	trigger, err := s.triggerActor(ctx, r)
	if err != nil || s.validateSandbox(trigger, grant) != nil {
		return result, auth.ErrAuthorizationInvalid
	}
	ownerActor := &auth.Context{Realm: auth.RealmTenant, Authenticated: true, Principal: owner.Principal, PrincipalID: w.OwnerID, ClientSurface: auth.TenantConsoleSurface, Permissions: owner.Permissions}
	if err = s.validateSandbox(ownerActor, grant); err != nil {
		return result, err
	}
	return protocol.JobOwner{UserID: w.OwnerID, Principal: owner.Principal, AuthVersion: owner.AuthVersion, ActionIDs: grant.Actions, EnvGrantKey: "workflow:" + w.ID, WorkflowDepth: r.Depth}, nil
}

// The sandbox job delivery cursor and this outbox insert share a transaction.
func (s *Service) DeliverJobEvent(ctx context.Context, event protocol.Event) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return s.DeliverJobEventTx(ctx, tx, event) })
}

func (s *Service) DeliverJobEventTx(ctx context.Context, tx *gorm.DB, event protocol.Event) error {
	if s.app.Outbox == nil || s.app.Outbox.Writer == nil {
		return errs.New(errs.CodeConflict, "工作流事件服务不可用")
	}
	_, err := s.app.Outbox.Writer.Append(ctx, tx, outbox.AppendInput{EventType: sandboxEvent, AggregateType: "workflow_run", AggregateID: event.WorkflowRunID, Payload: event})
	return err
}

func (s *Service) actor(ctx context.Context, r WorkflowRun, target action.Action) (*auth.Context, error) {
	trigger, err := s.triggerActor(ctx, r)
	if err != nil {
		return nil, err
	}
	var w Workflow
	if err = s.db.WithContext(ctx).First(&w, "id=?", r.WorkflowID).Error; err != nil {
		return nil, err
	}
	owner, err := s.currentOwner(ctx, w.OwnerID)
	if err != nil {
		return nil, err
	}
	if r.OwnerAuthVersion != 0 && owner.AuthVersion != r.OwnerAuthVersion {
		return nil, auth.ErrAuthorizationInvalid
	}

	// The compiler resolved this target from the immutable version. Extensions
	// may invoke only their own declared Action, including nested Invoke calls.
	scope := []string{}
	perms := []string{}
	ownerActor := &auth.Context{Authenticated: true, Realm: auth.RealmTenant, Principal: owner.Principal, PrincipalID: owner.PrincipalID, ClientSurface: auth.TenantConsoleSurface, Permissions: owner.Permissions}
	if target.ID != "" && action.AllowsActor(ownerActor, target.Meta, target.ID) && action.AllowsActor(trigger, target.Meta, target.ID) {
		scope = append(scope, target.ID)
		if target.Meta.AccessMode() == action.AccessPermission {
			perms = append(perms, target.Meta.PermissionCode(target.ID))
		}
	}
	trigger.ActionScope = scope
	trigger.OnBehalfOf = w.OwnerID
	trigger.Roles = nil
	trigger.Permissions = perms
	return trigger, nil
}

func (s *Service) auditRoot(ctx context.Context, r WorkflowRun, owner, actionID string) error {
	if s.app.Auditor == nil {
		return auth.ErrAuthorizationInvalid
	}
	return s.app.Auditor.Write(ctx, rootTokenAudit(ctx, r, owner, actionID))
}
func rootTokenAudit(ctx context.Context, r WorkflowRun, owner, actionID string) audit.Record {
	return audit.Record{TenantID: r.TenantID, Realm: string(auth.RealmTenant), ActorID: r.ID, ActorType: auth.WorkflowRun, PrincipalKind: string(auth.PrincipalKindRun), ClientSurface: auth.RunSurface, Audience: auth.RunAudience, OnBehalfOf: owner, WorkflowRunID: &r.ID, ActionID: actionID, ResourceType: "workflow_run", ResourceID: r.ID, Result: "success", RequestID: auth.MustFromContext(ctx).RequestID}
}
