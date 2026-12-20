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
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

var (
	errWorkflowVision = errors.New("references：当前模型不支持图片或图片数量超过模型上限")

	errWorkflowWindow = errors.New("references：输入超出模型上下文窗口，请减少素材或选择更大窗口的模型")
)

func (s *AgentRuntimeService) workflowKnowledgeSlot(id string) bool {
	meta, ok := s.tools.Registry().SlotMetadata(id)
	return ok && meta.WorkflowInput == workflow.KnowledgeInput
}

func (s *AgentRuntimeService) checkWorkflowKnowledge(ctx context.Context, c workflow.AgentConfig, agentID string) error {
	if s.workflowKnowledge == nil {
		return workflow.ErrKnowledgeUnavailable
	}
	options, err := s.workflowKnowledge.WorkflowKnowledge(ctx, agentID, c.KnowledgeCodes)
	if err != nil {
		return err
	}
	if len(options) != len(c.KnowledgeCodes) {
		return workflow.ErrKnowledgeDenied
	}
	for _, code := range c.KnowledgeCodes {
		if !slices.ContainsFunc(options, func(o workflow.KnowledgeOption) bool { return o.Code == code }) {
			return workflow.ErrKnowledgeDenied
		}
	}
	return nil
}

type workflowAgentVersion struct {
	options      aimodelruntime.ChatOptions
	features     []aimodel.Feature
	budget       aimodel.ContextBudget
	target       *aimodelruntime.ChatTarget
	agent        agentpkg.Agent
	version      agentpkg.AgentVersion
	tools        []string
	sources      []string
	capabilities []string
	actions      []string
}

func (s *AgentRuntimeService) workflowVersion(ctx context.Context, c workflow.AgentConfig) (workflowAgentVersion, error) {
	var spec workflowAgentVersion
	ac, err := runActor(ctx)
	if err != nil {
		return spec, err
	}
	db := s.db.WithContext(ctx)
	spec.agent, spec.version, err = agentpkg.ResolveWorkflowVersion(ctx, db, c.AgentCode, c.AgentVersion, ac.PrincipalID)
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
		if s.workflowKnowledgeSlot(b.ToolID) && len(c.KnowledgeCodes) == 0 {
			continue
		}
		// A frozen selection cannot grow. Missing selected bindings fail below.
		if c.ReferenceTools != nil && !slices.Contains(c.ReferenceTools, b.ToolID) {
			continue
		}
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
		for _, capability := range contract.RequiredModelCapabilities {
			switch capability {
			case "vision":
				spec.features = append(spec.features, aimodel.FeatureVision)
			case "tools":
				spec.features = append(spec.features, aimodel.FeatureToolCalling)
			case "json_mode":
				spec.features = append(spec.features, aimodel.FeatureStructuredOutput)
			}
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
		meta, _ := registry.SlotMetadata(id)
		if !ok || !workflowToolAllowed(d) || !d.VisibleToActor(ac) || meta.ClientFulfillment {
			return spec, errors.New("工作流智能体绑定了不可用、高风险或需确认的工具")
		}
	}
	if len(c.KnowledgeCodes) > 0 {
		if !slices.ContainsFunc(spec.tools, s.workflowKnowledgeSlot) {
			return spec, workflow.ErrKnowledgeDenied
		}
		if err := s.checkWorkflowKnowledge(ctx, c, spec.agent.ID); err != nil {
			return spec, err
		}
	}
	for _, id := range c.ReferenceTools {
		if s.workflowKnowledgeSlot(id) && len(c.KnowledgeCodes) == 0 {
			continue
		}
		if !slices.Contains(spec.tools, id) {
			return spec, errWorkflowTool
		}
	}
	return spec, nil
}

func workflowToolAllowed(d aitool.Definition) bool {
	ask, _ := aitool.PermissionAsk.Confirmation(d)
	return d.Status == "enabled" && !ask && d.Risk != aitool.RiskCritical && d.AsyncMode == aitool.AsyncNone
}

// The workflow job owns the execution lease and cancellation. The unique node
// binding prevents a reclaimed job from replaying an uncommitted model turn.
func (s *AgentRuntimeService) RunWorkflowAgent(ctx context.Context, request workflow.AgentRequest, save func(*gorm.DB, workflow.AgentOutput) error) (workflow.AgentOutput, error) {
	var output workflow.AgentOutput
	ac, err := runActor(ctx)
	if err != nil || ac.WorkflowRunID == "" || ac.WorkflowNodeRunID == "" || save == nil {
		return output, errors.New("缺少工作流节点运行身份")
	}
	if request.Config.Mode == workflow.AgentCustom && request.ModelAlias == "" {
		return output, errWorkflowModel
	}
	images := 0
	for _, ref := range request.References {
		if ref.MediaType == "image" {
			images++
		}
	}
	spec, err := s.workflowSpec(ctx, request.Config, request.ModelAlias, images)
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
	omit := []string{"ConversationID", "TriggerMessageID"}
	if request.Config.Mode == workflow.AgentCustom {
		omit = append(omit, "AgentVersionID")
		run.ModelAliasOverride = spec.version.ModelAlias
	}
	run.ReasoningEffort = spec.options.ReasoningEffort
	run.IdempotencyKey = "workflow:" + run.ID

	actor := *ac
	actor.AgentRunID, actor.Client = run.ID, "agent"
	ctx = auth.WithContext(ctx, &actor)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit(omit...).Create(&run).Error; err != nil {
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
	if len(request.Config.KnowledgeCodes) > 0 {
		output.Knowledge = &workflow.KnowledgeSummary{Status: "not_searched"}
		ctx = workflow.WithKnowledgeScope(ctx, run.ID, request.Config.KnowledgeCodes)
	}
	text, callErr := s.workflowTurns(ctx, &run, spec, request, output.Knowledge)
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if callErr == nil {
		callErr = ctx.Err()
	}
	var outputErr error
	if callErr == nil {
		output.Structured, outputErr = request.Config.ParseOutput(text)
		callErr = outputErr
	}
	if callErr == nil {
		output.Text = text
		output.Usage, callErr = s.workflowUsage(finish, &run)
	}
	if callErr == nil {
		callErr = s.commitTerminal(finish, &run, "completed", "", "", true, terminalDecision(&run, "completed", "", ""), func(tx *gorm.DB) error { return save(tx, output) })
		if callErr == nil {
			return output, nil
		}
	}
	category, _ := aiagentruntime.ClassifyTurnError(callErr)
	summary := "智能体执行失败"
	if outputErr != nil {
		category, summary = string(aimodelruntime.ErrorResponseMismatch), outputErr.Error()
	} else if errors.Is(callErr, errWorkflowTool) {
		summary = errWorkflowTool.Error()
	} else if errors.Is(callErr, errWorkflowModel) {
		summary = errWorkflowModel.Error()
	}
	for _, safe := range []error{workflow.ErrAgentReferences, errWorkflowWindow, workflow.ErrKnowledgeDenied, workflow.ErrKnowledgeUnavailable} {
		if errors.Is(callErr, safe) {
			summary = safe.Error()
			break
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		category, summary = "timeout", "智能体执行超时"
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(callErr, workflow.ErrRunCancelled) {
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

func (s *AgentRuntimeService) workflowTurns(ctx context.Context, run *AgentRun, spec workflowAgentVersion, request workflow.AgentRequest, knowledge *workflow.KnowledgeSummary) (string, error) {
	if s.modelRuntime == nil || s.contextBudget == nil {
		return "", errors.New("智能体模型服务不可用")
	}
	ctx = aimodelruntime.WithModelAlias(ctx, spec.version.ModelAlias)
	effective, err := agentpkg.ResolveInstructions(ctx, s.contracts, s.settings, &spec.agent, spec.version.TenantInstructions)
	if err != nil {
		return "", err
	}
	budget := spec.budget
	ctx = aimodelruntime.WithChatTarget(ctx, spec.target)
	model, err := s.modelRuntime.NewChatModel(ctx, spec.version.ModelAlias, spec.features...)
	if err != nil {
		return "", err
	}
	native, ok := model.(einoadapter.RuntimeModel)
	if !ok {
		return "", errors.New("模型不支持智能体执行")
	}
	nodeCtx := ctx
	deadline := workflow.ToolExpiry(nodeCtx, s.now())
	scope := tooling.ToolScope{
		ID: uuid.NewString(), TenantID: run.TenantID, PrincipalID: run.UserID, PrincipalKind: run.PrincipalKind,
		ClientSurface: run.ClientSurface, Audience: run.Audience, Realm: string(auth.RealmTenant), SessionID: run.SessionID, AuthVersion: run.AuthVersion,
		AgentRunID: &run.ID, AllowedToolsJSON: jsonBytes(spec.tools), AllowedSourcesJSON: jsonBytes(spec.sources), AllowedCapabilitiesJSON: jsonBytes(spec.capabilities),
		LoadedToolsJSON: json.RawMessage("[]"), ReferenceEvidenceJSON: json.RawMessage("[]"), ExpiresAt: deadline,
	}
	withTools := spec.withTools()
	if withTools {
		if request.Config.Mode == workflow.AgentCustom {
			scope.WorkflowActionsJSON = jsonBytes(append([]string{}, spec.actions...))
		}
		// Serialize scope creation with terminal revocation. An interrupted worker
		// must never create a fresh grant after takeover.
		if err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := dblock.LockForTenant(tx, "ai_agent_runs", run.TenantID, run.ID); err != nil {
				return err
			}
			var active AgentRun
			if err := tx.Select("id").First(&active, "id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).Error; err != nil {
				return err
			}
			return tx.Create(&scope).Error
		}); err != nil {
			return "", err
		}
	}
	maxOutput := int64(budget.ReservedOutputTokens)
	req := request.ModelRequest(effective.Text, spec.version.ModelAlias, spec.options, maxOutput, run.ID)
	if len(request.References) > 0 {
		if s.conversations == nil || s.invocations == nil {
			return "", workflow.ErrAgentReferences
		}
		req.Messages, err = s.conversations.ExpandDocumentMessages(ctx, req.Messages)
		if err != nil {
			return "", workflow.ErrAgentReferences
		}
	}
	if spec.agent.ID != "" {
		req.Metadata["agent_id"] = spec.agent.ID
	}
	if withTools {
		req.ToolScopeID = scope.ID
		req.EnableTools = true
	}
	middleware := s.middleware
	middleware.ContextWindowTokens = budget.AvailableTokens
	middleware.CheckModelWindow = true
	middleware.PreserveTaskInput = len(request.References) > 0
	var final string
	var repetition = aiagentruntime.NewToolCallRepetition(aiagentruntime.RepetitionThreshold(ctx, s.settings, run.TenantID))
	wrapUp := false
	emptyReminded := false
	var textCalls textToolCallRecovery
	baseInstructions := req.Instructions
	enterWrapUp := func() {
		// Withdraw tools and remind the model to conclude naturally next turn.
		wrapUp = true
		req.EnableTools, req.Tools = false, nil
		req.Messages = append(req.Messages, aimodelruntime.Message{Role: aimodelruntime.RoleSystem, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: prompt.MustGet("ai/repetition-wrap-up")}}})
	}
	seenCalls := map[string]bool{}
	err = einoadapter.RunTurnLoop(ctx, func(ctx context.Context) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		var err error
		ctx, err = s.refreshWorkflowScope(ctx, nodeCtx, request, run, req.ToolScopeID)
		if err != nil {
			return false, err
		}
		resolved, err := s.workflowModels.Resolve(ctx, spec.version.ModelAlias, aimodel.CapabilityRequirements{ModelType: aimodel.ModelTypeChat, Features: spec.features})
		if err != nil || aimodelruntime.CheckChatTarget(ctx, resolved) != nil {
			return false, errWorkflowModel
		}
		req.Instructions = baseInstructions
		textCalls.prepare(&req)
		var definitions []aimodelruntime.ToolDefinition
		if req.EnableTools {
			_, definitions, err = s.tools.ProjectModelTools(ctx, scope.ID)
			if errors.Is(err, workflow.ErrKnowledgeDenied) || errors.Is(err, workflow.ErrKnowledgeUnavailable) {
				return false, err
			}
			if err != nil || len(definitions) != len(spec.tools) {
				return false, errWorkflowTool
			}
		}
		estimate := req
		estimate.Tools = definitions
		tokens, err := s.contextBudget.EstimateRequestTokens(ctx, estimate)
		if err != nil || (tokens > budget.AvailableTokens && len(req.Messages) == 1) {
			if len(request.References) == 0 {
				return false, errors.New("智能体消息超出模型上下文预算")
			}
			return false, errWorkflowWindow
		}
		if len(request.References) > 0 {
			release, err := s.invocations.ResolveRequestImages(ctx, &req)
			if err != nil {
				return false, workflow.ErrAgentReferences
			}
			defer release()
		}
		step, err := s.newStep(ctx, run, aiagentruntime.StepModel, map[string]int{"estimated_input_tokens": tokens})
		if err != nil {
			return false, err
		}
		middleware.UsageBaselineTokens = tokens
		middleware.OnSummary = func(ctx context.Context, event einoadapter.SummaryEvent) error {
			if err := workflow.ApplyAgentSummary(&req, event.Summary); err != nil {
				return err
			}
			run.Compactions++
			return s.emitCompactionEvent(ctx, run, step, "run.compaction_completed", map[string]int{"compactions": run.Compactions, "after_estimated_tokens": event.AfterTokens})
		}
		callbacks := einoadapter.TurnCallbacks{
			ToolCallRepetition: repetition,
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
				if !req.EnableTools {
					return errWorkflowTool
				}
				ctx, err := s.refreshWorkflowScope(ctx, nodeCtx, request, run, scope.ID)
				if err != nil {
					return err
				}
				result, err := s.workflowTool(ctx, run, spec, scope.ID, call)
				if err != nil {
					return err
				}
				if knowledge != nil && s.workflowKnowledgeSlot(s.registryToolID(call.ToolName)) {
					if value, ok := result.(*aitool.Result); ok {
						for _, ref := range value.ResourceRefs {
							if !slices.Contains(knowledge.Sources, ref) {
								knowledge.Sources = append(knowledge.Sources, ref)
							}
						}
						knowledge.Status = "empty"
						if len(knowledge.Sources) > 0 {
							knowledge.Status = "recalled"
						}
					}
				}
				req.Messages = append(req.Messages, aimodelruntime.Message{Role: aimodelruntime.RoleTool, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: jsonBytes(result)}}})
				return nil
			},
		}
		turn, callErr := einoadapter.RunAgentTurn(ctx, native, req, definitions, middleware, callbacks)
		run.ModelCalls++
		if callErr == nil && repetition.WrapUp() && !wrapUp {
			enterWrapUp()
		}
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := s.attachModelInvocation(finish, run, step, turn.Response.InvocationID); err != nil {
			return false, err
		}
		if err := s.syncModelUsage(finish, run); err != nil {
			return false, err
		}
		if callErr == nil {
			var retry bool
			retry, callErr = textCalls.observe(turn.Response)
			if retry {
				return true, s.finishStep(finish, run, step, "completed", map[string]bool{"text_tool_call": true}, "")
			}
		}
		if callErr != nil {
			category := logTurnFailure(finish, run, step, callErr)
			return false, errors.Join(callErr, s.finishStep(finish, run, step, "failed", nil, category))
		}
		if err := s.finishStep(finish, run, step, "completed", map[string]any{"finish_reason": turn.Response.FinishReason}, ""); err != nil {
			return false, err
		}
		text, hasTools, _ := terminalResponseText(turn.Response)
		if hasTools {
			return true, nil
		}
		if req.StructuredOutput != nil && (turn.Response.FinishReason == aimodelruntime.FinishLength || turn.Response.FinishReason == aimodelruntime.FinishContentFilter) {
			return false, errors.New("智能体未完整返回结构化结果")
		}
		if req.StructuredOutput == nil && strings.TrimSpace(text) == "" {
			// Steer one reminder-driven turn before treating empty output as a
			// genuine provider failure.
			if !emptyReminded {
				emptyReminded = true
				if !wrapUp {
					enterWrapUp()
				}
				return true, nil
			}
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
		if !slices.Contains(spec.tools, tooling.ActionCallToolID) || !strings.HasPrefix(target, "action:") {
			return nil, errWorkflowTool
		}
		id = target
		call.Arguments = args
	}
	d, ok := s.tools.Registry().Get(id)
	fromContract := slices.Contains(spec.sources, string(d.Source)) && (len(spec.capabilities) == 0 || slices.Contains(spec.capabilities, d.Capability))
	if d.Source == aitool.SourceAction && spec.actions != nil && !slices.Contains(spec.actions, id) {
		return nil, errWorkflowTool
	}
	if !ok || !workflowToolAllowed(d) || !d.VisibleToActor(auth.MustFromContext(ctx)) || (!slices.Contains(spec.tools, id) && !fromContract) {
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
	if ok && s.workflowKnowledgeSlot(id) && result.Status != aitool.ResultStatusCompleted {
		if result.ErrorCategory == "authorization_changed" || result.ErrorCategory == "knowledge_scope_denied" {
			return nil, workflow.ErrKnowledgeDenied
		}
		return nil, workflow.ErrKnowledgeUnavailable
	}
	if !ok || result.Status != aitool.ResultStatusCompleted {
		return nil, errors.New("工作流工具未完成")
	}
	return result, nil
}

func (s *AgentRuntimeService) refreshWorkflowScope(ctx, nodeCtx context.Context, request workflow.AgentRequest, run *AgentRun, scopeID string) (context.Context, error) {
	if err := ctx.Err(); err != nil {
		return ctx, err
	}
	if request.Refresh == nil {
		if scopeID == "" {
			return ctx, nil
		}
		return ctx, errWorkflowTool
	}
	actor, err := request.Refresh(ctx)
	if errors.Is(err, workflow.ErrRunCancelled) || errors.Is(err, workflow.ErrAgentReferences) || errors.Is(err, workflow.ErrKnowledgeDenied) || errors.Is(err, workflow.ErrKnowledgeUnavailable) {
		return ctx, err
	}
	if err != nil || actor == nil || actor.TenantID != run.TenantID || actor.PrincipalID != run.UserID || actor.AuthVersion != run.AuthVersion {
		return ctx, errWorkflowTool
	}
	actor.AgentRunID, actor.Client = run.ID, "agent"
	ctx = auth.WithContext(ctx, actor)
	if request.Config.Mode == workflow.AgentCustom {
		if len(request.Config.KnowledgeCodes) > 0 {
			if err := s.checkWorkflowKnowledge(ctx, request.Config, ""); err != nil {
				return ctx, err
			}
		}
		if !actor.HasPermission(aimodelruntime.AliasPermission) {
			return ctx, errWorkflowModel
		}
	} else {
		// Revocation of a release or binding also takes effect between turns.
		if _, err := s.workflowVersion(ctx, request.Config); err != nil {
			return ctx, err
		}
	}
	if scopeID == "" {
		return ctx, nil
	}
	now := s.now()
	result := s.db.WithContext(ctx).Model(&tooling.ToolScope{}).Where("id=? AND agent_run_id=? AND expires_at>?", scopeID, run.ID, now).Update("expires_at", workflow.ToolExpiry(nodeCtx, now))
	if result.Error != nil || result.RowsAffected != 1 {
		return ctx, errWorkflowTool
	}
	return ctx, nil
}
