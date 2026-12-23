package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

type DraftCreateRequest struct {
	CodeRequest
	Name        string `json:"name" validate:"required,max=200" title:"工作流名称"`
	Description string `json:"description,omitempty" validate:"omitempty,max=4000" title:"说明"`
}
type DraftCreated struct {
	ID       string `json:"id" title:"工作流标识"`
	Code     string `json:"code" title:"工作流编码"`
	Revision int64  `json:"revision" title:"编辑修订号"`
	EditPath string `json:"edit_path" title:"编辑器入口"`
}
type ApplyRequest struct {
	RevisionRequest
	Operations []DraftOperation `json:"operations" validate:"required,min=1,max=64" title:"按顺序应用的编辑操作"`
	DryRun     bool             `json:"dry_run,omitempty" validate:"omitempty" title:"只预览变更"`
	AutoLayout string           `json:"auto_layout,omitempty" validate:"omitempty,oneof=new all" title:"仅放置新增节点（默认）或整理全图"`
	Validate   string           `json:"validate,omitempty" validate:"omitempty,oneof=basic" title:"草稿基础校验级别"`
}
type ApplyResult struct {
	Code        string                 `json:"code" title:"工作流编码"`
	Revision    int64                  `json:"revision" title:"当前修订号"`
	Aliases     map[string]NodeLocator `json:"aliases" title:"本批新增别名与作用域"`
	Summary     EditSummary            `json:"summary" title:"变更摘要"`
	Diagnostics []string               `json:"diagnostics" title:"基础校验诊断"`
	Validation  string                 `json:"validation" title:"已完成的校验级别"`
	Preflight   ValidationResult       `json:"preflight" title:"候选图的草稿预检"`
	DryRun      bool                   `json:"dry_run" title:"是否仅预览"`
	EditPath    string                 `json:"edit_path" title:"编辑器入口"`
}

func editorPath(code string) string { return "/ai/workflows/" + code + "/edit" }
func copilotWrite(a action.Action, summary, result string) action.Action {
	a.Meta.InteractiveOnly = true
	a.Meta.WorkflowExcluded = true
	ai := a.Meta.AI
	ai.ExposeTool = true
	ai.ExclusionReason = ""
	ai.ToolTitle = a.Meta.Name
	ai.Summary = summary
	ai.HumanDescription = summary
	ai.ResultSummary = result
	ai.Tags = []string{"工作流", "草稿", "编排", "workflow"}
	return a
}
func (s *Service) createDraftAction() action.Action {
	a := copilotWrite(management[DraftCreated]("create", "创建工作流", "write", func(ctx context.Context, req DraftCreateRequest) (any, error) {
		out, err := s.Create(ctx, CreateRequest{CodeRequest: req.CodeRequest, Name: req.Name, Description: req.Description})
		if err != nil {
			return nil, err
		}
		detail := out.(Detail)
		return DraftCreated{detail.ID, detail.Code, detail.Revision, editorPath(detail.Code)}, nil
	}), "按用户提供的 code、name 和可选 description 创建停用的空草稿。获取 revision 后调用 workflow.apply 编排。", "返回 code、revision 与编辑入口")
	a.Meta.AI.Operation = action.AIOperationCreate
	a.Meta.AI.Batch = &action.AIBatchMeta{Mode: action.AIBatchSingleOnly, Reason: action.AIBatchReasonDomainSingleItem}
	toolCreate := a.Handler
	editorCreate := action.JSON(s.Create)
	a.Handler = func(ctx context.Context, raw json.RawMessage) (any, error) {
		ac := auth.MustFromContext(ctx)
		if ac.ToolInvocationID != "" || ac.AgentRunID != "" || ac.Client == "agent" {
			return toolCreate(ctx, raw)
		}
		return editorCreate(ctx, raw)
	}
	return a
}
func (s *Service) applyAction() action.Action {
	a := copilotWrite(management[ApplyResult]("apply", "批量编辑工作流草稿", "write", s.Apply), "使用 workflow.inspect 的 code、revision 和目录发现的配置。一次提交有序 operations，可引用前面创建的 alias。dry_run 仅预览，auto_layout=all 显式重新布局；校验失败按索引修正，冲突重新 inspect。编写 script 前用 workflow.catalog_describe 查询 script 的 ainp_io 导入与 output_schema 约定，不要假设已注入全局变量。", "返回修订号、别名、变更计数、基础校验诊断和编辑入口")
	a.Meta.Permission = "workflow.update"
	a.Meta.AdditionalPermissions = []string{"workflow.get"}
	a.Meta.Idempotency.Mode = "required"
	a.Meta.AI.InputSchema = applyInputSchema()
	a.IsPreview = func(raw json.RawMessage) bool {
		var mode struct {
			DryRun bool `json:"dry_run"`
		}
		return json.Unmarshal(raw, &mode) == nil && mode.DryRun
	}
	a.Meta.CompletionFields = action.CompletionFields{Resource: true, Input: []string{"code"}, Output: []string{"revision"}}
	return a
}
func (s *Service) Apply(ctx context.Context, req ApplyRequest) (any, error) {
	value, err := s.Get(ctx, req.CodeRequest)
	if err != nil {
		return nil, err
	}
	detail := value.(Detail)
	if req.Revision != detail.Revision {
		return nil, editConflict()
	}
	schemas := s.visibleSchemas(ctx)
	edit, err := EditDraft(detail.Version.GraphJSON, req, s.nodes, schemas, i18n.FromCtx(ctx))
	if err != nil {
		return nil, err
	}
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	report, _ := s.preflight(ctx, db, detail.Workflow, edit.Graph, "draft", false)
	edit.locateOperations(&report)
	if !report.Valid {
		d := report.Errors[0]
		if d.OpIndex != nil {
			d.Field = fmt.Sprintf("operations[%d].%s", *d.OpIndex, d.Field)
		}
		return nil, errs.WithSafeDetails(errs.ValidationKey("workflow.copilot.edit_invalid", d.Message+" "+d.Suggestion, errs.FieldError{Field: d.Field, Message: d.Message + " " + d.Suggestion}), errs.SafeDetails{Field: d.Field, Reason: d.Code + " " + d.NodeID, RefreshAction: "workflow.inspect"})
	}
	result := ApplyResult{Preflight: report, Code: req.Code, Revision: req.Revision, Aliases: edit.Aliases, Summary: edit.Summary, Diagnostics: []string{}, Validation: "basic", DryRun: req.DryRun, EditPath: editorPath(req.Code)}
	if req.DryRun {
		return result, nil
	}
	req.expectedID = detail.ID
	_, err = s.Update(ctx, UpdateRequest{RevisionRequest: req.RevisionRequest, Name: edit.Name, Description: edit.Description, Graph: &edit.Graph})
	if err != nil {
		if e, ok := errs.AsAppError(err); ok && e.Code == errs.CodeRevisionConflict {
			return nil, editConflict()
		}
		return nil, err
	}
	result.Revision++
	result.Preflight.Revision = result.Revision
	return result, nil
}
func editConflict() error {
	return errs.WithSafeDetails(errs.NewKey(errs.CodeRevisionConflict, "common.revision_conflict", "工作流已修改，请重新检查草稿"), errs.SafeDetails{RefreshAction: "workflow.inspect", RefreshRecommended: true})
}

func draftConfirmation(ctx context.Context, req aitool.ConfirmationPresentationRequest) (aitool.ConfirmationPresentation, error) {
	var input struct {
		Code       string           `json:"code"`
		Revision   int64            `json:"revision"`
		DryRun     bool             `json:"dry_run"`
		Operations []DraftOperation `json:"operations"`
	}
	if err := json.Unmarshal(req.Arguments, &input); err != nil {
		return aitool.ConfirmationPresentation{}, err
	}
	if !workflowCode.MatchString(input.Code) {
		return aitool.ConfirmationPresentation{}, fmt.Errorf("invalid code")
	}
	out := aitool.ConfirmationPresentation{Tool: aitool.PresentationFor(req.Definition)}
	if req.Definition.RuntimeRef == "workflow.create" {
		out.Summary = fmt.Sprintf(localized(ctx, "workflow.copilot.confirm_create", "创建停用草稿 %s"), input.Code)
		return out, nil
	}
	ops := make([]string, 0, len(input.Operations))
	for _, op := range input.Operations {
		if _, ok := operationFields[op.Op]; !ok {
			return out, fmt.Errorf("unknown operation")
		}
		ops = append(ops, op.Op)
	}
	preview := aitool.SummarizeBatchForConfirmation(ops, 0)
	key, fallback := "workflow.copilot.confirm_save", "保存 %s（修订 %d）的 %d 项编辑"
	if input.DryRun {
		key, fallback = "workflow.copilot.confirm_preview", "预览 %s（修订 %d）的 %d 项编辑"
	}
	out.Summary = fmt.Sprintf(localized(ctx, key, fallback), input.Code, input.Revision, preview.Total)
	out.Details = []aitool.ConfirmationPresentationDetail{{Label: localized(ctx, "workflow.copilot.operations", "操作"), Value: strings.Join(preview.Items, ", ")}}
	if preview.Omitted > 0 {
		out.Details = append(out.Details, aitool.ConfirmationPresentationDetail{Label: localized(ctx, "workflow.copilot.omitted", "省略的操作数"), Value: fmt.Sprint(preview.Omitted)})
	}
	return out, nil
}
