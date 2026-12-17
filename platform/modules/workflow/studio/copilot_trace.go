package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"gorm.io/gorm"
)

type RunSummary struct {
	Code       string `json:"code,omitempty" title:"工作流编码"`
	EditPath   string `json:"edit_path,omitempty" title:"运行所属工作流入口"`
	RunID      string `json:"run_id" title:"运行标识"`
	Status     string `json:"status" title:"运行状态"`
	Source     string `json:"trigger_source,omitempty" title:"触发来源"`
	VersionID  string `json:"version_id,omitempty" title:"固定版本"`
	Revision   *int64 `json:"revision,omitempty" title:"草稿修订号"`
	ElapsedMS  int64  `json:"elapsed_ms" title:"耗时毫秒"`
	FailedNode string `json:"failed_node,omitempty" title:"失败节点"`
	Error      string `json:"error,omitempty" title:"安全错误"`
	Output     any    `json:"output_json,omitempty" title:"已授权的输出"`
}
type TraceRequest struct {
	RunRequest
	Scope  string `json:"scope,omitempty" validate:"omitempty,oneof=summary detail" title:"摘要或单节点详情"`
	NodeID string `json:"node_id,omitempty" validate:"omitempty,max=128" title:"节点标识"`
	Cursor string `json:"cursor,omitempty" validate:"omitempty,uuid" title:"上页末条节点运行标识"`
	Limit  int    `json:"limit,omitempty" validate:"omitempty,min=1,max=50" title:"每页上限"`
}
type TraceNode struct {
	NodeID    string  `json:"node_id" title:"节点标识"`
	Status    string  `json:"status" title:"状态"`
	Parent    *string `json:"parent_run_id,omitempty" title:"迭代父节点运行"`
	Item      *int    `json:"item_index,omitempty" title:"迭代下标"`
	ElapsedMS int64   `json:"elapsed_ms" title:"耗时毫秒"`
	Field     string  `json:"field,omitempty" title:"错误字段"`
	Error     string  `json:"error,omitempty" title:"安全错误"`
	Retryable bool    `json:"retryable" title:"可重新授权试跑"`
	Input     any     `json:"input_json,omitempty" title:"输入"`
	Output    any     `json:"output_json,omitempty" title:"输出"`
}
type TraceResult struct {
	Nodes []TraceNode `json:"nodes" title:"节点运行历史"`
	Next  string      `json:"next_cursor,omitempty" title:"下一页游标"`
}

func (s *Service) runGetAction() action.Action {
	a := management[WorkflowRun]("run_get", "查看运行", "read", s.RunGet)
	a.Meta.AI.ExposeTool = true
	a.Meta.AI.ExclusionReason = ""
	a.Meta.AI.ToolTitle = a.Meta.Name
	a.Meta.AI.Summary = "从任务结果取 run_id，读取状态、固定版本与成功的 output_json。失败后按节点读取 workflow.run_trace。"
	a.Meta.AI.HumanDescription = a.Meta.AI.Summary
	a.Meta.AI.ResultSummary = "返回有权限的运行摘要与结果"
	a.Meta.AI.OutputSchema = action.SchemaFor[RunSummary]()
	return a
}
func (s *Service) cancelAction() action.Action {
	a := management[WorkflowRun]("run_cancel", "取消运行", "write", s.RunCancel)
	a.Meta.AI.ToolTitle = a.Meta.Name
	a.Meta.AI.ExposeTool = true
	a.Meta.AI.ExclusionReason = ""
	a.Meta.AI.AlwaysConfirm = true
	a.Meta.AI.Summary = "用户要求停止时，使用 run_id 取消排队中或执行中的工作流。外部费用可能已经发生。"
	a.Meta.AI.HumanDescription = a.Meta.AI.Summary
	a.Meta.AI.ResultSummary = "返回运行标识与取消状态"
	a.Meta.AI.OutputSchema = action.SchemaFor[RunSummary]()
	return a
}
func elapsed(start time.Time, end *time.Time) int64 {
	if end != nil {
		return max(0, end.Sub(start).Milliseconds())
	}
	return max(0, time.Since(start).Milliseconds())
}
func (s *Service) runSummary(ctx context.Context, r WorkflowRun) (RunSummary, error) {
	out := RunSummary{RunID: r.ID, Status: r.Status, Source: r.TriggerSource, VersionID: r.VersionID, Revision: r.DraftRevision, ElapsedMS: elapsed(r.StartedAt, r.FinishedAt)}
	if a, ok := s.app.Actions.Get("workflow.get"); ok && action.AllowsActor(auth.MustFromContext(ctx), a.Meta, a.ID) {
		var w Workflow
		if err := s.db.WithContext(ctx).Select("code").First(&w, "id = ?", r.WorkflowID).Error; err == nil {
			out.Code, out.EditPath = w.Code, editorPath(w.Code)
		}
	}
	if r.Status == Succeeded {
		out.Output = s.traceValue(ctx, r.OutputJSON)
	}
	if r.Status == Failed {
		out.Error = localized(ctx, "workflow.test.failed", "工作流执行失败")
		if auth.MustFromContext(ctx).HasPermission("workflow.node_run_list") {
			var nodes []WorkflowNodeRun
			err := s.db.WithContext(ctx).Select("node_id").Where("run_id=? AND status=?", r.ID, Failed).Order("finished_at ASC,id ASC").Limit(1).Find(&nodes).Error
			if err != nil {
				return out, err
			}
			if len(nodes) > 0 {
				out.FailedNode = nodes[0].NodeID
			}
		}
	}
	return out, nil
}
func (s *Service) traceValue(ctx context.Context, raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return nil
	}
	// Only a checked attachment identity may survive the general secret redactor.
	var clean func(any, int) any
	clean = func(v any, depth int) any {
		if depth > 8 {
			return nil
		}
		switch x := v.(type) {
		case map[string]any:
			safe := map[string]any{}
			if id, ok := x["attachment_id"].(string); ok && s.app.WorkflowInputAttachments != nil {
				rev, _ := x["revision"].(string)
				if rev != "" {
					info, err := s.app.WorkflowInputAttachments(ctx, id)
					if err == nil && info.AttachmentID == id && info.Revision == rev {
						safe["attachment_id"] = id
					}
				}
			}
			for k, child := range x {
				if copilotSensitive(k) {
					continue
				}
				safe[k] = clean(child, depth+1)
			}
			return safe
		case []any:
			for i := range x {
				x[i] = clean(x[i], depth+1)
			}
			return x
		default:
			return cleanCopilot(v, depth, false)
		}
	}
	out, _ := aitool.SanitizeData(clean(value, 0), 8192)
	return out
}
func (s *Service) traceAction() action.Action {
	return copilotRead[TraceResult]("run_trace", "查看运行诊断", "workflow.node_run_list", "用 run_id 读取有界节点历史；传 node_id 和 scope=detail 查看本节点输入输出、失败字段与循环轮次。按 next_cursor 翻页。", s.runTrace)
}
func (s *Service) runTrace(ctx context.Context, req TraceRequest) (any, error) {
	if req.Scope == "detail" && req.NodeID == "" {
		return nil, copilotInvalid()
	}
	if _, err := s.getRun(ctx, req.RunID); err != nil {
		return nil, err
	}
	q := s.db.WithContext(ctx).Model(&WorkflowNodeRun{}).Where("run_id=?", req.RunID)
	if req.NodeID != "" {
		q = q.Where("node_id=?", req.NodeID)
	}
	if req.Cursor != "" {
		var last WorkflowNodeRun
		if err := q.Session(&gorm.Session{}).Select("id", "started_at").First(&last, "id=?", req.Cursor).Error; err != nil {
			return nil, translateDB(err)
		}
		q = q.Where("(started_at,id) > (?,?)", last.StartedAt, last.ID)
	}
	limit := req.Limit
	if limit == 0 {
		limit = 20
	}
	var rows []WorkflowNodeRun
	fields := []string{"id", "node_id", "status", "started_at", "finished_at", "parent_run_id", "item_index", "media_failure"}
	if req.Scope == "detail" {
		fields = append(fields, "input_json", "output_json")
	}
	if err := q.Select(fields).Order("started_at ASC,id ASC").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := TraceResult{Nodes: []TraceNode{}}
	if len(rows) > limit {
		out.Next = rows[limit-1].ID
		rows = rows[:limit]
	}
	for _, r := range rows {
		n := TraceNode{NodeID: r.NodeID, Status: r.Status, Parent: r.ParentRunID, Item: r.ItemIndex, ElapsedMS: elapsed(r.StartedAt, r.FinishedAt)}
		if r.Status == Failed {
			n.Error = localized(ctx, "workflow.test.failed", "执行失败")
			if f := r.MediaFailure; f != nil {
				f.Localize(ctx)
				n.Error = f.Reason
				n.Field = f.Parameter
				n.Retryable = f.ReasonCode == "parameter" || f.ReasonCode == "size"
			}
		}
		if req.Scope == "detail" {
			n.Input = s.traceValue(ctx, r.InputJSON)
			n.Output = s.traceValue(ctx, r.OutputJSON)
		}
		out.Nodes = append(out.Nodes, n)
	}
	return out, nil
}
