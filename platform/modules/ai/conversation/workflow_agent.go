package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

type workflowAgentVersion struct {
	agent        agentpkg.Agent
	version      agentpkg.AgentVersion
	tools        []string
	sources      []string
	capabilities []string
}

func (s *AgentRuntimeService) workflowVersion(ctx context.Context, code string, number int) (workflowAgentVersion, error) {
	var spec workflowAgentVersion
	ac, err := runActor(ctx)
	if err != nil {
		return spec, err
	}
	db := s.db.WithContext(ctx)
	spec.agent, spec.version, err = agentpkg.ResolveWorkflowVersion(ctx, db, code, number, ac.PrincipalID)
	if err != nil {
		return spec, errors.New("智能体发布版本不可用")
	}
	if s.tools == nil {
		return spec, errors.New("工具服务不可用")
	}
	registry := s.tools.Registry()
	if err := registry.Refresh(ctx); err != nil {
		return spec, errors.New("无法校验智能体工具")
	}
	bindings, err := agentpkg.ListEnabledToolBindings(ctx, db, spec.agent.ID)
	if err != nil {
		return spec, errors.New("无法读取智能体工具绑定")
	}
	for _, b := range bindings {
		d, ok := registry.Get(b.ToolID)
		if !ok || !workflowToolAllowed(d) || !registry.AllowsPersistedBinding(b.ToolID) {
			return spec, errors.New("工作流智能体绑定了不可用、高风险或需确认的工具")
		}
		spec.tools = append(spec.tools, b.ToolID)
	}
	if spec.agent.ContractKey != "" {
		if s.contracts == nil {
			return spec, errors.New("智能体契约不可用")
		}
		contract, ok := s.contracts.Get(spec.agent.ContractKey, spec.agent.ContractVersion)
		if !ok {
			return spec, errors.New("智能体契约不可用")
		}
		spec.sources = contract.AllowedToolSources
		spec.capabilities = contract.AllowedToolCapabilities
		for _, id := range contract.RequiredToolSelectors {
			group := registry.BindingGroup(id)
			if len(group) == 0 {
				return spec, errors.New("智能体契约工具不可用")
			}
			for _, member := range group {
				if !slices.Contains(spec.tools, member.ID) {
					spec.tools = append(spec.tools, member.ID)
				}
			}
		}
	}
	for _, id := range spec.tools {
		d, ok := registry.Get(id)
		if !ok || !workflowToolAllowed(d) {
			return spec, errors.New("工作流智能体绑定了不可用、高风险或需确认的工具")
		}
	}
	return spec, nil
}

func workflowToolAllowed(d aitool.Definition) bool {
	ask, _ := aitool.PermissionAsk.Confirmation(d)
	return d.Status == "enabled" && !ask && d.Risk != aitool.RiskCritical
}

func (s *AgentRuntimeService) ValidateWorkflowAgent(ctx context.Context, code string, number int) error {
	_, err := s.workflowVersion(ctx, code, number)
	return err
}

// The workflow job owns the execution lease and cancellation. The unique node
// binding prevents a reclaimed job from replaying an uncommitted model turn.
func (s *AgentRuntimeService) RunWorkflowAgent(ctx context.Context, code string, number int, message string, save func(*gorm.DB, workflow.AgentOutput) error) (workflow.AgentOutput, error) {
	var output workflow.AgentOutput
	ac, err := runActor(ctx)
	if err != nil || ac.WorkflowRunID == "" || ac.WorkflowNodeRunID == "" || save == nil {
		return output, errors.New("缺少工作流节点运行身份")
	}
	spec, err := s.workflowVersion(ctx, code, number)
	if err != nil {
		return output, err
	}
	now := s.now()
	run := AgentRun{
		ID:       uuid.NewSHA1(uuid.NameSpaceURL, []byte("workflow-agent:"+ac.WorkflowNodeRunID)).String(),
		TenantID: ac.TenantID, UserID: ac.PrincipalID, PrincipalKind: string(ac.Principal.Kind),
		ClientSurface: ac.ClientSurface, Audience: ac.Audience, SessionID: ac.SessionID, AuthVersion: ac.AuthVersion,
		WorkflowRunID: &ac.WorkflowRunID, WorkflowNodeRunID: &ac.WorkflowNodeRunID,
		OriginRequestID: ac.RequestID, TraceID: ac.TraceID, AgentVersionID: spec.version.ID,
		Status: "running", StartedAt: &now, LeaseOwner: ac.WorkflowNodeRunID,
		BudgetJSON: json.RawMessage("{}"), ToolPermissionMode: aitool.PermissionAsk,
	}
	run.IdempotencyKey = "workflow:" + run.ID

	actor := *ac
	actor.AgentRunID, actor.Client = run.ID, "agent"
	ctx = auth.WithContext(ctx, &actor)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit("ConversationID", "TriggerMessageID").Create(&run).Error; err != nil {
			return err
		}
		if s.workflowAudit != nil {
			recorder := s.workflowAudit
			if transactional, ok := recorder.(audit.TransactionalRecorder); ok {
				recorder = transactional.WithDB(tx)
			}
			if err := recorder.Write(ctx, audit.Record{
				TenantID: ac.TenantID, Realm: string(ac.Realm), ActorID: ac.PrincipalID, ActorType: string(ac.Principal.Kind),
				PrincipalKind: string(ac.Principal.Kind), ClientSurface: ac.ClientSurface, Audience: ac.Audience,
				Client: "workflow", OnBehalfOf: ac.OnBehalfOf, WorkflowRunID: &ac.WorkflowRunID, AgentRunID: &run.ID,
				TraceID: &ac.TraceID, RequestID: ac.RequestID, ActionID: ActionAgentRunStart,
				ResourceType: "ai_agent_run", ResourceID: run.ID, Result: "success",
			}); err != nil {
				return err
			}
		}
		return s.appendEvent(ctx, tx, &run, "run.started", nil, map[string]string{"workflow_run_id": ac.WorkflowRunID, "workflow_node_run_id": ac.WorkflowNodeRunID})
	})
	if err != nil {
		return output, errors.New("无法创建智能体运行")
	}
	output.AgentRunID = run.ID
	text, callErr := s.workflowTurns(ctx, &run, spec, message)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if callErr == nil {
		callErr = ctx.Err()
	}
	if callErr == nil {
		output.Text = text
		if json.Valid([]byte(text)) {
			output.Structured = json.RawMessage(text)
		}
		output.Usage = map[string]int64{"input_tokens": run.InputTokens, "output_tokens": run.OutputTokens}
		callErr = s.commitTerminal(finish, &run, "completed", "", "", true, terminalDecision(&run, "completed", "", ""), func(tx *gorm.DB) error { return save(tx, output) })
		if callErr == nil {
			return output, nil
		}
	}
	category := modelFailureCategory(callErr)
	summary := "智能体执行失败"
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		category, summary = "timeout", "智能体执行超时"
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		if err := s.terminalLike(finish, &run, "cancelled", "cancelled", "", true); err != nil {
			return output, errors.New("智能体取消状态保存失败")
		}
		return output, errors.New("智能体执行已取消")
	}
	if err := s.fail(finish, &run, category); err != nil {
		return output, errors.New("智能体失败状态保存失败")
	}
	return output, errors.New(summary)
}

func (s *AgentRuntimeService) workflowTurns(ctx context.Context, run *AgentRun, spec workflowAgentVersion, message string) (string, error) {
	if s.modelRuntime == nil || s.contextBudget == nil {
		return "", errors.New("智能体模型服务不可用")
	}
	ctx = aimodelruntime.WithModelAlias(ctx, spec.version.ModelAlias)
	effective, err := agentpkg.ResolveInstructions(ctx, s.contracts, s.settings, &spec.agent, spec.version.TenantInstructions)
	if err != nil {
		return "", err
	}
	budget, err := s.contextBudget.ModelTurnBudget(ctx, spec.version.ModelAlias)
	if err != nil {
		return "", err
	}
	model, err := s.modelRuntime.NewChatModel(ctx, spec.version.ModelAlias, aimodel.FeatureStreaming, aimodel.FeatureToolCalling)
	if err != nil {
		return "", err
	}
	native, ok := model.(einoadapter.RuntimeModel)
	if !ok {
		return "", errors.New("模型不支持智能体执行")
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return "", errors.New("智能体运行缺少超时")
	}
	scope := tooling.ToolScope{
		ID: uuid.NewString(), TenantID: run.TenantID, PrincipalID: run.UserID, PrincipalKind: run.PrincipalKind,
		ClientSurface: run.ClientSurface, Audience: run.Audience, Realm: string(auth.RealmTenant), SessionID: run.SessionID, AuthVersion: run.AuthVersion,
		AgentRunID: &run.ID, AllowedToolsJSON: jsonBytes(spec.tools), AllowedSourcesJSON: jsonBytes(spec.sources), AllowedCapabilitiesJSON: jsonBytes(spec.capabilities),
		LoadedToolsJSON: json.RawMessage("[]"), ReferenceEvidenceJSON: json.RawMessage("[]"), ExpiresAt: deadline,
	}
	var definitions []aimodelruntime.ToolDefinition
	withTools := len(spec.tools) > 0 || len(spec.sources) > 0
	if withTools {
		if err = s.db.WithContext(ctx).Create(&scope).Error; err != nil {
			return "", err
		}
		_, definitions, err = s.tools.ProjectModelTools(ctx, scope.ID)
		if err != nil {
			return "", err
		}
	}
	maxOutput := int64(budget.ReservedOutputTokens)
	req := aimodelruntime.GenerateRequest{ModelAlias: spec.version.ModelAlias, Instructions: effective.Text, MaxOutputTokens: &maxOutput, Messages: []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: message}}}}, Metadata: map[string]string{"agent_id": spec.agent.ID, "agent_run_id": run.ID}}
	if withTools {
		req.ToolScopeID = scope.ID
		req.EnableTools = true
	}
	middleware := s.middleware
	middleware.ContextWindowTokens = budget.AvailableTokens
	var final string
	seenCalls := map[string]bool{}
	err = einoadapter.RunTurnLoop(ctx, func(ctx context.Context) (bool, error) {
		estimate := req
		estimate.Tools = definitions
		tokens, err := s.contextBudget.EstimateRequestTokens(ctx, estimate)
		if err != nil || tokens > budget.AvailableTokens {
			return false, errors.New("智能体消息超出模型上下文预算")
		}
		step, err := s.newStep(ctx, run, aiagentruntime.StepModel, map[string]int{"estimated_input_tokens": tokens})
		if err != nil {
			return false, err
		}
		callbacks := einoadapter.TurnCallbacks{
			AfterModel: func(_ context.Context, resp aimodelruntime.GenerateResponse) error {
				parts := []aimodelruntime.ContentPart{}
				for _, item := range resp.Output {
					if item.Type == aimodelruntime.PartToolCall {
						parts = append(parts, aimodelruntime.ContentPart{Type: item.Type, ToolCallID: item.ToolCallID, ToolName: item.ToolName, Arguments: item.Arguments})
					}
				}
				if len(parts) > 0 {
					req.Messages = append(req.Messages, aimodelruntime.Message{Role: aimodelruntime.RoleAssistant, Content: parts})
				}
				return nil
			},
			ExecuteTool: func(ctx context.Context, call aimodelruntime.OutputItem) error {
				if call.ToolCallID == "" || seenCalls[call.ToolCallID] {
					return errors.New("工具调用标识为空或重复")
				}
				seenCalls[call.ToolCallID] = true
				result, err := s.workflowTool(ctx, run, spec, scope.ID, call)
				if err != nil {
					return err
				}
				req.Messages = append(req.Messages, aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: jsonBytes(result)}}})
				return nil
			},
		}
		turn, callErr := einoadapter.RunAgentTurn(ctx, native, req, definitions, middleware, callbacks)
		run.ModelCalls++
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := s.attachModelInvocation(finish, run, step, turn.Response.InvocationID); err != nil {
			return false, err
		}
		if err := s.syncModelUsage(finish, run); err != nil {
			return false, err
		}
		if callErr != nil {
			return false, errors.Join(callErr, s.finishStep(finish, run, step, "failed", nil, modelFailureCategory(callErr)))
		}
		if err := s.finishStep(finish, run, step, "completed", map[string]any{"finish_reason": turn.Response.FinishReason}, ""); err != nil {
			return false, err
		}
		text, hasTools, _ := terminalResponseText(turn.Response)
		if hasTools {
			return true, nil
		}
		if strings.TrimSpace(text) == "" {
			return false, errors.New("智能体未返回文本")
		}
		final = text
		return false, nil
	})
	return final, err
}

// InterruptWorkflowAgent closes an unfinished turn after the workflow worker
// lease has moved. Replaying it could repeat a tool or provider side effect.
func (s *AgentRuntimeService) InterruptWorkflowAgent(ctx context.Context) (string, error) {
	ac := auth.MustFromContext(ctx)
	if ac.WorkflowRunID == "" || ac.WorkflowNodeRunID == "" {
		return "", errors.New("缺少工作流运行身份")
	}
	var run AgentRun
	err := s.db.WithContext(ctx).Where("workflow_run_id=? AND workflow_node_run_id=?", ac.WorkflowRunID, ac.WorkflowNodeRunID).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil || run.Status != "running" {
		return run.ID, err
	}
	var steps []AgentStep
	if err = s.db.WithContext(ctx).Where("run_id=? AND status=?", run.ID, "running").Find(&steps).Error; err != nil {
		return run.ID, err
	}
	for i := range steps {
		if err = s.finishStep(ctx, &run, &steps[i], "failed", map[string]bool{"recovered": true}, "execution_interrupted"); err != nil {
			return run.ID, err
		}
	}
	return run.ID, s.fail(ctx, &run, "execution_interrupted")
}

func (s *AgentRuntimeService) workflowTool(ctx context.Context, run *AgentRun, spec workflowAgentVersion, scopeID string, call aimodelruntime.OutputItem) (any, error) {
	id := s.registryToolID(call.ToolName)
	if target, args, wrapped := tooling.UnwrapActionCall(call.ToolName, call.Arguments); wrapped {
		id = target
		call.Arguments = args
	}
	d, ok := s.tools.Registry().Get(id)
	fromContract := slices.Contains(spec.sources, string(d.Source)) && (len(spec.capabilities) == 0 || slices.Contains(spec.capabilities, d.Capability))
	if !ok || !workflowToolAllowed(d) || (!slices.Contains(spec.tools, id) && !fromContract) {
		return nil, errors.New("工具超出工作流智能体的授权范围")
	}
	step, err := s.newStep(ctx, run, aiagentruntime.StepToolExecute, map[string]string{"tool_id": id})
	if err != nil {
		return nil, err
	}
	var result any
	if id == "meta:tool.search" {
		var in aitool.MetaSearchInput
		if err = json.Unmarshal(call.Arguments, &in); err == nil {
			result, err = s.tools.ModelSearch(ctx, tooling.ToolSearchRequest{ScopeID: scopeID, Query: in.Query, Capability: in.Capability, Source: in.Source, Limit: in.Limit})
		}
	} else {
		actor := *auth.MustFromContext(ctx)
		if d.Source == aitool.SourceAction {
			actor.ActionScope = []string{d.RuntimeRef}
		}
		ctx = auth.WithContext(ctx, &actor)
		result, err = s.workflowToolResult(ctx, scopeID, run.ID, id, call)
	}
	run.ToolCalls++
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		return nil, errors.Join(err, s.finishStep(finish, run, step, "failed", nil, "tool_failed"))
	}
	return result, s.finishStep(finish, run, step, "completed", map[string]string{"tool_call_id": call.ToolCallID}, "")
}

func (s *AgentRuntimeService) workflowToolResult(ctx context.Context, scope, runID, id string, call aimodelruntime.OutputItem) (any, error) {
	loaded, err := s.tools.Load(ctx, tooling.ToolLoadRequest{ScopeID: scope, ToolIDs: []string{id}})
	if err != nil {
		return nil, err
	}
	tools := loaded.(tooling.ToolLoadResponse).Tools
	if len(tools) != 1 || !workflowToolAllowed(tools[0].Definition) {
		return nil, errors.New("工作流工具需要确认或不可用")
	}
	value, err := s.tools.Execute(ctx, tooling.ToolExecuteRequest{Handle: tools[0].Handle, ToolCallID: call.ToolCallID, Arguments: call.Arguments, IdempotencyKey: fmt.Sprintf("run:%s:tool:%s", runID, call.ToolCallID)})
	if err != nil {
		return nil, err
	}
	result, ok := value.(*aitool.Result)
	if !ok || result.Status != aitool.ResultStatusCompleted {
		return nil, errors.New("工作流工具未完成")
	}
	return result, nil
}
