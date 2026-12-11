package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// Keep the program and its JSON input in separate literal shell arguments.
// Only the selected interpreter evaluates source. Mapped data is read as JSON.
func scriptCommand(n workflow.Node, input json.RawMessage) (string, error) {
	source, _ := n.Config["source"].(string)
	if strings.TrimSpace(source) == "" || strings.ContainsRune(source, 0) || !json.Valid(input) {
		return "", fmt.Errorf("脚本源码或输入无效")
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	var prefix string
	switch n.Config["language"] {
	case "node":
		prefix = "node -e "
	case "python":
		prefix = "python3 -c "
	default:
		return "", fmt.Errorf("脚本语言无效")
	}
	cmd := "AINP_INPUT_JSON=" + quote(string(input)) + " exec " + prefix + quote(source)
	if len(cmd) > 65536 {
		return "", fmt.Errorf("脚本和映射入参超出沙箱作业大小限制")
	}
	return cmd, nil
}

func (x *nodeRunner) script(ctx context.Context, n workflow.Node, row WorkflowNodeRun) (json.RawMessage, error) {
	a := x.service.app
	if a.RunnerDirectory == nil || a.SandboxJobs == nil || a.Config == nil {
		return nil, fmt.Errorf("沙箱执行服务不可用")
	}
	ac, err := x.service.actor(ctx, x.run, action.Action{})
	if err != nil {
		return nil, fmt.Errorf("脚本执行身份已失效")
	}
	ac.WorkflowNodeRunID = row.ID
	ctx = auth.WithContext(ctx, ac)
	timeout := a.Config.SandboxRunner.JobDuration()
	seconds := configInt(n, "timeout_seconds", int(timeout/time.Second))
	if seconds < 1 || time.Duration(seconds)*time.Second > timeout {
		return nil, fmt.Errorf("脚本超时超出沙箱配置上限")
	}
	ctx, cancel := context.WithDeadline(ctx, row.StartedAt.Add(time.Duration(seconds)*time.Second))
	defer cancel()
	command, err := scriptCommand(n, row.InputJSON)
	if err != nil {
		return nil, err
	}
	online, err := a.RunnerDirectory.OnlineRunners(ctx, ac.TenantID)
	if err != nil {
		return nil, fmt.Errorf("无法查询租户运行器")
	}
	sort.Slice(online, func(i, j int) bool { return online[i].ID < online[j].ID })
	name, _ := n.Config["runner_name"].(string)
	var runnerID string
	for _, r := range online {
		if name == "" || r.Name == name {
			runnerID = r.ID
			break
		}
	}
	if runnerID == "" {
		return nil, fmt.Errorf("租户没有匹配的在线运行器")
	}
	receipt, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: runnerID, WorkflowRunID: x.run.ID, NodeRunID: row.ID, Command: command, Timeout: time.Duration(seconds) * time.Second})
	if err != nil {
		return nil, fmt.Errorf("沙箱作业派发失败")
	}
	result, err := a.SandboxJobs.Wait(ctx, receipt.ID)
	if ctx.Err() != nil || result.FailureCategory == protocol.JobTimeout {
		return nil, fmt.Errorf("沙箱脚本超时或已取消")
	}
	if err != nil || result.Status != protocol.Completed || result.ExitCode == nil || *result.ExitCode != 0 {
		return nil, fmt.Errorf("沙箱脚本执行失败")
	}
	if json.Valid([]byte(result.Stdout)) {
		return json.RawMessage(result.Stdout), nil
	}
	return json.Marshal(result.Stdout)
}
