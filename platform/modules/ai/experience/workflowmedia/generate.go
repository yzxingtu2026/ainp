package workflowmedia

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// New binds both media nodes to the worker-local executors. Both nodes run the registered generation executor inside the workflow
// worker. Video Submit/Poll/Fetch consumes no second queue slot.
func New(settings *setting.Provider, image, video job.TaskExecutor) func(context.Context, string, string) (workflow.MediaOutput, error) {
	return func(ctx context.Context, kind, prompt string) (workflow.MediaOutput, error) {
		var out workflow.MediaOutput
		ac := auth.MustFromContext(ctx)
		if !ac.Authenticated || ac.WorkflowRunID == "" || ac.WorkflowNodeRunID == "" || strings.TrimSpace(prompt) == "" || len(prompt) > 16000 {
			return out, errors.New("生成提示词或工作流身份无效")
		}
		payload := map[string]any{"prompt": prompt}
		var run job.TaskExecutor
		var timeout time.Duration
		switch kind {
		case "image.generate":
			run, timeout = image, 300*time.Second
		case "video.generate":
			var err error
			timeout, err = aimodelruntime.VideoTaskTimeout(ctx, settings)
			if err != nil {
				return out, errors.New("视频任务超时设置不可用")
			}
			run = video
			payload["timeout_seconds"] = int(timeout / time.Second)
		default:
			return out, errors.New("未知生成组件")
		}
		ctx, cancel := context.WithTimeout(job.WithTaskID(ctx, ac.WorkflowNodeRunID), timeout)
		defer cancel()
		raw, err := json.Marshal(payload)
		if err != nil {
			return out, err
		}
		ref, _, err := run(ctx, raw, nil)
		if ctx.Err() != nil {
			return out, errors.New("媒体生成已超时或取消")
		}
		if err != nil {
			return out, errors.New("媒体生成失败，请检查模型设置及任务状态")
		}
		id, ok := strings.CutPrefix(ref, "attachment:")
		if !ok || id == "" {
			return out, errors.New("生成任务缺少附件结果")
		}
		return workflow.MediaOutput{AttachmentID: id}, nil
	}
}
