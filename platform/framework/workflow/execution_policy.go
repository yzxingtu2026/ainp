package workflow

import (
	"context"
	"errors"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

const (
	SettingExecutionPolicy = "workflow.execution_policy"
	FieldAllowWrite        = "allow_write"
	FieldAllowDestructive  = "allow_destructive"
)

type ExecutionPolicy struct {
	AllowWrite       bool
	AllowDestructive bool
}

func ReadExecutionPolicy(ctx context.Context, provider *setting.Provider) (ExecutionPolicy, error) {
	if provider == nil {
		return ExecutionPolicy{}, errors.New("工作流执行策略不可用")
	}
	eff, err := provider.GetFresh(ctx, auth.MustFromContext(ctx).TenantID, SettingExecutionPolicy)
	if err != nil {
		return ExecutionPolicy{}, errors.New("无法读取当前租户的工作流执行策略")
	}
	write, okWrite := eff.Values[FieldAllowWrite].(bool)
	raw, hasDestructive := eff.Values[FieldAllowDestructive]
	destructive, okDestructive := raw.(bool)
	if !okWrite || (hasDestructive && !okDestructive) {
		return ExecutionPolicy{}, errors.New("工作流执行策略的开关值无效")
	}
	return ExecutionPolicy{AllowWrite: write, AllowDestructive: destructive}, nil
}

// NodeAllowed checks the native node contract. Account and scope authorization are checked separately.
func NodeAllowed(meta action.Metadata, policy ExecutionPolicy) error {
	if meta.AccessMode() == action.AccessPublic {
		return errs.ValidationKey("workflow.node_public_denied", "工作流节点不能执行公开动作")
	}
	if !meta.WorkflowRiskAllowed() {
		return errs.ValidationKey("workflow.node_risk_denied", "动作风险过高或未分级，不能放入工作流节点；工作流仅支持低/中风险动作")
	}
	switch meta.AI.SideEffect {
	case "read", "none":
		return nil
	case "write", "destructive":
		if !policy.AllowWrite {
			return errs.ValidationKey("workflow.write_disabled", "请在系统设置中开启「允许工作流执行写入/更新动作」")
		}
		if meta.AI.SideEffect == "destructive" && !policy.AllowDestructive {
			return errs.ValidationKey("workflow.destructive_disabled", "请在系统设置中开启「允许工作流执行删除类动作」")
		}
		return nil
	default:
		return errs.ValidationKey("workflow.node_side_effect_denied", "工作流节点不支持此动作的副作用类型")
	}
}
