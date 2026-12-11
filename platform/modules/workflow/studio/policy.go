package studio

import (
	"context"
	"fmt"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

func (s *Service) validatePublish(ctx context.Context, w Workflow, g workflow.Graph) error {
	if _, err := workflowgraph.Compile(ctx, g, s.nodes, nil, nil); err != nil {
		return err
	}
	return s.validateExecution(ctx, w, g)
}

func (s *Service) validateExecution(ctx context.Context, w Workflow, g workflow.Graph) error {
	ac := action.NormalizeActor(auth.MustFromContext(ctx))
	if w.OwnerID != ac.PrincipalID {
		provider, _ := s.app.Principals.Get(auth.PrincipalKindAccount)
		lookup, ok := provider.(interface {
			CurrentAccountPermissions(context.Context, string) ([]string, error)
		})
		if !ok {
			return fmt.Errorf("无法校验工作流创建者的权限")
		}
		perms, err := lookup.CurrentAccountPermissions(ctx, w.OwnerID)
		if err != nil {
			return fmt.Errorf("工作流创建者不可用")
		}
		ac = &auth.Context{Realm: auth.RealmTenant, TenantID: ac.TenantID, Authenticated: true, PrincipalID: w.OwnerID, Permissions: perms, ClientSurface: auth.TenantConsoleSurface}
	}
	if err := s.validateSandbox(ac, g.Sandbox); err != nil {
		return err
	}
	for _, n := range g.Nodes {
		e, _ := s.nodes.Extension(n.Type)
		if n.Type != "action" && e.ActionID == "" {
			continue
		}
		a, err := s.checkAction(ctx, n)
		if err != nil {
			return err
		}
		if !action.AllowsActor(ac, a.Meta, a.ID) {
			return fmt.Errorf("创建者无权执行节点 %s 的动作", n.ID)
		}
	}
	return nil
}

func (s *Service) checkAction(ctx context.Context, n workflow.Node) (action.Action, error) {
	id, _ := n.Config["action_id"].(string)
	if e, ok := s.nodes.Extension(n.Type); ok {
		id = e.ActionID
	}
	a, ok := s.app.Actions.Get(id)
	if !ok {
		return a, fmt.Errorf("节点 %s 引用的动作不存在", n.ID)
	}
	if err := s.allowNodeAction(ctx, a.Meta); err != nil {
		return a, fmt.Errorf("节点 %s：%w", n.ID, err)
	}
	return a, nil
}

func (s *Service) allowNodeAction(ctx context.Context, meta action.Metadata) error {
	var policy workflow.ExecutionPolicy
	if meta.AI != nil && (meta.AI.SideEffect == "write" || meta.AI.SideEffect == "destructive") {
		var err error
		policy, err = workflow.ReadExecutionPolicy(ctx, s.app.SettingValues)
		if err != nil {
			return err
		}
	}
	return workflow.NodeAllowed(meta, policy)
}
