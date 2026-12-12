package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

type nodeRunner struct {
	service *Service
	run     WorkflowRun
}
type nodeFailure struct{ node, reason string }

func (e *nodeFailure) Error() string { return fmt.Sprintf("节点 %s：%s", e.node, e.reason) }

func (x *nodeRunner) inputs(n workflow.Node, parents workflow.Outputs) (json.RawMessage, error) {
	switch n.Type {
	case "trigger.manual", "trigger.action_event":
		return x.run.InputJSON, nil
	case "connector.call":
		return json.Marshal(map[string]any{"connector_code": n.Config["connector_code"], "capability": n.Config["capability"]})
	case "http":
		return json.Marshal(map[string]any{"credential_name": n.Config["credential_name"]})
	default:
		return workflow.Arguments(n, x.run.InputJSON, parents)
	}
}

func (x *nodeRunner) ExecuteNode(ctx context.Context, n workflow.Node, parents workflow.Outputs) (json.RawMessage, error) {
	var args, out json.RawMessage
	var mapErr error
	if n.Type == "branch" {
		var evaluation workflow.BranchEvaluation
		evaluation, mapErr = workflow.EvaluateBranch(n, x.run.InputJSON, parents, i18n.FromCtx(ctx))
		if mapErr == nil {
			args, mapErr = json.Marshal(evaluation)
			out = json.RawMessage(strconv.FormatBool(evaluation.Result))
		}
	} else {
		args, mapErr = x.inputs(n, parents)
		out = args
	}
	row := WorkflowNodeRun{ID: uuid.NewString(), RunID: x.run.ID, NodeID: n.ID, RunSnapshot: RunSnapshot{Status: Running, InputJSON: args, StartedAt: time.Now().UTC()}}
	db := x.service.db.WithContext(ctx)
	// Serialize node admission with cancellation. After admission only status=running
	// can be finished, so a late result cannot resurrect a cancelled node.
	resumed := false
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := dblock.LockForTenant(tx, "workflow_runs", x.run.TenantID, x.run.ID); err != nil {
			return err
		}
		var r WorkflowRun
		if err := tx.Select("id", "status", "worker_attempt").Take(&r, "id = ?", x.run.ID).Error; err != nil {
			return err
		}
		if r.Status != Running || r.WorkerAttempt != x.run.WorkerAttempt {
			return fmt.Errorf("工作流已结束")
		}
		var previous WorkflowNodeRun
		err := tx.Take(&previous, "run_id = ? AND node_id = ?", x.run.ID, n.ID).Error
		if err == nil {
			resumed = true
			row = previous
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return nil, err
	}
	switch row.Status {
	case Succeeded:
		return row.OutputJSON, nil
	case Failed, Cancelled:
		return nil, &nodeFailure{n.ID, row.Error}
	}

	extension, custom := x.service.nodes.Extension(n.Type)
	failure := mapErr
	if failure == nil && (custom || n.Type == "action") {
		out, failure = x.invoke(ctx, n, row, extension)
	}
	if failure == nil && n.Type == "script" {
		out, failure = x.script(ctx, n, row)
	}
	if failure == nil {
		switch n.Type {
		case "agent", "image.generate", "video.generate":
			out, failure = x.aiNode(ctx, n, row, resumed)
		}
	}
	if resumed && n.Type == "connector.call" {
		failure = fmt.Errorf("上次外部调用结果未知，请核对外部系统后重新运行")
	}
	if failure == nil && n.Type == "connector.call" {
		out, failure = x.connector(ctx, n, parents)
	}
	if failure == nil && n.Type == "http" {
		out, failure = x.http(ctx, n, parents)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fields := map[string]any{"status": Succeeded, "output_json": out, "finished_at": time.Now().UTC()}
	if failure != nil {
		fields["status"] = Failed
		fields["output_json"] = nil
		fields["error"] = failure.Error()
	}
	current := db.Model(&WorkflowRun{}).Select("id").Where("id = ? AND status = ? AND worker_attempt = ?", x.run.ID, Running, x.run.WorkerAttempt)
	res := db.Model(&WorkflowNodeRun{}).Where("run_id IN (?)", current).Where("id = ? AND status = ?", row.ID, Running).Updates(fields)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, fmt.Errorf("节点运行状态已变化")
	}
	if failure != nil {
		return nil, &nodeFailure{n.ID, failure.Error()}
	}
	return out, nil
}

func configInt(n workflow.Node, key string, fallback int) int {
	v, ok := n.Config[key]
	if !ok {
		return fallback
	}
	num, err := strconv.Atoi(fmt.Sprint(v))
	if err != nil {
		return -1
	}
	return num
}

func (x *nodeRunner) invoke(ctx context.Context, n workflow.Node, row WorkflowNodeRun, extension workflow.Extension) (json.RawMessage, error) {
	timeout := configInt(n, "timeout_seconds", 60)
	retries := configInt(n, "retries", 0)
	if timeout < 1 || timeout > 600 || retries < 0 || retries > 5 {
		return nil, fmt.Errorf("节点超时或重试配置超出范围")
	}
	var failure error
	for attempt := 0; attempt <= retries; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var target action.Action
		if n.Type == "action" || extension.ActionID != "" {
			var err error
			target, err = x.service.checkAction(ctx, n)
			if err != nil {
				return nil, err
			}
		}
		ac, err := x.service.actor(ctx, x.run, target)
		if err != nil {
			return nil, fmt.Errorf("触发者身份或授权已失效")
		}
		ac.WorkflowNodeRunID = row.ID
		ac.IdempotencyKey = row.ID + "-" + strconv.Itoa(attempt)
		nodeCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		raw, err := x.attempt(nodeCtx, ac, n, row.InputJSON, target, extension)
		timedOut := errors.Is(nodeCtx.Err(), context.DeadlineExceeded)
		cancel()
		if timedOut {
			failure = fmt.Errorf("动作执行超时")
			continue
		}
		if err == nil {
			return raw, nil
		}
		if appErr, ok := errs.AsAppError(err); ok && (appErr.Code == errs.CodeForbidden || appErr.Code == errs.CodeUnauthorized) {
			return nil, fmt.Errorf("触发者无权执行该动作")
		}
		if appErr, ok := errs.AsAppError(err); ok && (appErr.Code == errs.CodeValidation || appErr.Code == errs.CodeConflict) && appErr.Message != "" {
			return nil, fmt.Errorf("%s", appErr.Message)
		}
		failure = fmt.Errorf("动作执行失败")
	}
	return nil, failure
}

func (x *nodeRunner) attempt(ctx context.Context, ac *auth.Context, n workflow.Node, input json.RawMessage, target action.Action, extension workflow.Extension) (json.RawMessage, error) {
	invoke := func(args json.RawMessage) (json.RawMessage, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if target.ID == "" {
			return nil, fmt.Errorf("节点未绑定业务动作")
		}
		result, err := x.service.app.Actions.InvokeWorkflowNode(auth.WithContext(ctx, ac), target.ID, args)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return nil, errs.Validation("动作结果无法保存")
		}
		return raw, nil
	}
	if extension.Execute == nil {
		return invoke(input)
	}
	if target.ID != "" && !slices.Contains(ac.ActionScope, target.ID) {
		err := errs.New(errs.CodeForbidden, "触发者无权执行该动作")
		x.service.app.Actions.AuditRejected(auth.WithContext(ctx, ac), target.ID, err)
		return nil, err
	}
	// The callback owns the authoritative actor; the executor sees a separate view.
	actorView := *ac
	actorView.Permissions = slices.Clone(ac.Permissions)
	actorView.Roles = slices.Clone(ac.Roles)
	actorView.ActionScope = slices.Clone(ac.ActionScope)
	raw, err := extension.Execute(auth.WithContext(ctx, &actorView), n, input, invoke)
	if err != nil {
		return nil, err
	}
	if err := x.service.nodes.ValidateOutput(n.Type, raw); err != nil {
		return nil, errs.Validation(err.Error())
	}
	return raw, nil
}
