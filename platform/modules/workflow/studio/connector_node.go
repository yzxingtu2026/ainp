package studio

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/connector"
)

func connectorBinding(db tenant.TenantDatabase, n workflow.Node) (connectorRecord, connector.Capability, error) {
	var empty connector.Capability
	repo, err := tenant.NewTenantRepository[connectorRecord](db)
	if err != nil {
		return connectorRecord{}, empty, err
	}
	row, err := repo.First("code = ? AND enabled = ?", n.Config["connector_code"], true)
	if err != nil && !tenant.IsNotFound(err) {
		return row, empty, err
	}
	var caps []connector.Capability
	if err == nil && json.Unmarshal(row.Snapshot, &caps) == nil {
		for _, c := range caps {
			if c.Name == n.Config["capability"] && c.Fingerprint == n.Config["fingerprint"] {
				if n.Config["waive_confirmation"] != true {
					return row, empty, errs.ValidationKey("workflow.connector_confirmation", fmt.Sprintf("节点 %s 的外部调用未声明工作流内免确认", n.ID))
				}
				return row, c, nil
			}
		}
	}
	return row, empty, errs.ValidationKey("workflow.connector_stale", fmt.Sprintf("节点 %s 引用的连接器能力已失效，请重新预览并发布", n.ID))
}
func checkConnectors(db tenant.TenantDatabase, g workflow.Graph) error {
	for _, n := range g.Nodes {
		if n.Type == "iteration" {
			cfg, err := workflow.ReadIteration(n)
			if err != nil {
				return err
			}
			body := cfg.Body(g.Sandbox, n.ID)
			if err := checkConnectors(db, body); err != nil {
				return &workflow.GraphNodeError{Scope: []string{n.ID}, Cause: err}
			}
			continue
		}
		if n.Type == "connector.call" {
			if _, _, err := connectorBinding(db, n); err != nil {
				return locatedError(n.ID, "config.capability", err)
			}
		}
	}
	return nil
}
func (x *nodeRunner) connector(ctx context.Context, n workflow.Node, parents workflow.Outputs, bindings *workflow.NodeBindings) (json.RawMessage, error) {
	ac, err := x.service.triggerActor(ctx, x.run)
	if err != nil {
		return nil, fmt.Errorf("触发者身份或授权已失效")
	}
	run, ok := x.service.app.Actions.Get("workflow.run")
	if !ok || !action.AllowsActor(ac, run.Meta, run.ID) {
		return nil, fmt.Errorf("触发者无权运行工作流")
	}
	ac.Permissions = nil
	ac.Roles = nil
	ac.ActionScope = []string{}
	ctx = auth.WithContext(ctx, ac)
	db, err := x.service.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	row, cap, err := connectorBinding(db, n)
	if err != nil {
		return nil, err
	}
	raw, err := bindings.Arguments(n, x.run.InputJSON, parents, workflow.CurrentItem(ctx))
	if err != nil {
		return nil, err
	}
	args, err := cap.Arguments(raw)
	if err != nil {
		return nil, err
	}
	cred, err := x.service.resolveCredential(ctx, row.CredentialName)
	if err != nil {
		return nil, err
	}
	if row.Kind == "mcp" {
		return connector.CallMCP(ctx, row.Endpoint, cred, cap.Name, args)
	}
	if cap.Operation == nil {
		return nil, fmt.Errorf("连接器操作定义无效")
	}
	res, err := cap.Operation.Call(ctx, row.Endpoint, row.CredentialName, cred, args)
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}
