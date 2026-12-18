package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagent"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	agentRunRequestedEvent           = "ai.agent_run.requested.v1"
	agentRunResumeEvent              = "ai.agent_run.resume_requested.v1"
	agentRunTerminalEvent            = AgentRunTerminalEvent
	agentRunConfirmationTimeoutEvent = "ai.agent_run.confirmation_timeout.v1"
	conversationToolRestoreLimit     = 4
)

type AgentRuntimeService struct {
	workflowKnowledge workflow.KnowledgeResolver
	workflowAudit     audit.Recorder
	workflowModels    aimodel.Resolver
	workflowActions   *action.Registry
	db                tenantdata.GuardedDatabase
	conversations     *ConversationService
	sessions          *SessionService
	invocations       *modelruntime.InvocationService
	modelRuntime      interface {
		NewChatModel(context.Context, string, ...aimodel.Feature) (einoadapter.ChatModel, error)
	}
	middleware         einoadapter.MiddlewareConfig
	tools              *tooling.ToolService
	compactor          any
	writer             outbox.Writer
	authorization      auth.AuthorizationProvider
	runtimeContext     runtimecontext.Provider
	pageContexts       *pagecontext.Registry
	immediateMemory    func(context.Context, string) (bool, error)
	memoryRetriever    MemoryRecallFunc
	nativeMemory       aimemory.Backend
	nativeMemoryStore  aimemory.NativeCoordinationStore
	nativeMemoryAuth   aimemory.NamespaceAuthorizer
	contracts          *aiagent.Registry
	settings           *setting.Provider
	videoLookup        aimodelruntime.VideoAttachmentLookup
	captureAssets      aimodelruntime.AssetResolver
	attachmentLinker   attachment.ResourceLinker
	taskExecutorsMu    sync.RWMutex
	localTaskExecutors map[string]TaskExecutor
	contextBudget      interface {
		ContextTokenLimit(context.Context, string) (int, error)
		ModelTurnBudget(context.Context, string) (ModelContextBudget, error)
		EstimateRequestTokens(context.Context, aimodelruntime.GenerateRequest) (int, error)
	}
	leaseDuration time.Duration
	now           func() time.Time
	eventPipesMu  sync.Mutex
	eventPipes    map[string]*runEventPipe
	runCancelsMu  sync.Mutex
	runCancels    map[string]context.CancelFunc
}

func (s *AgentRuntimeService) SetImmediateMemory(write func(context.Context, string) (bool, error)) {
	s.immediateMemory = write
}
func (s *AgentRuntimeService) SetMemoryRetriever(retriever MemoryRecallFunc) {
	s.memoryRetriever = retriever
}

func (s *AgentRuntimeService) SetNativeMemory(backend aimemory.Backend, store aimemory.NativeCoordinationStore, authorizer aimemory.NamespaceAuthorizer) {
	s.nativeMemory, s.nativeMemoryStore, s.nativeMemoryAuth = backend, store, authorizer
}

func (s *AgentRuntimeService) SetSettingProvider(provider *setting.Provider) {
	s.settings = provider
}

func (s *AgentRuntimeService) SetAgentContracts(contracts *aiagent.Registry) {
	s.contracts = contracts
}

func NewAgentRuntimeService(db *gorm.DB, c *ConversationService, i *modelruntime.InvocationService, t *tooling.ToolService, compactor any, w outbox.Writer, authorization auth.AuthorizationProvider, pageContexts *pagecontext.Registry, runtimeContext ...runtimecontext.Provider) *AgentRuntimeService {
	if err := registerAgentRuntimeTenantModels(); err != nil {
		panic(err)
	}
	var provider runtimecontext.Provider
	if len(runtimeContext) > 0 {
		provider = runtimeContext[0]
	}
	service := &AgentRuntimeService{db: tenantdata.GuardedDB(db), conversations: c, sessions: NewSessionService(c), invocations: i, tools: t, compactor: compactor, writer: w, authorization: authorization, runtimeContext: provider, pageContexts: pageContexts, eventPipes: make(map[string]*runEventPipe),
		middleware:    einoadapter.MiddlewareConfig{SummaryTriggerRatio: 0.85, SummaryRetries: 2, FailoverRetries: 1, ReductionLength: 8192},
		leaseDuration: 30 * time.Second, now: func() time.Time { return time.Now().UTC() }}
	if c, ok := compactor.(*ContextCompactionService); ok {
		service.workflowModels = c.models
	}
	service.contextBudget, _ = compactor.(interface {
		ContextTokenLimit(context.Context, string) (int, error)
		ModelTurnBudget(context.Context, string) (ModelContextBudget, error)
		EstimateRequestTokens(context.Context, aimodelruntime.GenerateRequest) (int, error)
	})
	return service
}

func (s *AgentRuntimeService) SetModelRuntime(service interface {
	NewChatModel(context.Context, string, ...aimodel.Feature) (einoadapter.ChatModel, error)
}) {
	s.modelRuntime = service
}

func (s *AgentRuntimeService) SetMiddlewareConfig(config einoadapter.MiddlewareConfig) {
	s.middleware = config
}

type toolWaitMode int

const (
	toolWaitNone toolWaitMode = iota
	toolWaitConfirmation
	toolWaitPageCapture
	toolWaitBackgroundTask
)

type AgentRunStartRequest struct {
	ToolPermissionMode *aitool.PermissionMode `json:"tool_permission_mode,omitempty"`
	ConversationID     string                 `json:"conversation_id" validate:"required"`
	TriggerMessageID   string                 `json:"trigger_message_id" validate:"required"`
	PageContext        *pagecontext.Envelope  `json:"page_context,omitempty"`
	ModelAlias         string                 `json:"model_alias,omitempty"`
	ReasoningEffort    string                 `json:"reasoning_effort,omitempty"`
}

func (r AgentRunStartRequest) Validate(context.Context) error {
	if err := validateToolPermissionMode(r.ToolPermissionMode); err != nil {
		return err
	}
	if r.ReasoningEffort != "" && r.ReasoningEffort != "off" && r.ReasoningEffort != "low" && r.ReasoningEffort != "medium" && r.ReasoningEffort != "high" {
		return errs.New(errs.CodeValidation, "invalid reasoning_effort")
	}
	if r.ModelAlias != strings.TrimSpace(r.ModelAlias) || len(r.ModelAlias) > 64 {
		return errs.New(errs.CodeValidation, "invalid model_alias")
	}
	if r.PageContext != nil {
		return r.PageContext.Validate()
	}
	return nil
}

type AgentRunIDRequest struct {
	ID       string `json:"id" validate:"required"`
	Revision uint64 `json:"revision,omitempty"`
}
type AgentRunListRequest struct {
	pagination.Request
	Status         string `json:"status"`
	ConversationID string `json:"conversation_id"`
}
type AgentRunEventsRequest struct {
	ID            string `json:"id" validate:"required"`
	AfterSequence uint64 `json:"after_sequence"`
	Limit         int    `json:"limit" validate:"omitempty,min=1,max=500"`
}

func runActor(ctx context.Context) (*auth.Context, error) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.TenantID == "" || ac.PrincipalID == "" {
		return nil, errs.New(errs.CodeUnauthorized, "unauthorized")
	}
	return ac, nil
}
func (s *AgentRuntimeService) get(ctx context.Context, id string) (*AgentRun, *auth.Context, error) {
	ac, err := runActor(ctx)
	if err != nil {
		return nil, nil, err
	}
	var row AgentRun
	if err = s.db.WithContext(ctx).Where("user_id=? AND id=?", ac.PrincipalID, id).First(&row).Error; err != nil {
		return nil, nil, errs.New(errs.CodeNotFound, "agent run not found")
	}
	if row.WorkflowRunID != nil && string(action.NormalizeActor(ac).Principal.Kind) != row.PrincipalKind {
		return nil, nil, errs.New(errs.CodeNotFound, "agent run not found")
	}
	return &row, ac, nil
}

func (s *AgentRuntimeService) Start(ctx context.Context, r AgentRunStartRequest) (any, error) {
	if err := r.Validate(ctx); err != nil {
		return nil, err
	}
	ac, err := runActor(ctx)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(ac.IdempotencyKey)
	if key == "" {
		return nil, errs.New(errs.CodeIdempotencyKeyRequired, "idempotency key required")
	}
	var existingRun AgentRun
	if existingErr := s.db.WithContext(ctx).Where("workflow_run_id IS NULL").Where("user_id=? AND idempotency_key=?", ac.PrincipalID, key).First(&existingRun).Error; existingErr == nil {
		return existingRun, nil
	} else if !errors.Is(existingErr, gorm.ErrRecordNotFound) {
		return nil, existingErr
	}
	conversation, _, err := s.conversations.get(ctx, r.ConversationID, true)
	if err != nil {
		return nil, err
	}
	if conversation.Status != "active" {
		return nil, errs.New(errs.CodeConflict, "conversation is not active")
	}
	if r.ModelAlias != "" || (r.ReasoningEffort != "" && r.ReasoningEffort != "off") {
		version, versionErr := agentpkg.GetVersion(ctx, s.db.WithContext(ctx), conversation.AgentVersionID)
		if versionErr != nil {
			return nil, versionErr
		}
		alias := version.ModelAlias
		if r.ModelAlias != "" {
			alias = r.ModelAlias
		}
		resolver, ok := s.modelRuntime.(interface {
			Resolve(context.Context, string, aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error)
		})
		if !ok {
			return nil, errs.New(errs.CodeValidation, "model selection is unavailable")
		}
		requirements := aimodel.CapabilityRequirements{ModelType: aimodel.ModelTypeChat, Features: []aimodel.Feature{aimodel.FeatureStreaming, aimodel.FeatureToolCalling}}
		if r.ReasoningEffort != "" && r.ReasoningEffort != "off" {
			requirements.Features = append(requirements.Features, aimodel.FeatureReasoning)
		}
		resolved, err := resolver.Resolve(ctx, alias, requirements)
		if err != nil {
			return nil, errs.New(errs.CodeValidation, "model alias is unavailable or lacks required capabilities")
		}
		if resolved.Protocol == aimodel.ProtocolAnthropic {
			budget := aimodelruntime.ThinkingBudget(r.ReasoningEffort)
			if budget > 0 && budget >= resolved.Limits.MaxOutputTokens {
				return nil, errs.New(errs.CodeValidation, "selected thinking effort exceeds model output limit")
			}
		}
	}
	// Retain the historical JSON column for existing rows; new Runs have no
	// cumulative model, tool, step, or token budget.
	budgetJSON := json.RawMessage(`{}`)
	pageContextJSON := json.RawMessage(`{}`)
	pageContextType, pageContextStatus, pageContextBytes := "", "none", 0
	if r.PageContext != nil {
		if s.pageContexts == nil {
			return nil, errs.New(errs.CodeValidation, "page context is unavailable")
		}
		resolved, resolveErr := s.pageContexts.Resolve(ctx, *r.PageContext)
		if resolveErr != nil {
			return nil, errs.New(errs.CodeValidation, "page context is unavailable")
		}
		pageContextJSON, _ = json.Marshal(resolved)
		pageContextType, pageContextStatus, pageContextBytes = resolved.PageType, "resolved", len(pageContextJSON)
		logging.Info(ctx, "page context resolved", "page_type", resolved.PageType, "mode", resolved.Mode, "snapshot_bytes", pageContextBytes, "trusted_ref_count", len(resolved.TrustedRefs))
	}
	traceID := strings.TrimSpace(ac.TraceID)
	if traceID == "" {
		traceID = ac.RequestID
	}
	principal := ac.Principal
	if !principal.Valid() {
		principal = auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: ac.PrincipalID}
	}
	run := AgentRun{ID: uuid.NewString(), TenantID: ac.TenantID, UserID: ac.PrincipalID, PrincipalKind: string(principal.Kind), ClientSurface: ac.ClientSurface, Audience: ac.Audience, ConversationID: conversation.ID, ConversationRevision: conversation.Revision, TriggerMessageID: r.TriggerMessageID, AgentVersionID: conversation.AgentVersionID, ModelAliasOverride: r.ModelAlias, ReasoningEffort: r.ReasoningEffort, SessionID: ac.SessionID, AuthVersion: ac.AuthVersion, OriginRequestID: ac.RequestID, TraceID: traceID, PageContextJSON: pageContextJSON, PageContextType: pageContextType, PageContextStatus: pageContextStatus, PageContextBytes: pageContextBytes, Status: string(aiagentruntime.RunQueued), ExecutionMode: "normal", BudgetJSON: budgetJSON, IdempotencyKey: key, Revision: 1}
	var cancelledIDs []string
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize starts for this conversation, including the decision about which
		// unfinished Runs to supersede.
		var locked Conversation
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", conversation.ID).First(&locked).Error; e != nil {
			return e
		}
		if locked.Status != "active" || locked.Revision != conversation.Revision {
			return errs.New(errs.CodeRevisionConflict, "conversation changed while starting run")
		}
		var duplicate AgentRun
		if e := tx.Where("workflow_run_id IS NULL").Where("user_id=? AND idempotency_key=?", ac.PrincipalID, key).First(&duplicate).Error; e == nil {
			run = duplicate
			return nil
		} else if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		if _, err := commitMessageQueue(tx, &locked, s.now(), false, 0); err != nil {
			return err
		}
		run.ConversationRevision = locked.Revision
		var trigger ConversationMessage
		if err := tx.Select("id", "author_user_id", "tool_permission_mode").Where("conversation_id=? AND id=? AND role=? AND status=?", locked.ID, r.TriggerMessageID, "user", "committed").First(&trigger).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errs.New(errs.CodeNotFound, "trigger message not found")
			}
			return err
		}
		run.ToolPermissionMode = trigger.permissionModeFor(ac.PrincipalID)
		if r.ToolPermissionMode != nil {
			run.ToolPermissionMode = *r.ToolPermissionMode
		}
		var previous []AgentRun
		if e := tx.Where("conversation_id=? AND user_id=? AND status IN ?", conversation.ID, ac.PrincipalID,
			unfinishedRunStatuses).Order("id").Find(&previous).Error; e != nil {
			return e
		}
		for i := range previous {
			if e := s.cancelRunInTx(ctx, tx, &previous[i], previous[i].Revision, s.now(), ""); e != nil {
				return e
			}
			cancelledIDs = append(cancelledIDs, previous[i].ID)
		}
		return s.enqueueRun(ctx, tx, &run)
	})
	if err != nil {
		return nil, err
	}
	for _, id := range cancelledIDs {
		s.stopActiveRun(id)
	}
	return run, nil
}

func (s *AgentRuntimeService) Get(ctx context.Context, r AgentRunIDRequest) (any, error) {
	run, _, err := s.get(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	var steps []AgentStep
	if err = s.db.WithContext(ctx).Where("run_id=?", run.ID).Order("step_index ASC").Find(&steps).Error; err != nil {
		return nil, err
	}
	contextTokens := 0
	assemblyIndex := 0
	stepIndexes := make(map[string]int, len(steps))
	for _, step := range steps {
		stepIndexes[step.ID] = step.StepIndex
		if step.Type == "context_assemble" && step.Status == "completed" {
			var summary struct {
				EstimatedTokens int `json:"estimated_tokens"`
			}
			if json.Unmarshal(step.OutputSummary, &summary) == nil && summary.EstimatedTokens >= 0 {
				contextTokens = summary.EstimatedTokens
				assemblyIndex = step.StepIndex
			}
		}
	}
	var compaction AgentRunEvent
	err = s.db.WithContext(ctx).Where("run_id=? AND type=?", run.ID, "run.compaction_completed").Order("sequence DESC").First(&compaction).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err == nil && compaction.StepID != nil && stepIndexes[*compaction.StepID] > assemblyIndex {
		var payload struct {
			AfterEstimatedTokens *int `json:"after_estimated_tokens"`
		}
		if json.Unmarshal(compaction.Payload, &payload) == nil && payload.AfterEstimatedTokens != nil && *payload.AfterEstimatedTokens >= 0 {
			contextTokens = *payload.AfterEstimatedTokens
		}
	}
	var waitingTask int64
	if run.Status == string(aiagentruntime.RunPaused) {
		if err := s.db.WithContext(ctx).Model(&BackgroundTask{}).Where("run_id=? AND delivery_mode=? AND status IN ?", run.ID, TaskDeliveryWait, []string{TaskQueued, TaskRunning}).Count(&waitingTask).Error; err != nil {
			return nil, err
		}
	}
	detail := map[string]any{"run": run, "steps": steps, "context_used_tokens": contextTokens, "page_context": safePageContextProjection(run.PageContextJSON), "waiting_background_task": waitingTask > 0}
	if run.Status == "completed" || run.Status == "failed" || run.Status == "cancelled" {
		var terminal AgentRunEvent
		err := s.db.WithContext(ctx).Select("payload").Where("run_id=? AND type=?", run.ID, "run."+run.Status).Order("sequence DESC").Limit(1).Find(&terminal).Error
		if err != nil {
			return nil, err
		}
		var payload struct {
			FollowUpRunID string `json:"follow_up_run_id"`
		}
		if json.Unmarshal(terminal.Payload, &payload) == nil && payload.FollowUpRunID != "" {
			detail["follow_up_run_id"] = payload.FollowUpRunID
		}
	}
	return detail, nil
}

func safePageContextProjection(raw json.RawMessage) any {
	snapshot, err := pageContextSnapshot(raw)
	if err != nil || snapshot == nil {
		return nil
	}
	return map[string]any{"schema_version": snapshot.SchemaVersion, "page_type": snapshot.PageType, "route_name": snapshot.RouteName, "mode": snapshot.Mode, "trusted_refs": snapshot.TrustedRefs, "warnings": snapshot.Warnings}
}
func (s *AgentRuntimeService) List(ctx context.Context, r AgentRunListRequest) (any, error) {
	ac, err := runActor(ctx)
	if err != nil {
		return nil, err
	}
	r.Normalize()
	q := s.db.WithContext(ctx).Where("workflow_run_id IS NULL AND user_id=?", ac.PrincipalID)
	if r.Status != "" {
		q = q.Where("status=?", r.Status)
	}
	if r.ConversationID != "" {
		q = q.Where("conversation_id=?", r.ConversationID)
	}
	var total int64
	if err = q.Model(&AgentRun{}).Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []AgentRun
	err = q.Order("created_at DESC").Offset(r.Offset()).Limit(r.PageSize).Find(&rows).Error
	return pagination.NewResult(rows, total, r.Request), err
}
func (s *AgentRuntimeService) Events(ctx context.Context, r AgentRunEventsRequest) (any, error) {
	run, _, err := s.get(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if r.Limit == 0 {
		r.Limit = 200
	}
	var rows []AgentRunEvent
	err = s.db.WithContext(ctx).Where("run_id=? AND sequence>?", run.ID, r.AfterSequence).Order("sequence ASC").Limit(r.Limit + 1).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	more := len(rows) > r.Limit
	if more {
		rows = rows[:r.Limit]
	}
	next := r.AfterSequence
	if len(rows) > 0 {
		next = rows[len(rows)-1].Sequence
	}
	return map[string]any{"items": rows, "next_sequence": next, "has_more": more}, nil
}

func (s *AgentRuntimeService) Subscribe(ctx context.Context, r AgentRunEventsRequest) (any, error) {
	run, _, err := s.get(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	events := make(chan action.StreamEvent, 128)
	streamCtx, cancel := context.WithCancel(ctx)
	live, backlog, unsubscribe := s.addRunSubscriber(run.ID)
	go func() {
		defer close(events)
		defer unsubscribe()
		cursor := r.AfterSequence
		send := func(event AgentRunEvent) error {
			if event.Sequence <= cursor {
				return nil
			}
			select {
			case events <- action.StreamEvent{Event: event.Type, Data: event}:
				cursor = event.Sequence
				return nil
			case <-streamCtx.Done():
				return errRunStreamClosed
			}
		}
		_, terminal, err := s.replayRunEvents(streamCtx, run.ID, cursor, send)
		if err != nil || terminal {
			return
		}
		for _, event := range backlog {
			if send(event) != nil {
				return
			}
		}
		// A historical Run can have a canonical terminal message without a
		// terminal event. Close an already-ended stream after replay and expose
		// that message through the existing event envelope.
		var latest AgentRun
		if e := s.db.WithContext(streamCtx).Where("id=?", run.ID).First(&latest).Error; e == nil && (latest.Status == "completed" || latest.Status == "failed" || latest.Status == "cancelled") {
			_, terminal, replayErr := s.replayRunEvents(streamCtx, run.ID, cursor, send)
			if replayErr != nil || terminal {
				return
			}
			var stored AgentRunEvent
			if e := s.db.WithContext(streamCtx).Where("run_id=? AND type IN ?", run.ID, []string{"run.completed", "run.failed", "run.cancelled"}).Order("sequence DESC").First(&stored).Error; e == nil {
				return
			}
			payload, _ := json.Marshal(map[string]any{"terminal_message_id": latest.TerminalMessageID, "error_category": latest.ErrorCategory, "completion_reason": latest.CompletionReason, "user_message_key": latest.UserMessageKey, "retryable": latest.Retryable})
			_ = send(AgentRunEvent{ID: uuid.NewString(), RunID: run.ID, Sequence: cursor + 1, Type: "run." + latest.Status, Payload: payload, CreatedAt: s.now()})
			return
		}
		// A standalone worker executes the run in another process, so its live
		// pipe never reaches this subscriber; tail the persisted events instead.
		tail := time.NewTicker(150 * time.Millisecond)
		defer tail.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case <-tail.C:
				_, terminal, replayErr := s.replayRunEvents(streamCtx, run.ID, cursor, send)
				if replayErr != nil || terminal {
					return
				}
			case event, ok := <-live:
				if !ok {
					return
				}
				if (event.Type != "run.delta" && event.Type != "run.reasoning_delta") || event.Sequence > cursor+1 {
					_, terminal, replayErr := s.replayRunEvents(streamCtx, run.ID, cursor, send)
					if replayErr != nil || terminal {
						return
					}
				}
				if send(event) != nil {
					return
				}
				if isRunStreamEnd(event.Type) {
					return
				}
			}
		}
	}()
	return action.StreamResult{Events: events, Cancel: cancel}, nil
}

func (s *AgentRuntimeService) Cancel(ctx context.Context, r AgentRunIDRequest) (any, error) {
	run, _, err := s.get(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if run.WorkflowRunID != nil {
		return nil, errs.New(errs.CodeConflict, "请通过所属工作流控制该运行")
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		followUpID, err := s.startQueuedFollowUp(ctx, tx, run)
		if err != nil {
			return err
		}
		return s.cancelRunInTx(ctx, tx, run, r.Revision, s.now(), followUpID)
	})
	if err != nil {
		return nil, err
	}
	s.stopActiveRun(run.ID)
	return s.Get(ctx, AgentRunIDRequest{ID: run.ID})
}

// cancelRunInTx writes the terminal state and related facts in the caller's
// transaction. The caller stops the local execution only after commit.
func (s *AgentRuntimeService) cancelRunInTx(ctx context.Context, tx *gorm.DB, run *AgentRun, revision uint64, now time.Time, followUpID string) error {
	to := aiagentruntime.RunCancelled
	if err := aiagentruntime.ValidateRunTransition(aiagentruntime.RunStatus(run.Status), to); err != nil {
		return errs.New(errs.CodeConflict, err.Error())
	}
	category := string(aimodelruntime.ErrorCancelled)
	decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{Status: to, ErrorCategory: category})
	res := tx.Model(&AgentRun{}).Where("id=? AND revision=? AND status=?", run.ID, revision, run.Status).Updates(map[string]any{
		"status": string(to), "error_category": category, "finished_at": now,
		"terminal_protocol_version": decision.ProtocolVersion, "terminal_reason": decision.TerminalReason,
		"finalization_mode": decision.Mode, "retryable": decision.Retryable,
		"user_message_key": decision.UserMessageKey, "safe_summary": decision.SafeSummary,
		"lease_owner": "", "lease_expires_at": nil, "revision": gorm.Expr("revision+1"),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errs.New(errs.CodeConflict, "agent run revision conflict")
	}
	var activeSteps []AgentStep
	if e := tx.Where("run_id=? AND status IN ?", run.ID, []string{"running", "waiting"}).Order("step_index ASC").Find(&activeSteps).Error; e != nil {
		return e
	}
	for index := range activeSteps {
		step := &activeSteps[index]
		updated := tx.Model(&AgentStep{}).Where("id=? AND status IN ?", step.ID, []string{"running", "waiting"}).Updates(map[string]any{"status": "cancelled", "error_category": category, "finished_at": now})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected == 1 {
			if e := s.appendEvent(ctx, tx, run, "step.cancelled", &step.ID, map[string]any{"type": step.Type, "status": "cancelled", "error_category": category}); e != nil {
				return e
			}
		}
	}
	var pendingCaptures []PageCaptureRequest
	if e := tx.Where("run_id=? AND status=?", run.ID, PageCapturePending).Find(&pendingCaptures).Error; e != nil {
		return e
	}
	for index := range pendingCaptures {
		capture := &pendingCaptures[index]
		cancelledResult := &aitool.Result{
			CallID:        capture.ToolCallID,
			Status:        aitool.ResultStatusFailed,
			Summary:       "page capture was cancelled",
			ErrorCategory: "capture_cancelled",
		}
		resCapture := tx.Model(&PageCaptureRequest{}).Where("id=? AND status=?", capture.ID, PageCapturePending).Updates(map[string]any{
			"status":         PageCaptureCancelled,
			"error_category": "capture_cancelled",
			"updated_at":     now,
		})
		if resCapture.Error != nil {
			return resCapture.Error
		}
		if resCapture.RowsAffected == 1 {
			if e := s.tools.CompleteClientFulfillment(ctx, tx, capture.InvocationID, cancelledResult); e != nil {
				return e
			}
			if e := s.appendEvent(ctx, tx, run, aiagentruntime.RunEventCaptureSettled, &capture.StepID, map[string]any{
				"capture_request_id": capture.ID,
				"status":             PageCaptureCancelled,
				"error_category":     "capture_cancelled",
			}); e != nil {
				return e
			}
		}
	}
	var pendingTasks []BackgroundTask
	if e := tx.Where("run_id=? AND delivery_mode=? AND status IN ?", run.ID, TaskDeliveryWait, []string{TaskQueued, TaskRunning}).Find(&pendingTasks).Error; e != nil {
		return e
	}
	for index := range pendingTasks {
		task := &pendingTasks[index]
		if e := tx.Model(task).Where("status IN ?", []string{TaskQueued, TaskRunning}).Updates(map[string]any{"status": TaskCancelled, "safe_summary": "Task cancelled with Agent Run", "error_category": "cancelled", "finished_at": now, "lease_owner": "", "lease_expires_at": nil}).Error; e != nil {
			return e
		}
		if task.InvocationID != nil {
			if e := s.tools.CompleteClientFulfillment(ctx, tx, *task.InvocationID, taskToolResult(task, TaskCancelled, "", "Task cancelled with Agent Run", "cancelled")); e != nil {
				return e
			}
		}
	}
	operations, e := loadTerminalOperationSummary(tx, run.ID)
	if e != nil {
		return e
	}
	safeArgs := terminalSafeArgs(decision, operations)
	if e = tx.Model(&AgentRun{}).Where("id=?", run.ID).Updates(map[string]any{
		"completed_operation_count":  operations.Completed,
		"failed_operation_count":     operations.Failed,
		"unfinished_operation_count": operations.Unfinished,
		"safe_args":                  safeArgs,
	}).Error; e != nil {
		return e
	}
	payload := map[string]any{
		"error_category": category, "terminal_protocol_version": decision.ProtocolVersion,
		"terminal_reason": decision.TerminalReason, "finalization_mode": decision.Mode,
		"finalization_attempted": false, "retryable": decision.Retryable,
		"user_message_key": decision.UserMessageKey, "safe_args": safeArgs, "safe_summary": decision.SafeSummary,
		"completed_operation_count": operations.Completed, "failed_operation_count": operations.Failed,
		"unfinished_operation_count": operations.Unfinished,
	}
	if followUpID != "" {
		payload["follow_up_run_id"] = followUpID
	}
	if e := s.appendEvent(ctx, tx, run, "run.cancelled", nil, payload); e != nil {
		return e
	}
	if s.writer != nil {
		payload["run_id"], payload["status"] = run.ID, "cancelled"
		if _, e := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: agentRunTerminalEvent, AggregateType: "ai_agent_run", AggregateID: run.ID, AggregateVersion: int64(run.Revision + 1), Payload: payload}); e != nil {
			return e
		}
		return s.enqueuePendingDetachedDeliveries(ctx, tx, run.ConversationID)
	}
	return nil
}

func (s *AgentRuntimeService) registerActiveRun(id string, cancel context.CancelFunc) {
	s.runCancelsMu.Lock()
	defer s.runCancelsMu.Unlock()
	if s.runCancels == nil {
		s.runCancels = make(map[string]context.CancelFunc)
	}
	s.runCancels[id] = cancel
}

func (s *AgentRuntimeService) unregisterActiveRun(id string) {
	s.runCancelsMu.Lock()
	delete(s.runCancels, id)
	s.runCancelsMu.Unlock()
}

func (s *AgentRuntimeService) stopActiveRun(id string) {
	s.runCancelsMu.Lock()
	cancel := s.runCancels[id]
	s.runCancelsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *AgentRuntimeService) Resume(ctx context.Context, r AgentRunIDRequest) (any, error) {
	return s.requeue(ctx, r, false)
}
func (s *AgentRuntimeService) Retry(ctx context.Context, r AgentRunIDRequest) (any, error) {
	return s.requeue(ctx, r, true)
}
func (s *AgentRuntimeService) requeue(ctx context.Context, r AgentRunIDRequest, retry bool) (any, error) {
	run, ac, err := s.get(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if run.WorkflowRunID != nil {
		return nil, errs.New(errs.CodeConflict, "请通过所属工作流控制该运行")
	}

	if ac.AuthVersion != run.AuthVersion || ac.SessionID != run.SessionID {
		return nil, errs.New(errs.CodeForbidden, "run authorization changed")
	}
	from := aiagentruntime.RunStatus(run.Status)
	if retry && from != aiagentruntime.RunFailed {
		return nil, errs.New(errs.CodeConflict, "only failed runs can retry")
	}
	if !retry && from != aiagentruntime.RunWaitingConfirmation && from != aiagentruntime.RunPaused {
		return nil, errs.New(errs.CodeConflict, "run is not resumable")
	}
	if err = aiagentruntime.ValidateRunTransition(from, aiagentruntime.RunQueued); err != nil {
		return nil, err
	}
	return s.setQueued(ctx, run, r.Revision, agentRunResumeEvent)
}

func (s *AgentRuntimeService) setQueued(ctx context.Context, run *AgentRun, revision uint64, eventType string) (any, error) {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&AgentRun{}).Where("id=? AND revision=? AND status=?", run.ID, revision, run.Status).Updates(map[string]any{"status": "queued", "error_category": "", "lease_owner": "", "lease_expires_at": nil, "revision": gorm.Expr("revision+1")})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "agent run revision conflict")
		}
		if e := s.appendEvent(ctx, tx, run, "run.queued", nil, map[string]any{"resume": true}); e != nil {
			return e
		}
		if s.writer != nil {
			_, e := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: eventType, AggregateType: "ai_agent_run", AggregateID: run.ID, AggregateVersion: int64(run.Revision + 1), Payload: map[string]any{"run_id": run.ID}})
			return e
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, AgentRunIDRequest{ID: run.ID})
}

func (s *AgentRuntimeService) OnConfirmationPending(ctx context.Context, tx *gorm.DB, c *tooling.ToolConfirmation) error {
	if s.writer == nil {
		return nil
	}
	var scope tooling.ToolScope
	if err := tx.WithContext(ctx).Where("id=?", c.ScopeID).First(&scope).Error; err != nil || scope.AgentRunID == nil {
		return err
	}
	_, err := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: agentRunConfirmationTimeoutEvent, AggregateType: "ai_agent_run", AggregateID: *scope.AgentRunID, AggregateVersion: 1, Payload: map[string]any{"run_id": *scope.AgentRunID, "confirmation_id": c.ID, "expires_at": c.ExpiresAt}})
	return err
}
func (s *AgentRuntimeService) OnConfirmationDecided(ctx context.Context, c *tooling.ToolConfirmation) error {
	var scope tooling.ToolScope
	if err := s.db.WithContext(ctx).Where("id=?", c.ScopeID).First(&scope).Error; err != nil || scope.AgentRunID == nil {
		return err
	}
	var run AgentRun
	if err := s.db.WithContext(ctx).Where("id=? AND status=?", *scope.AgentRunID, "waiting_confirmation").First(&run).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	// A fast background task can already have resumed the Run and reached
	// its next confirmation before the previous approval request returns.
	var waiting int64
	if err := s.db.WithContext(ctx).Model(&AgentStep{}).Where("run_id=? AND status=? AND confirmation_id=?", run.ID, "waiting", c.ID).Count(&waiting).Error; err != nil || waiting == 0 {
		return err
	}
	_, err := s.setQueued(ctx, &run, run.Revision, agentRunResumeEvent)
	return err
}
func (s *AgentRuntimeService) OnConfirmationApprove(ctx context.Context, c *tooling.ToolConfirmation) error {
	var scope tooling.ToolScope
	if err := s.db.WithContext(ctx).Where("id=?", c.ScopeID).First(&scope).Error; err != nil || scope.AgentRunID == nil {
		return err
	}
	var run AgentRun
	if err := s.db.WithContext(ctx).Where("id=? AND status=?", *scope.AgentRunID, "waiting_confirmation").First(&run).Error; err != nil {
		return errs.New(errs.CodeConflict, "agent run is not waiting for confirmation")
	}
	valid, err := s.waitRevisionMatches(ctx, &run)
	if err != nil {
		return err
	}
	if !valid {
		return errs.New(errs.CodeRevisionConflict, "conversation changed while waiting for confirmation")
	}
	return nil
}
func (s *AgentRuntimeService) WakeExpiredConfirmation(ctx context.Context, runID string) (bool, error) {
	var run AgentRun
	if err := s.db.WithContext(ctx).Where("id=? AND status=?", runID, "waiting_confirmation").First(&run).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var step AgentStep
	if err := s.db.WithContext(ctx).Where("run_id=? AND status=? AND confirmation_id IS NOT NULL", run.ID, "waiting").Order("step_index DESC").First(&step).Error; err != nil {
		return false, err
	}
	var c tooling.ToolConfirmation
	if err := s.db.WithContext(ctx).Where("id=?", *step.ConfirmationID).First(&c).Error; err != nil {
		return false, err
	}
	if c.Status == tooling.ToolConfirmationPending && c.ExpiresAt.After(s.now()) {
		return false, nil
	}
	if auth.MustFromContext(ctx).TenantID == "" {
		ctx = auth.WithContext(ctx, &auth.Context{TenantID: run.TenantID, PrincipalID: run.UserID, Principal: auth.PrincipalRef{Kind: auth.PrincipalKind(run.PrincipalKind), ID: run.UserID}, ClientSurface: run.ClientSurface, Audience: run.Audience, Realm: auth.RealmTenant, Authenticated: true})
	}
	_, err := s.setQueued(ctx, &run, run.Revision, agentRunResumeEvent)
	return err == nil, err
}

func (s *AgentRuntimeService) appendEvent(ctx context.Context, tx *gorm.DB, run *AgentRun, eventType string, stepID *string, payload any) error {
	var locked AgentRun
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=?", run.ID).First(&locked).Error; err != nil {
		return err
	}
	p := s.eventPipe(run.ID)
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.pending) > 0 && p.staged == 0 {
		if err := tx.CreateInBatches(p.pending, 128).Error; err != nil {
			return err
		}
		p.staged = len(p.pending)
	}
	var last uint64
	if err := tx.Model(&AgentRunEvent{}).Where("run_id=?", run.ID).Select("COALESCE(MAX(sequence),0)").Scan(&last).Error; err != nil {
		p.staged = 0
		return err
	}
	body, _ := json.Marshal(payload)
	event := AgentRunEvent{ID: uuid.NewString(), TenantID: run.TenantID, RunID: run.ID, Sequence: last + 1, Type: eventType, StepID: stepID, Payload: body}
	if err := tx.Create(&event).Error; err != nil {
		p.staged = 0
		return err
	}
	if p.next < event.Sequence {
		p.next = event.Sequence
	}
	if p.barrier == nil {
		p.barrier = make(chan struct{})
	}
	s.publishCommittedEvent(ctx, event)
	return nil
}

func (s *AgentRuntimeService) claim(ctx context.Context, runID, worker string) (*AgentRun, bool, error) {
	var run AgentRun
	trustedTenant := auth.MustFromContext(ctx).TenantID
	if trustedTenant == "" {
		return nil, false, errs.New(errs.CodeUnauthorized, "tenant context required")
	}
	now := s.now()
	expires := now.Add(s.leaseDuration)
	noop := false
	reclaimed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", runID).First(&run).Error; e != nil {
			return e
		}
		if run.WorkflowRunID != nil || run.Status != "queued" && !(run.Status == "running" && (run.LeaseExpiresAt == nil || run.LeaseExpiresAt.Before(now))) {
			noop = true
			return nil
		}
		reclaimed = run.Status == "running"
		res := tx.Model(&AgentRun{}).Where("id=? AND revision=?", run.ID, run.Revision).Updates(map[string]any{"status": "running", "lease_owner": worker, "lease_expires_at": expires, "started_at": gorm.Expr("COALESCE(started_at, ?)", now), "revision": gorm.Expr("revision+1")})
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "agent run lease conflict")
		}
		run.Status = "running"
		run.LeaseOwner = worker
		run.LeaseExpiresAt = &expires
		if run.StartedAt == nil {
			startedAt := now
			run.StartedAt = &startedAt
		}
		run.Revision++
		return s.appendEvent(ctx, tx, &run, "run.started", nil, map[string]any{"worker": worker})
	})
	if noop {
		return nil, false, nil
	}
	return &run, reclaimed, err
}

func (s *AgentRuntimeService) newStep(ctx context.Context, run *AgentRun, t aiagentruntime.StepType, input any) (*AgentStep, error) {
	if !aiagentruntime.ValidStepType(t) {
		return nil, fmt.Errorf("invalid step type")
	}
	body, _ := json.Marshal(input)
	now := s.now()
	step := AgentStep{ID: uuid.NewString(), TenantID: run.TenantID, RunID: run.ID, StepIndex: run.CurrentStep + 1, Type: string(t), Status: "running", InputSummary: body, OutputSummary: json.RawMessage(`{}`), CreatedAt: now, StartedAt: &now}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if e := tx.Create(&step).Error; e != nil {
			return e
		}
		res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).Updates(map[string]any{"current_step": step.StepIndex, "revision": gorm.Expr("revision+1")})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "agent run lease changed")
		}
		run.CurrentStep = step.StepIndex
		return s.appendEvent(ctx, tx, run, "step.started", &step.ID, map[string]any{"type": step.Type, "index": step.StepIndex})
	})
	return &step, err
}
func (s *AgentRuntimeService) finishStep(ctx context.Context, run *AgentRun, step *AgentStep, status string, output any, category string) error {
	if err := aiagentruntime.ValidateStepTransition(aiagentruntime.StepStatus(step.Status), aiagentruntime.StepStatus(status)); err != nil {
		return errs.New(errs.CodeConflict, err.Error())
	}
	body, _ := json.Marshal(output)
	now := s.now()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&AgentStep{}).Where("id=? AND status IN ?", step.ID, []string{"running", "waiting"}).Updates(map[string]any{"status": status, "output_summary": body, "error_category": category, "finished_at": now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "agent step status changed")
		}
		step.Status = status
		event := "step.completed"
		if status == "failed" {
			event = "step.failed"
		}
		if status == "waiting" {
			event = "step.waiting"
		}
		return s.appendEvent(ctx, tx, run, event, &step.ID, map[string]any{"type": step.Type, "status": status, "error_category": category})
	})
}

func safeSummary(values map[string]any) map[string]any { return values }

func (s *AgentRuntimeService) Execute(ctx context.Context, runID, worker string) (resultErr error) {
	run, reclaimed, err := s.claim(ctx, runID, worker)
	if err != nil {
		return err
	}
	if run == nil {
		return nil
	}
	defer func() {
		if resultErr != nil {
			if cancelled, checkErr := s.runAlreadyCancelled(context.WithoutCancel(ctx), run.ID); checkErr == nil && cancelled {
				resultErr = nil
			}
		}
	}()
	execCtx, cancelExecution := context.WithCancel(ctx)
	defer cancelExecution()
	s.registerActiveRun(run.ID, cancelExecution)
	defer s.unregisterActiveRun(run.ID)
	if cancelled, err := s.runAlreadyCancelled(ctx, run.ID); err != nil || cancelled {
		return err
	}
	go s.heartbeatLease(execCtx, cancelExecution, run.ID, worker)
	ctx = execCtx
	if s.authorization == nil {
		return s.fail(ctx, run, "authorization_unavailable")
	}
	principal := auth.PrincipalRef{Kind: auth.PrincipalKind(run.PrincipalKind), ID: run.UserID}
	if !principal.Valid() {
		return s.fail(ctx, run, "principal_context_invalid")
	}
	snapshot, authErr := s.authorization.LoadAuthorization(ctx, auth.AuthorizationRequest{TenantID: run.TenantID, Principal: principal, PrincipalID: run.UserID, SessionID: run.SessionID, Realm: auth.RealmTenant, AuthVersion: run.AuthVersion, Audience: run.Audience, ClientSurface: run.ClientSurface})
	if authErr != nil || snapshot.AuthVersion != run.AuthVersion {
		return s.fail(ctx, run, "authorization_changed")
	}
	ctx = auth.WithContext(ctx, &auth.Context{RequestID: run.OriginRequestID, TraceID: run.TraceID, TenantID: snapshot.TenantID, Principal: principal, PrincipalID: snapshot.PrincipalID, Audience: snapshot.Audience, ClientSurface: snapshot.ClientSurface, SessionID: snapshot.SessionID, OrgID: snapshot.OrgID, DeptID: snapshot.DeptID, Roles: snapshot.Roles, Permissions: snapshot.Permissions, AuthVersion: snapshot.AuthVersion, Realm: auth.RealmTenant, Client: "agent", AgentRunID: run.ID, Authenticated: true})
	ctx = withDocumentResolveCache(ctx)
	pageSnapshot, pageErr := pageContextSnapshot(run.PageContextJSON)
	if pageErr != nil {
		return s.fail(ctx, run, "page_context_invalid")
	}
	if pageSnapshot != nil {
		ctx = pagecontext.WithSnapshot(ctx, pageSnapshot)
	}
	if err := s.syncModelUsage(ctx, run); err != nil {
		return err
	}
	if recovered, err := s.recoverRefusalFinalization(ctx, run); err != nil {
		return err
	} else if recovered {
		return nil
	}
	if recovered, err := s.recoverTerminalFinalization(ctx, run); err != nil {
		return err
	} else if recovered {
		return nil
	}
	if recovered, err := s.recoverFinalAnswer(ctx, run); err != nil {
		return err
	} else if recovered {
		return s.completeWithReason(ctx, run, "")
	}
	if reclaimed {
		// An uncommitted model/tool turn cannot be replayed safely after a crash.
		// Durable final messages were recovered above; close any remaining work.
		var unfinished []AgentStep
		if err := s.db.WithContext(ctx).Where("run_id=? AND status IN ?", run.ID, []string{"running", "waiting"}).Find(&unfinished).Error; err != nil {
			return err
		}
		if len(unfinished) > 0 {
			for i := range unfinished {
				if err := s.finishStep(ctx, run, &unfinished[i], "failed", map[string]any{"recovered": true}, "execution_interrupted"); err != nil {
					return err
				}
			}
			return s.fail(ctx, run, "execution_interrupted")
		}
	}
	startedAt := s.now()
	if run.StartedAt != nil {
		startedAt = *run.StartedAt
	}
	version, err := agentpkg.GetVersion(ctx, s.db.WithContext(ctx), run.AgentVersionID)
	if err != nil {
		return s.fail(ctx, run, "agent_version_unavailable")
	}
	if run.ModelAliasOverride != "" {
		version.ModelAlias = run.ModelAliasOverride
	}
	ctx = aimodelruntime.WithModelAlias(ctx, version.ModelAlias)
	if s.contextBudget == nil {
		return s.fail(ctx, run, "model_context_budget_unavailable")
	}
	modelBudget, err := s.contextBudget.ModelTurnBudget(ctx, version.ModelAlias)
	if err != nil {
		if errs.StableCategory(err) == aimodel.ContextBudgetInvalid {
			return s.fail(ctx, run, aimodel.ContextBudgetInvalid)
		}
		return s.fail(ctx, run, "model_context_budget_unavailable")
	}
	tdb, scopeErr := s.db.Tenant(ctx)
	if scopeErr != nil {
		return s.fail(ctx, run, "tenant_context_unavailable")
	}
	conversations, queryErr := tenantdata.TenantRaw[Conversation](tdb, `SELECT * FROM ai_conversations WHERE tenant_id=? AND id=? LIMIT 1`, run.ConversationID)
	if queryErr != nil || len(conversations) != 1 {
		return s.fail(ctx, run, "conversation_unavailable")
	}
	conversation := conversations[0]
	if conversation.Purpose == ConversationPurposeWorkspace && version.Kind == agentpkg.AgentVersionKindPreview {
		return s.fail(ctx, run, "preview_version_forbidden")
	}
	agentRow, err := agentpkg.GetForRuntime(ctx, s.db.WithContext(ctx), version.AgentID, conversation.Purpose == ConversationPurposeBuilderPreview)
	if err != nil {
		return s.fail(ctx, run, "agent_unavailable")
	}
	if agentRow.Status == "disabled" {
		return s.fail(ctx, run, "agent_unavailable")
	}
	var policy aimemory.Policy
	memoryDisabled := conversation.Temporary || conversation.Purpose != ConversationPurposeWorkspace || conversation.OwnerUserID != run.UserID || json.Unmarshal(version.MemoryPolicy, &policy) != nil || !policy.Enabled || policy.Validate() != nil
	if !memoryDisabled && s.nativeMemoryAuth != nil {
		_, grantErr := s.nativeMemoryAuth.Resolve(ctx, &agentRow.ID, conversation.MemoryProjectID)
		memoryDisabled = grantErr != nil
	}
	trustedContext, err := s.resolveRuntimeContext(ctx, run, &conversation, &agentRow, memoryDisabled)
	if err != nil {
		return s.finalizeSafeFailure(ctx, run, "runtime_context_failed", version.ModelAlias, startedAt)
	}
	if trustedContext.Locale != "" {
		localizedActor := *auth.MustFromContext(ctx)
		localizedActor.Language = trustedContext.Locale
		ctx = auth.WithContext(ctx, &localizedActor)
	}
	trustedContext.AutoMemoryEnabled = trustedContext.AutoMemoryEnabled && !memoryDisabled
	trustedContext.MemoryProjectID = conversation.MemoryProjectID
	ctx = runtimecontext.WithTrusted(ctx, trustedContext)
	saved := false
	if trustedContext.AutoMemoryEnabled && s.immediateMemory != nil {
		var writeErr error
		saved, writeErr = s.immediateMemory(ctx, run.ID)
		if writeErr != nil {
			logging.Warn(ctx, "immediate memory unavailable", "run_id", run.ID)
		}
	}
	scopeID, err := s.ensureToolScope(ctx, run, &agentRow)
	if err != nil {
		return s.fail(ctx, run, "tool_scope_failed")
	}
	resumedConfirmation, err := s.resumeConfirmation(ctx, run)
	if err != nil {
		return err
	}
	if run.Status != "running" {
		return nil
	}
	resumedPageCapture, err := s.resumePageCapture(ctx, run)
	if err != nil {
		return err
	}
	if run.Status != "running" {
		return nil
	}
	resumedTask, err := s.resumeBackgroundTask(ctx, run)
	if err != nil {
		return err
	}
	if run.Status != "running" {
		return nil
	}
	waiting, queuedToolResultsPending, queueErr := s.continueDeferredConfirmationQueue(ctx, run, scopeID)
	if queueErr != nil {
		return s.fail(ctx, run, "deferred_confirmation_queue_failed")
	}
	if waiting {
		return nil
	}
	_ = resumedConfirmation
	_ = resumedPageCapture
	_ = resumedTask
	_ = queuedToolResultsPending
	effective, err := agentpkg.ResolveInstructions(ctx, s.contracts, s.settings, &agentRow, version.TenantInstructions)
	if err != nil {
		return s.fail(ctx, run, "agent_contract_unavailable")
	}
	var repetition aiagentruntime.ToolCallRepetition
	err = einoadapter.RunTurnLoop(ctx, func(ctx context.Context) (bool, error) {
		if cancelled, err := s.runAlreadyCancelled(ctx, run.ID); err != nil || cancelled {
			return false, err
		}
		if ctx.Err() != nil {
			if cancelled, err := s.runAlreadyCancelled(context.WithoutCancel(ctx), run.ID); err != nil || cancelled {
				return false, err
			}
			return false, ctx.Err()
		}
		previousRevision := run.ConversationRevision
		if err := s.drainAtTurnBoundary(ctx, run); err != nil {
			return false, err
		}
		if run.ConversationRevision != previousRevision {
			repetition = aiagentruntime.ToolCallRepetition{}
		}
		messages, err := s.runtimeMessages(ctx, run, version.ModelAlias)
		if err != nil {
			return false, s.finalizeSafeFailure(ctx, run, documentRuntimeCategory(err), version.ModelAlias, startedAt)
		}
		snapshotID := run.ContextSnapshotID
		metadata := map[string]string{"agent_id": agentRow.ID, "agent_run_id": run.ID, "has_tenant_supplement": fmt.Sprint(effective.HasTenantSupplement)}
		if effective.ContractKey != "" {
			metadata["contract_key"], metadata["contract_version"] = effective.ContractKey, effective.ContractVersion
		}
		instructions := effective.Text
		if saved {
			instructions += "\n\n" + prompt.MustGet("ai/memory-saved")
		} else {
			instructions += "\n\n" + prompt.MustGet("ai/memory-unconfirmed")
		}
		for _, section := range [][]aimodelruntime.Message{
			injectTrustedRuntimeContext(nil, trustedContext),
			injectPageContext(nil, pageSnapshot),
		} {
			for _, message := range section {
				for _, part := range message.Content {
					if part.Type == aimodelruntime.PartInputText {
						instructions += "\n\n" + part.Text
					}
				}
			}
		}
		if catalog, catalogErr := s.tools.CapabilityCatalog(ctx, scopeID); catalogErr == nil && len(catalog) > 0 {
			domains := make([]string, 0, len(catalog))
			for _, entry := range catalog {
				domains = append(domains, fmt.Sprintf("%s（%d 个工具）", entry.Capability, entry.Tools))
			}
			instructions += "\n\n" + prompt.Render("ai/tool-catalog", map[string]any{"Payload": strings.Join(domains, "、")})
		}
		request := aimodelruntime.GenerateRequest{ModelAlias: version.ModelAlias, ReasoningEffort: run.ReasoningEffort, ToolScopeID: scopeID, EnableTools: true, Instructions: instructions, Messages: messages, Metadata: metadata}
		estimatedInput, estimateErr := s.estimateRuntimeRequest(ctx, request)
		if estimateErr != nil {
			return false, s.fail(ctx, run, "model_context_budget_unavailable")
		}
		maxOutput := int64(modelBudget.ReservedOutputTokens)
		request.MaxOutputTokens = &maxOutput
		step, err := s.newStep(ctx, run, aiagentruntime.StepModel, map[string]any{"message_count": len(messages), "context_snapshot_id": snapshotID, "estimated_input_tokens": estimatedInput, "max_output_tokens": maxOutput})
		if err != nil {
			return false, err
		}
		// Each provider connection has its own timeout. The Run has no turn count
		// or cumulative duration budget; cancellation remains authoritative.
		request.TimeoutMS = 300000
		response, reasoningText, waitMode, callErr := s.runEinoTurn(ctx, run, step, version, request, modelBudget.AvailableTokens, &repetition)
		if ctx.Err() != nil {
			if cancelled, err := s.runAlreadyCancelled(context.WithoutCancel(ctx), run.ID); err != nil || cancelled {
				return false, err
			}
		}
		run.ModelCalls++
		terminalCtx, cancelTerminal := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if e := s.attachModelInvocation(terminalCtx, run, step, response.InvocationID); e != nil {
			cancelTerminal()
			return false, e
		}
		if e := s.syncModelUsage(terminalCtx, run); e != nil {
			cancelTerminal()
			return false, e
		}
		if waitMode != toolWaitNone && callErr == nil {
			cancelTerminal()
			_ = s.finishStep(ctx, run, step, "completed", map[string]any{"finish_reason": response.FinishReason, "output_items": len(response.Output)}, "")
			if waitMode == toolWaitPageCapture {
				if err := s.finalizePageCaptureWait(ctx, run); err != nil {
					return false, s.fail(ctx, run, "capture_wait_persist_failed")
				}
				return false, nil
			}
			if waitMode == toolWaitBackgroundTask {
				if err := s.finalizeBackgroundTaskWait(ctx, run); err != nil {
					return false, s.fail(ctx, run, "background_task_wait_persist_failed")
				}
				return false, nil
			}
			if err := s.finalizeConfirmationWait(ctx, run); err != nil {
				return false, s.fail(ctx, run, "confirmation_wait_persist_failed")
			}
			return false, nil
		}
		if callErr != nil {
			category := logTurnFailure(terminalCtx, run, step, callErr)
			if err := s.finishStep(terminalCtx, run, step, "failed", map[string]any{}, category); err != nil {
				cancelTerminal()
				return false, err
			}
			err := s.terminateModelError(terminalCtx, run, category, callErr)
			cancelTerminal()
			return false, err
		}
		cancelTerminal()
		toolCalls := []aimodelruntime.OutputItem{}
		text := ""
		refusalText := ""
		for _, item := range response.Output {
			if item.Type == aimodelruntime.PartOutputText {
				text += item.Text
			}
			if item.Type == aimodelruntime.PartRefusal {
				refusalText += item.Text
			}
			if item.Type == aimodelruntime.PartToolCall {
				toolCalls = append(toolCalls, item)
			}
		}
		if response.FinishReason == aimodelruntime.FinishContentFilter || strings.TrimSpace(refusalText) != "" {
			if strings.TrimSpace(refusalText) == "" {
				refusalText = text
			}
			if strings.TrimSpace(refusalText) == "" {
				_ = s.finishStep(ctx, run, step, "failed", map[string]any{"finish_reason": response.FinishReason, "refusal_text_available": false}, string(aimodelruntime.ErrorContentFiltered))
				return false, s.fail(ctx, run, string(aimodelruntime.ErrorContentFiltered))
			}
			decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{
				Status: aiagentruntime.RunFailed, ErrorCategory: string(aimodelruntime.ErrorContentFiltered), HasSafeRefusalText: true,
			})
			if persistErr := s.markRefusalDetected(ctx, run, decision); persistErr != nil {
				return false, persistErr
			}
			messageID, commitErr := s.commitTerminalMessage(ctx, run, refusalText, "run-refusal:"+run.ID, startedAt)
			if commitErr != nil {
				_ = s.finishStep(ctx, run, step, "failed", map[string]any{"finish_reason": response.FinishReason, "fallback": "notice_only"}, "finalize_failed")
				return false, s.fail(ctx, run, "finalize_failed")
			}
			run.TerminalMessageID = &messageID
			_ = s.finishStep(ctx, run, step, "completed", map[string]any{"finish_reason": response.FinishReason, "refusal_text_committed": true, "terminal_message_id": messageID}, "")
			return false, s.terminalWithDecision(ctx, run, string(decision.Status), "", decision.CompletionReason, true, decision)
		}
		if len(toolCalls) == 0 {
			if cancelled, err := s.runAlreadyCancelled(ctx, run.ID); err != nil || cancelled {
				return false, err
			}
			if strings.TrimSpace(text) == "" {
				_ = s.finishStep(ctx, run, step, "failed", map[string]any{"finish_reason": response.FinishReason}, "model_empty_output")
				return false, s.fail(ctx, run, "model_empty_output")
			}
			_ = s.finishStep(ctx, run, step, "completed", map[string]any{"finish_reason": response.FinishReason, "output_items": len(response.Output)}, "")
			return false, s.commitFinalAnswer(ctx, run, text, reasoningText, startedAt, "")
		}
		_ = s.finishStep(ctx, run, step, "completed", map[string]any{"finish_reason": response.FinishReason, "output_items": len(response.Output)}, "")
		return true, nil
	})
	if err != nil {
		if cancelled, checkErr := s.runAlreadyCancelled(context.WithoutCancel(ctx), run.ID); checkErr == nil && cancelled {
			return nil
		}
	}
	return err
}

func (s *AgentRuntimeService) runAlreadyCancelled(ctx context.Context, runID string) (bool, error) {
	var run AgentRun
	if err := s.db.WithContext(ctx).Select("status").Where("id=?", runID).First(&run).Error; err != nil {
		return false, err
	}
	return run.Status == string(aiagentruntime.RunCancelled), nil
}

func (s *AgentRuntimeService) estimateRuntimeRequest(ctx context.Context, request aimodelruntime.GenerateRequest) (int, error) {
	estimate := request
	if estimate.EnableTools && s.tools != nil {
		_, definitions, err := s.tools.ProjectModelTools(ctx, estimate.ToolScopeID)
		if err != nil {
			return 0, err
		}
		estimate.Tools = definitions
	}
	return s.contextBudget.EstimateRequestTokens(ctx, estimate)
}

func (s *AgentRuntimeService) syncModelUsage(ctx context.Context, run *AgentRun) error {
	var usage struct {
		InputTokens  int64 `gorm:"column:input_tokens"`
		OutputTokens int64 `gorm:"column:output_tokens"`
	}
	if err := s.db.WithContext(ctx).Model(&modelruntime.ModelInvocation{}).
		Where("agent_run_id=?", run.ID).
		Select("COALESCE(SUM(input_tokens),0) AS input_tokens, COALESCE(SUM(output_tokens),0) AS output_tokens").
		Scan(&usage).Error; err != nil {
		return err
	}
	if usage.InputTokens > run.InputTokens {
		run.InputTokens = usage.InputTokens
	}
	if usage.OutputTokens > run.OutputTokens {
		run.OutputTokens = usage.OutputTokens
	}
	return s.persistCounters(ctx, run)
}

func (s *AgentRuntimeService) markFinalizationAttempted(ctx context.Context, run *AgentRun, decision aiagentruntime.TerminalDecision, category string) error {
	if run.FinalizationAttempted {
		return errs.New(errs.CodeConflict, "agent run finalization already attempted")
	}
	updates := map[string]any{
		"finalization_attempted":    true,
		"finalization_mode":         decision.Mode,
		"terminal_protocol_version": decision.ProtocolVersion,
		"terminal_reason":           decision.TerminalReason,
		"retryable":                 decision.Retryable,
		"user_message_key":          decision.UserMessageKey,
		"safe_summary":              decision.SafeSummary,
		"error_category":            category,
		"revision":                  gorm.Expr("revision+1"),
	}
	res := s.db.WithContext(ctx).Model(&AgentRun{}).
		Where("id=? AND status=? AND lease_owner=? AND finalization_attempted=?", run.ID, "running", run.LeaseOwner, false).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errs.New(errs.CodeConflict, "agent run finalization attempt changed")
	}
	run.FinalizationAttempted = true
	run.FinalizationMode = string(decision.Mode)
	run.TerminalProtocolVersion = decision.ProtocolVersion
	run.TerminalReason = decision.TerminalReason
	run.Retryable = decision.Retryable
	run.UserMessageKey = decision.UserMessageKey
	run.SafeSummary = decision.SafeSummary
	run.ErrorCategory = category
	return nil
}

func (s *AgentRuntimeService) markRefusalDetected(ctx context.Context, run *AgentRun, decision aiagentruntime.TerminalDecision) error {
	category := string(aimodelruntime.ErrorContentFiltered)
	updates := map[string]any{
		"error_category": category, "terminal_protocol_version": decision.ProtocolVersion,
		"terminal_reason": decision.TerminalReason, "completion_reason": decision.CompletionReason,
		"finalization_mode": decision.Mode, "retryable": decision.Retryable,
		"user_message_key": decision.UserMessageKey, "safe_summary": decision.SafeSummary,
		"revision": gorm.Expr("revision+1"),
	}
	res := s.db.WithContext(ctx).Model(&AgentRun{}).
		Where("id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errs.New(errs.CodeConflict, "agent run refusal state changed")
	}
	run.ErrorCategory = category
	run.TerminalProtocolVersion = decision.ProtocolVersion
	run.TerminalReason = decision.TerminalReason
	run.CompletionReason = decision.CompletionReason
	run.FinalizationMode = string(decision.Mode)
	run.Retryable = decision.Retryable
	run.UserMessageKey = decision.UserMessageKey
	run.SafeSummary = decision.SafeSummary
	return nil
}

func (s *AgentRuntimeService) finalizeSafeFailure(ctx context.Context, run *AgentRun, category, modelAlias string, startedAt time.Time) error {
	operations, err := loadTerminalOperationSummary(s.db.WithContext(ctx), run.ID)
	if err != nil {
		return s.fail(ctx, run, category)
	}
	canUseModel := s.invocations != nil && s.conversations != nil && s.contextBudget != nil && !run.FinalizationAttempted
	decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{
		Status: aiagentruntime.RunFailed, ErrorCategory: category, CanUseModel: canUseModel,
		CompletedOperations: operations.Completed,
	})
	if decision.Mode != aiagentruntime.FinalizationModel {
		return s.fail(ctx, run, category)
	}
	locale := ""
	if actor, ok := auth.FromContext(ctx); ok {
		locale = actor.Language
	}
	envelope, err := json.Marshal(aiagentruntime.BuildFailureEnvelope(decision, aiagentruntime.TerminalOperationSummary{
		Completed: operations.Completed, Failed: operations.Failed, Unfinished: operations.Unfinished,
	}, locale))
	if err != nil {
		return s.fail(ctx, run, category)
	}
	request := safeTerminalRequest(modelAlias, run.ID, envelope)
	estimatedInput, err := s.estimateRuntimeRequest(ctx, request)
	if err != nil {
		return s.fail(ctx, run, category)
	}
	modelBudget, err := s.contextBudget.ModelTurnBudget(ctx, modelAlias)
	if err != nil || estimatedInput >= modelBudget.AvailableTokens {
		return s.fail(ctx, run, category)
	}
	maxOutput := int64(512)
	if int64(modelBudget.ReservedOutputTokens) < maxOutput {
		maxOutput = int64(modelBudget.ReservedOutputTokens)
	}
	if maxOutput < 128 {
		return s.fail(ctx, run, category)
	}
	request.MaxOutputTokens = &maxOutput
	if err = s.markFinalizationAttempted(ctx, run, decision, category); err != nil {
		return err
	}
	step, err := s.newStep(ctx, run, aiagentruntime.StepFinalize, map[string]any{
		"terminal_protocol_version": decision.ProtocolVersion, "terminal_reason": decision.TerminalReason,
		"finalization_mode": decision.Mode, "retryable": decision.Retryable,
		"completed_operation_count": operations.Completed, "max_output_tokens": maxOutput,
	})
	if err != nil {
		return s.fail(ctx, run, category)
	}
	value, callErr := s.invocations.Generate(ctx, request)
	response, responseOK := asGenerateResponse(value)
	if callErr == nil && !responseOK {
		callErr = &aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorResponseMismatch, Message: "invalid terminal finalization response"}
	}
	run.ModelCalls++
	terminalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.attachModelInvocationMode(terminalCtx, run, step, response.InvocationID, "generate")
	_ = s.syncModelUsage(terminalCtx, run)
	if callErr != nil {
		stepCategory := logTurnFailure(terminalCtx, run, step, callErr)
		_ = s.finishStep(terminalCtx, run, step, "failed", map[string]any{"fallback": "template"}, stepCategory)
		return s.fail(terminalCtx, run, category)
	}
	text, hasToolCall, hasRefusal := terminalResponseText(response)
	if strings.TrimSpace(text) == "" || hasToolCall || hasRefusal || response.FinishReason == aimodelruntime.FinishContentFilter {
		_ = s.finishStep(terminalCtx, run, step, "failed", map[string]any{"fallback": "template", "tool_calls_ignored": hasToolCall}, "finalization_invalid_output")
		return s.fail(terminalCtx, run, category)
	}
	messageID, err := s.commitTerminalMessage(terminalCtx, run, text, "run-terminal-final:"+run.ID, startedAt)
	if err != nil {
		_ = s.finishStep(terminalCtx, run, step, "failed", map[string]any{"fallback": "notice_only"}, "finalize_failed")
		return s.fail(terminalCtx, run, "finalize_failed")
	}
	run.TerminalMessageID = &messageID
	_ = s.finishStep(terminalCtx, run, step, "completed", map[string]any{"message_committed": true, "terminal_message_id": messageID}, "")
	return s.terminalWithDecision(terminalCtx, run, "failed", category, "", true, decision)
}

func safeTerminalRequest(modelAlias, runID string, envelope []byte) aimodelruntime.GenerateRequest {
	return aimodelruntime.GenerateRequest{
		ModelAlias:   modelAlias,
		EnableTools:  false,
		ToolChoice:   &aimodelruntime.ToolChoice{Mode: "none"},
		Instructions: prompt.MustGet("ai/safe-terminal-finalization"),
		Messages: []aimodelruntime.Message{{
			Role:    aimodelruntime.RoleUser,
			Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: string(envelope)}},
		}},
		Metadata: map[string]string{
			"agent_run_id": runID, "terminal_protocol_version": aiagentruntime.TerminalProtocolVersion, "finalization": "safe_failure",
		},
	}
}

func terminalResponseText(response aimodelruntime.GenerateResponse) (text string, hasToolCall, hasRefusal bool) {
	for _, item := range response.Output {
		switch item.Type {
		case aimodelruntime.PartOutputText:
			text += item.Text
		case aimodelruntime.PartToolCall:
			hasToolCall = true
		case aimodelruntime.PartRefusal:
			hasRefusal = true
		}
	}
	return text, hasToolCall, hasRefusal
}

func (s *AgentRuntimeService) commitTerminalMessage(ctx context.Context, run *AgentRun, text, idempotencyKey string, startedAt time.Time) (string, error) {
	message, err := s.conversations.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "assistant", idempotencyKey, []aimodelruntime.ContentPart{{Type: aimodelruntime.PartOutputText, Text: text}})
	if err != nil {
		return "", err
	}
	logging.Info(ctx, "agent terminal message persisted", "agent_first_delta_latency_ms", s.now().Sub(startedAt).Milliseconds(), "finalization_mode", run.FinalizationMode)
	return message.ID, nil
}

func (s *AgentRuntimeService) findRunMessage(ctx context.Context, run *AgentRun, key string) (*ConversationMessage, error) {
	var message ConversationMessage
	err := s.db.WithContext(ctx).Where("conversation_id=? AND run_id=? AND idempotency_key=? AND status=?", run.ConversationID, run.ID, key, "committed").First(&message).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &message, nil
}

func (s *AgentRuntimeService) recoverTerminalFinalization(ctx context.Context, run *AgentRun) (bool, error) {
	if !run.FinalizationAttempted || run.Status != "running" {
		return false, nil
	}
	message, err := s.findRunMessage(ctx, run, "run-terminal-final:"+run.ID)
	if err != nil {
		return false, err
	}
	if message == nil {
		return true, s.fail(ctx, run, run.ErrorCategory)
	}
	run.TerminalMessageID = &message.ID
	decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{Status: aiagentruntime.RunFailed, ErrorCategory: run.ErrorCategory, CanUseModel: true})
	return true, s.terminalWithDecision(ctx, run, "failed", run.ErrorCategory, "", true, decision)
}

func (s *AgentRuntimeService) recoverRefusalFinalization(ctx context.Context, run *AgentRun) (bool, error) {
	if run.Status != "running" || run.ErrorCategory != string(aimodelruntime.ErrorContentFiltered) || run.TerminalReason != "safety_refusal" {
		return false, nil
	}
	decision := aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{
		Status: aiagentruntime.RunFailed, ErrorCategory: string(aimodelruntime.ErrorContentFiltered), HasSafeRefusalText: true,
	})
	message, err := s.findRunMessage(ctx, run, "run-refusal:"+run.ID)
	if err != nil {
		return false, err
	}
	if message == nil {
		return true, s.fail(ctx, run, string(aimodelruntime.ErrorContentFiltered))
	}
	run.TerminalMessageID = &message.ID
	return true, s.terminalWithDecision(ctx, run, string(decision.Status), "", decision.CompletionReason, true, decision)
}

func (s *AgentRuntimeService) commitFinalAnswer(ctx context.Context, run *AgentRun, text, reasoning string, startedAt time.Time, completionReason string) error {
	finalStep, stepErr := s.newStep(ctx, run, aiagentruntime.StepFinalize, map[string]any{"text_bytes": len(text), "completion_reason": completionReason})
	if stepErr != nil {
		return stepErr
	}
	parts := assistantTextParts(text, reasoning)
	message, err := s.conversations.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "assistant", "run-final:"+run.ID, parts)
	if err != nil {
		return s.fail(ctx, run, "finalize_failed")
	}
	logging.Info(ctx, "agent final message persisted", "agent_first_delta_latency_ms", s.now().Sub(startedAt).Milliseconds())
	run.TerminalMessageID = &message.ID
	_ = s.finishStep(ctx, run, finalStep, "completed", map[string]any{"message_committed": true, "completion_reason": completionReason, "terminal_message_id": message.ID}, "")
	return s.completeWithReason(ctx, run, completionReason)
}

func (s *AgentRuntimeService) recoverFinalAnswer(ctx context.Context, run *AgentRun) (bool, error) {
	message, err := s.findRunMessage(ctx, run, "run-final:"+run.ID)
	if err != nil || message == nil {
		return false, err
	}
	run.TerminalMessageID = &message.ID
	var step AgentStep
	if err := s.db.WithContext(ctx).Where("run_id=? AND type=? AND status=?", run.ID, string(aiagentruntime.StepFinalize), string(aiagentruntime.StepRunning)).Order("step_index DESC").First(&step).Error; err == nil {
		if err := s.finishStep(ctx, run, &step, "completed", map[string]any{"message_committed": true, "recovered": true, "terminal_message_id": message.ID}, ""); err != nil {
			return true, err
		}
	}
	return true, nil
}

func (s *AgentRuntimeService) persistCounters(ctx context.Context, run *AgentRun) error {
	res := s.db.WithContext(ctx).Model(&AgentRun{}).
		Where("id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).
		Updates(map[string]any{"model_calls": run.ModelCalls, "tool_calls": run.ToolCalls, "compactions": run.Compactions, "input_tokens": run.InputTokens, "output_tokens": run.OutputTokens, "context_snapshot_id": run.ContextSnapshotID, "revision": gorm.Expr("revision+1")})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errs.New(errs.CodeConflict, "agent run lease changed")
	}
	return nil
}

func (s *AgentRuntimeService) heartbeatLease(ctx context.Context, cancel context.CancelFunc, runID, worker string) {
	interval := s.leaseDuration / 3
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			expires := s.now().Add(s.leaseDuration)
			res := s.db.WithContext(ctx).Model(&AgentRun{}).Where("id=? AND status=? AND lease_owner=?", runID, "running", worker).Update("lease_expires_at", expires)
			if res.Error != nil || res.RowsAffected != 1 {
				cancel()
				return
			}
		}
	}
}

func (s *AgentRuntimeService) runtimeMessages(ctx context.Context, run *AgentRun, modelAlias string) ([]aimodelruntime.Message, error) {
	assembleStep, stepErr := s.newStep(ctx, run, aiagentruntime.StepContextAssemble, map[string]any{"conversation_revision": s.currentConversationRevision(ctx, run)})
	if stepErr != nil {
		return nil, stepErr
	}
	if s.contextBudget == nil {
		_ = s.finishStep(ctx, run, assembleStep, "failed", map[string]any{}, "model_context_budget_unavailable")
		return nil, fmt.Errorf("model context budget unavailable")
	}
	contextTokenLimit, err := s.contextBudget.ContextTokenLimit(ctx, modelAlias)
	if err != nil {
		_ = s.finishStep(ctx, run, assembleStep, "failed", map[string]any{}, "model_context_budget_unavailable")
		return nil, err
	}
	assembly, err := s.sessions.Project(ctx, aiconversation.AssemblyRequest{ConversationID: run.ConversationID, TriggerMessageID: run.TriggerMessageID, MaxTokens: contextTokenLimit, MaxBytes: contextTokenLimit * 8, MaxNativeImages: aimodelruntime.MaxNativeImagesPerRequest})
	if err != nil {
		_ = s.finishStep(ctx, run, assembleStep, "failed", map[string]any{}, "context_assemble_failed")
		return nil, err
	}
	_ = s.finishStep(ctx, run, assembleStep, "completed", map[string]any{"status": assembly.Status, "estimated_tokens": assembly.Budget.EstimatedTokens}, "")

	messages := make([]aimodelruntime.Message, 0, len(assembly.Messages))
	for _, m := range assembly.Messages {
		messages = append(messages, aimodelruntime.Message{Role: m.Role, Content: m.Content})
	}
	messages = injectAttachmentReferenceManifest(messages, assembly.AttachmentManifest)
	return messages, nil
}

func injectAttachmentReferenceManifest(messages []aimodelruntime.Message, manifest aiconversation.AttachmentReferenceManifest) []aimodelruntime.Message {
	if len(manifest.Attachments) == 0 {
		return messages
	}
	body, _ := json.Marshal(manifest)
	section := aimodelruntime.Message{Role: aimodelruntime.RoleDeveloper, Content: []aimodelruntime.ContentPart{{
		Type: aimodelruntime.PartInputText,
		Text: prompt.Render("ai/attachment-reference-manifest", map[string]any{"Payload": string(body)}),
	}}}
	index := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == aimodelruntime.RoleUser {
			index = i
			break
		}
	}
	out := make([]aimodelruntime.Message, 0, len(messages)+1)
	out = append(out, messages[:index]...)
	out = append(out, section)
	out = append(out, messages[index:]...)
	return out
}

func (s *AgentRuntimeService) attachPageContextRefs(ctx context.Context, snapshotID string, snapshot *pagecontext.Snapshot) error {
	if snapshot == nil {
		return nil
	}
	refs := map[string]any{"schema_version": snapshot.SchemaVersion, "page_type": snapshot.PageType, "mode": snapshot.Mode, "trusted_refs": snapshot.TrustedRefs}
	body, _ := json.Marshal(refs)
	res := s.db.WithContext(ctx).Model(&ContextSnapshot{}).Where("id=? AND page_context_refs = '{}'::jsonb", snapshotID).Update("page_context_refs", body)
	if res.Error != nil || res.RowsAffected == 1 {
		return res.Error
	}
	var current ContextSnapshot
	if err := s.db.WithContext(ctx).Select("page_context_refs").Where("id=?", snapshotID).First(&current).Error; err != nil {
		return err
	}
	if string(current.PageContextRefs) != string(body) {
		return fmt.Errorf("snapshot page context refs conflict")
	}
	return nil
}

func pageContextSnapshot(raw json.RawMessage) (*pagecontext.Snapshot, error) {
	if len(raw) == 0 || string(raw) == "{}" {
		return nil, nil
	}
	var snapshot pagecontext.Snapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil || snapshot.SchemaVersion != pagecontext.SchemaVersion || snapshot.PageType == "" {
		return nil, fmt.Errorf("invalid page context snapshot")
	}
	return &snapshot, nil
}

func injectPageContext(messages []aimodelruntime.Message, snapshot *pagecontext.Snapshot) []aimodelruntime.Message {
	if snapshot == nil {
		return messages
	}
	body, _ := json.Marshal(snapshot)
	section := aimodelruntime.Message{Role: aimodelruntime.RoleDeveloper, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: prompt.Render("ai/page-context", map[string]any{"Payload": string(body)})}}}
	index := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == aimodelruntime.RoleUser {
			index = i
			break
		}
	}
	out := make([]aimodelruntime.Message, 0, len(messages)+1)
	out = append(out, messages[:index]...)
	out = append(out, section)
	out = append(out, messages[index:]...)
	return out
}

func (s *AgentRuntimeService) resolveRuntimeContext(ctx context.Context, run *AgentRun, conversation *Conversation, agentRow *agentpkg.Agent, memoryDisabled bool) (*runtimecontext.TrustedRuntimeContext, error) {
	if s.runtimeContext == nil {
		return nil, fmt.Errorf("runtime context provider unavailable")
	}
	var existing *runtimecontext.TimeSnapshot
	if len(run.TimeSnapshotJSON) > 0 && string(run.TimeSnapshotJSON) != "{}" {
		var snap runtimecontext.TimeSnapshot
		if json.Unmarshal(run.TimeSnapshotJSON, &snap) != nil {
			return nil, fmt.Errorf("invalid stored time snapshot")
		}
		existing = &snap
	}
	trusted, err := s.runtimeContext.Build(ctx, runtimecontext.BuildRequest{MemoryDisabled: memoryDisabled, TenantID: run.TenantID, PrincipalID: run.UserID, PrincipalKind: run.PrincipalKind, ClientSurface: run.ClientSurface, Audience: run.Audience, ConversationID: conversation.ID, ConversationCreatedAt: conversation.CreatedAt, AgentID: agentRow.ID, AgentVersionID: run.AgentVersionID, RunID: run.ID, TimeSnapshot: existing})
	if err != nil {
		return nil, err
	}
	if existing == nil {
		body, _ := json.Marshal(trusted.Time)
		res := s.db.WithContext(ctx).Model(&AgentRun{}).Where("id=? AND evaluated_at_utc IS NULL", run.ID).Updates(map[string]any{"evaluated_at_utc": trusted.Time.EvaluatedAtUTC, "timezone": trusted.Time.Timezone, "time_snapshot_json": body})
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected != 1 {
			var current AgentRun
			if s.db.WithContext(ctx).Select("time_snapshot_json,evaluated_at_utc,timezone").Where("id=?", run.ID).First(&current).Error != nil {
				return nil, fmt.Errorf("run time snapshot conflict")
			}
			var snap runtimecontext.TimeSnapshot
			if json.Unmarshal(current.TimeSnapshotJSON, &snap) != nil {
				return nil, fmt.Errorf("invalid concurrent time snapshot")
			}
			return s.runtimeContext.Build(ctx, runtimecontext.BuildRequest{MemoryDisabled: memoryDisabled, TenantID: run.TenantID, PrincipalID: run.UserID, PrincipalKind: run.PrincipalKind, ClientSurface: run.ClientSurface, Audience: run.Audience, ConversationID: conversation.ID, ConversationCreatedAt: conversation.CreatedAt, AgentID: agentRow.ID, AgentVersionID: run.AgentVersionID, RunID: run.ID, TimeSnapshot: &snap})
		}
		run.EvaluatedAtUTC = &trusted.Time.EvaluatedAtUTC
		run.Timezone = trusted.Time.Timezone
		run.TimeSnapshotJSON = body
	}
	return trusted, nil
}

func injectTrustedRuntimeContext(messages []aimodelruntime.Message, trusted *runtimecontext.TrustedRuntimeContext) []aimodelruntime.Message {
	if trusted == nil {
		return messages
	}
	payload := map[string]any{"preferred_address": trusted.PreferredAddress, "preferred_address_source": trusted.PreferredAddressSource, "display_name": trusted.DisplayName, "username": trusted.Username, "locale": trusted.Locale, "locale_source": trusted.LocaleSource, "timezone": trusted.Time.Timezone, "timezone_source": trusted.Time.TimezoneSource, "evaluated_at_utc": trusted.Time.EvaluatedAtUTC, "current_local_datetime": trusted.Time.CurrentLocalDateTime, "current_local_date": trusted.Time.CurrentLocalDate, "weekday": trusted.Time.Weekday, "context_version": trusted.ContextVersion, "policy_version": trusted.PolicyVersion}
	body, _ := json.Marshal(payload)
	section := aimodelruntime.Message{Role: aimodelruntime.RoleDeveloper, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: prompt.Render("ai/trusted-runtime-context", map[string]any{"Payload": string(body)})}}}
	index := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == aimodelruntime.RoleUser {
			index = i
			break
		}
	}
	out := make([]aimodelruntime.Message, 0, len(messages)+1)
	out = append(out, messages[:index]...)
	out = append(out, section)
	out = append(out, messages[index:]...)
	return out
}

func (s *AgentRuntimeService) attachRuntimeContextRefs(ctx context.Context, snapshotID string, trusted *runtimecontext.TrustedRuntimeContext) error {
	refs := runtimecontext.SnapshotRefs{RunID: trusted.RunID, ContextVersion: trusted.ContextVersion, PolicyVersion: trusted.PolicyVersion, Timezone: trusted.Time.Timezone, TimezoneSource: trusted.Time.TimezoneSource, EvaluatedAtUTC: trusted.Time.EvaluatedAtUTC}
	body, _ := json.Marshal(refs)
	res := s.db.WithContext(ctx).Model(&ContextSnapshot{}).Where("id=? AND runtime_context_refs = '{}'::jsonb", snapshotID).Update("runtime_context_refs", body)
	if res.Error != nil || res.RowsAffected == 1 {
		return res.Error
	}
	var snapshot ContextSnapshot
	if err := s.db.WithContext(ctx).Select("runtime_context_refs").Where("id=?", snapshotID).First(&snapshot).Error; err != nil {
		return err
	}
	if string(snapshot.RuntimeContextRefs) != string(body) {
		return fmt.Errorf("snapshot runtime context refs conflict")
	}
	return nil
}

func (s *AgentRuntimeService) injectMemoryRecall(ctx context.Context, run *AgentRun, version agentpkg.AgentVersion, messages []aimodelruntime.Message, trusted *runtimecontext.TrustedRuntimeContext) ([]aimodelruntime.Message, []MemoryProvenanceRef) {
	if s.memoryRetriever == nil || trusted == nil || !trusted.AutoMemoryEnabled {
		return messages, nil
	}
	var policy aimemory.Policy
	if json.Unmarshal(version.MemoryPolicy, &policy) != nil || !policy.Enabled {
		return messages, nil
	}
	query := ""
	for i := len(messages) - 1; i >= 0 && query == ""; i-- {
		if messages[i].Role != aimodelruntime.RoleUser {
			continue
		}
		for _, part := range messages[i].Content {
			if part.Type == aimodelruntime.PartInputText {
				query = strings.TrimSpace(part.Text)
				if query != "" {
					break
				}
			}
		}
	}
	if query == "" {
		return messages, nil
	}
	response, err := s.memoryRetriever(ctx, MemoryRecallRequest{Query: query, AgentID: trusted.AgentID, Types: []aimemory.ItemType{aimemory.TypePreference, aimemory.TypeFact, aimemory.TypeEvent}, Limit: policy.MaxRecallItems, MaxTokens: policy.MaxRecallTokens, NormalOnly: true})
	if err != nil || len(response.Items) == 0 {
		return messages, nil
	}
	refs := make([]MemoryProvenanceRef, len(response.Items))
	safe := make([]map[string]any, len(response.Items))
	for i, item := range response.Items {
		refs[i] = item.Provenance
		safe[i] = map[string]any{"type": item.Type, "inferred": item.Inferred, "memory_class": item.MemoryClass, "summary": item.Summary, "content": item.Content, "occurred_at": item.OccurredAt, "occurred_end_at": item.OccurredEndAt, "occurred_timezone": item.OccurredTimezone, "local_date": item.LocalDate, "date_precision": item.DatePrecision, "score": item.Score, "provenance": item.Provenance}
	}
	body, _ := json.Marshal(safe)
	section := aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: prompt.Render("ai/untrusted-user-memory", map[string]any{"Payload": string(body)})}}}
	index := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == aimodelruntime.RoleUser {
			index = i
			break
		}
	}
	out := make([]aimodelruntime.Message, 0, len(messages)+1)
	out = append(out, messages[:index]...)
	out = append(out, section)
	out = append(out, messages[index:]...)
	return out, refs
}

func (s *AgentRuntimeService) attachMemoryRecallRefs(ctx context.Context, snapshotID string, refs []MemoryProvenanceRef) error {
	body, _ := json.Marshal(refs)
	return s.db.WithContext(ctx).Model(&ContextSnapshot{}).Where("id=? AND memory_recall_refs='[]'::jsonb", snapshotID).Update("memory_recall_refs", body).Error
}

func (s *AgentRuntimeService) attachModelInvocation(ctx context.Context, run *AgentRun, step *AgentStep, invocationID string) error {
	return s.attachModelInvocationMode(ctx, run, step, invocationID, "stream")
}

func (s *AgentRuntimeService) attachModelInvocationMode(ctx context.Context, run *AgentRun, step *AgentStep, invocationID, mode string) error {
	if invocationID == "" {
		var invocation modelruntime.ModelInvocation
		if err := s.db.WithContext(ctx).Where("agent_run_id=? AND mode=? AND started_at>=?", run.ID, mode, step.StartedAt).
			Order("started_at DESC").First(&invocation).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		invocationID = invocation.ID
	}
	step.ModelInvocationID = &invocationID
	return s.db.WithContext(ctx).Model(&AgentStep{}).Where("id=? AND run_id=?", step.ID, run.ID).Update("model_invocation_id", invocationID).Error
}

func (s *AgentRuntimeService) terminateModelError(ctx context.Context, run *AgentRun, category string, cause error) error {
	if category == string(aimodelruntime.ErrorCancelled) {
		return s.terminalLike(ctx, run, "cancelled", category, "", true)
	}
	decision := terminalDecision(run, "failed", category, "")
	var runtimeErr *aimodelruntime.RuntimeError
	if errors.As(cause, &runtimeErr) && runtimeErr.ProviderCode != "" {
		decision.SafeSummary = runtimeErr.Message
	}
	return s.terminalWithDecision(ctx, run, "failed", category, "", true, decision)
}

func asGenerateResponse(value any) (aimodelruntime.GenerateResponse, bool) {
	switch response := value.(type) {
	case aimodelruntime.GenerateResponse:
		return response, true
	case *aimodelruntime.GenerateResponse:
		if response != nil {
			return *response, true
		}
	}
	return aimodelruntime.GenerateResponse{}, false
}

func (s *AgentRuntimeService) ensureToolScope(ctx context.Context, run *AgentRun, agentRow *agentpkg.Agent) (string, error) {
	var existing tooling.ToolScope
	if err := s.db.WithContext(ctx).Where("principal_id=? AND agent_run_id=? AND expires_at>?", run.UserID, run.ID, s.now()).First(&existing).Error; err == nil {
		return existing.ID, nil
	}
	bindings, err := agentpkg.ListEnabledToolBindings(ctx, s.db.WithContext(ctx), agentRow.ID)
	if err != nil {
		return "", err
	}
	allowed := []string{}
	allowedSources := []string{}
	allowedCapabilities := []string{}
	for _, b := range bindings {
		if s.tools.Registry().AllowsPersistedBinding(b.ToolID) {
			allowed = append(allowed, b.ToolID)
		}
	}
	if s.contracts != nil && agentRow.ContractKey != "" {
		if contract, ok := s.contracts.Get(agentRow.ContractKey, agentRow.ContractVersion); ok {
			for _, id := range contract.RequiredToolSelectors {
				group := s.tools.Registry().BindingGroup(id)
				if len(group) == 0 {
					allowed = append(allowed, id)
					continue
				}
				for _, member := range group {
					allowed = append(allowed, member.ID)
				}
			}
			allowedSources = append(allowedSources, contract.AllowedToolSources...)
			allowedCapabilities = append(allowedCapabilities, contract.AllowedToolCapabilities...)
		}
	}
	rid := run.ID
	conversationID := run.ConversationID
	scope := tooling.ToolScope{ID: uuid.NewString(), TenantID: run.TenantID, PrincipalID: run.UserID, PrincipalKind: run.PrincipalKind, ClientSurface: run.ClientSurface, Audience: run.Audience, Realm: string(auth.RealmTenant), SessionID: run.SessionID, AuthVersion: run.AuthVersion, AgentRunID: &rid, ConversationID: &conversationID, AllowedToolsJSON: jsonBytes(allowed), AllowedSourcesJSON: jsonBytes(allowedSources), AllowedCapabilitiesJSON: jsonBytes(allowedCapabilities), LoadedToolsJSON: jsonBytes([]string{}), ReferenceEvidenceJSON: jsonBytes([]referenceEvidence{}), ExpiresAt: s.now().Add(30 * time.Minute)}
	candidates, err := s.tools.WorkingSetCandidates(ctx, run.ConversationID, conversationToolRestoreLimit)
	if err != nil {
		return "", err
	}
	if err := s.db.WithContext(ctx).Create(&scope).Error; err != nil {
		return "", err
	}
	for _, candidate := range candidates {
		if _, activateErr := s.tools.ActivateIntoScope(ctx, scope.ID, candidate.ToolID); activateErr != nil {
			var appErr *errs.AppError
			if errors.As(activateErr, &appErr) && (appErr.Code == errs.CodeForbidden || appErr.Code == errs.CodeValidation) {
				continue
			}
			_ = s.db.WithContext(ctx).Where("id=?", scope.ID).Delete(&tooling.ToolScope{}).Error
			return "", activateErr
		}
	}
	return scope.ID, nil
}

func (s *AgentRuntimeService) executeToolCall(ctx context.Context, run *AgentRun, scopeID string, call aimodelruntime.OutputItem) (toolWaitMode, error) {
	if realID, innerArgs, dispatched := tooling.UnwrapActionCall(call.ToolName, call.Arguments); dispatched {
		if realID == "" {
			step, stepErr := s.newStep(ctx, run, aiagentruntime.StepToolExecute, map[string]any{"tool_name": call.ToolName, "tool_call_id": call.ToolCallID})
			if stepErr != nil {
				return toolWaitNone, stepErr
			}
			_, appendErr := s.appendToolResult(ctx, run, step, call, nil, errs.Validation("invalid tool arguments"))
			return toolWaitNone, appendErr
		}
		call = aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall, ToolCallID: call.ToolCallID, ToolName: realID, Arguments: innerArgs}
	}
	stepType := aiagentruntime.StepToolExecute
	toolID := s.registryToolID(call.ToolName)
	if toolID == "meta:tool.search" {
		stepType = aiagentruntime.StepToolSearch
	}
	if metadata, ok := s.tools.Registry().SlotMetadata(toolID); ok {
		stepType = aiagentruntime.StepType(metadata.StepType)
	}
	step, stepErr := s.newStep(ctx, run, stepType, map[string]any{"tool_name": call.ToolName, "tool_call_id": call.ToolCallID})
	if stepErr != nil {
		return toolWaitNone, stepErr
	}
	if toolID == "meta:tool.search" {
		var input aitool.MetaSearchInput
		if json.Unmarshal(call.Arguments, &input) != nil {
			_, err := s.appendToolResult(ctx, run, step, call, nil, errs.Validation("invalid tool arguments"))
			return toolWaitNone, err
		}
		value, err := s.tools.ModelSearch(ctx, tooling.ToolSearchRequest{ScopeID: scopeID, Query: input.Query, Capability: input.Capability, Source: input.Source, Limit: input.Limit})
		_, appendErr := s.appendToolResult(ctx, run, step, call, value, err)
		return toolWaitNone, appendErr
	}
	if toolID == "" {
		_, err := s.appendToolResult(ctx, run, step, call, nil, &toolRuntimeError{category: "tool_unavailable", summary: "tool is unavailable; call meta__tool_search with a search query or select:<name> before retrying", recoverable: true})
		return toolWaitNone, err
	}
	projectedInScope, err := s.tools.IsProjected(ctx, scopeID, toolID)
	if err != nil {
		_, appendErr := s.appendToolResult(ctx, run, step, call, nil, err)
		return toolWaitNone, appendErr
	}
	if !projectedInScope {
		// Direct calls auto-activate registered tools; visibility checks stay
		// inside ActivateIntoScope, argument schema validation stays in Execute.
		if _, activateErr := s.tools.ActivateIntoScope(ctx, scopeID, toolID); activateErr != nil {
			var appErr *errs.AppError
			if errors.As(activateErr, &appErr) && appErr.Code == errs.CodeForbidden {
				_, appendErr := s.appendToolResult(ctx, run, step, call, nil, &toolRuntimeError{category: "tool_unavailable", summary: "tool is unavailable; call meta__tool_search with a search query or select:<name> before retrying", recoverable: true})
				return toolWaitNone, appendErr
			}
			_, appendErr := s.appendToolResult(ctx, run, step, call, nil, activateErr)
			return toolWaitNone, appendErr
		}
	}
	loadedValue, err := s.tools.Load(ctx, tooling.ToolLoadRequest{ScopeID: scopeID, ToolIDs: []string{toolID}})
	if err != nil {
		_, appendErr := s.appendToolResult(ctx, run, step, call, nil, err)
		return toolWaitNone, appendErr
	}
	loaded := loadedValue.(tooling.ToolLoadResponse).Tools[0]
	value, err := s.tools.Execute(ctx, tooling.ToolExecuteRequest{Handle: loaded.Handle, ToolCallID: call.ToolCallID, Arguments: call.Arguments, IdempotencyKey: fmt.Sprintf("run:%s:tool:%s", run.ID, call.ToolCallID)})
	if err != nil {
		_, appendErr := s.appendToolResult(ctx, run, step, call, nil, err)
		return toolWaitNone, appendErr
	}
	result := value.(*aitool.Result)
	if result.Status == aitool.ResultStatusBackgroundTaskRequested {
		pending, ok := result.Data.(tooling.ToolBackgroundTaskPending)
		if !ok {
			return toolWaitNone, fmt.Errorf("invalid background task request")
		}
		task, err := s.beginBackgroundTask(ctx, run, step, pending)
		if err != nil {
			return toolWaitNone, err
		}
		if pending.Mode == aitool.AsyncWait {
			return toolWaitBackgroundTask, nil
		}
		ack := &aitool.Result{CallID: call.ToolCallID, Status: aitool.ResultStatusCompleted, Summary: "background task started", Data: map[string]any{"task_id": task.ID, "status": task.Status}}
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return s.tools.CompleteClientFulfillment(ctx, tx, pending.InvocationID, ack) }); err != nil {
			return toolWaitNone, err
		}
		_, err = s.appendToolResult(ctx, run, step, call, ack, nil)
		return toolWaitNone, err
	}
	if result.Status == aitool.ResultStatusClientFulfillmentRequired {
		pending, ok := result.Data.(tooling.ToolClientFulfillmentPending)
		if !ok {
			return toolWaitNone, fmt.Errorf("invalid client fulfillment request")
		}
		if err := s.beginClientFulfillment(ctx, run, step, pending); err != nil {
			return toolWaitNone, err
		}
		return toolWaitPageCapture, nil
	}
	if result.Status == "confirmation_required" {
		confirmation, ok := result.Data.(tooling.ToolConfirmation)
		if !ok {
			return toolWaitNone, fmt.Errorf("invalid confirmation")
		}
		step.ConfirmationID = &confirmation.ID
		step.ToolInvocationID = &confirmation.InvocationID
		_ = s.db.WithContext(ctx).Model(&AgentStep{}).Where("id=?", step.ID).Updates(map[string]any{"status": "waiting", "confirmation_id": confirmation.ID, "tool_invocation_id": confirmation.InvocationID}).Error
		confirmationStep, stepErr := s.newStep(ctx, run, aiagentruntime.StepConfirmation, map[string]any{"confirmation_id": confirmation.ID, "risk": confirmation.Risk, "side_effect": confirmation.SideEffect})
		if stepErr != nil {
			return toolWaitNone, stepErr
		}
		confirmationStep.ParentStepID = &step.ID
		confirmationStep.ConfirmationID = &confirmation.ID
		confirmationStep.ToolInvocationID = &confirmation.InvocationID
		_ = s.db.WithContext(ctx).Model(&AgentStep{}).Where("id=?", confirmationStep.ID).Updates(map[string]any{"status": "waiting", "parent_step_id": step.ID, "confirmation_id": confirmation.ID, "tool_invocation_id": confirmation.InvocationID}).Error
		return toolWaitConfirmation, nil
	}
	_, appendErr := s.appendToolResult(ctx, run, step, call, result, nil)
	return toolWaitNone, appendErr
}

func (s *AgentRuntimeService) finalizeConfirmationWait(ctx context.Context, run *AgentRun) error {
	var confirmationStep AgentStep
	if err := s.db.WithContext(ctx).Where("run_id=? AND status=? AND type=? AND confirmation_id IS NOT NULL", run.ID, "waiting", string(aiagentruntime.StepConfirmation)).Order("step_index DESC").First(&confirmationStep).Error; err != nil {
		return err
	}
	var conversationRevision uint64
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		revision, sequence, err := waitPosition(tx, run)
		if err != nil {
			return err
		}
		conversationRevision = revision
		res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).Updates(map[string]any{
			"status":                "waiting_confirmation",
			"conversation_revision": conversationRevision,
			"lease_owner":           "",
			"lease_expires_at":      nil,
			"revision":              gorm.Expr("revision+1"),
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "run lease changed")
		}
		return s.appendEvent(ctx, tx, run, "run.waiting_confirmation", &confirmationStep.ID, map[string]any{"confirmation_id": *confirmationStep.ConfirmationID, "conversation_revision": revision, "message_sequence": sequence})
	})
	if err != nil {
		return err
	}
	run.Status = "waiting_confirmation"
	run.ConversationRevision = conversationRevision
	return nil
}

func (s *AgentRuntimeService) registryToolID(name string) string {
	return s.tools.Registry().ResolveModelToolID(name)
}

func assistantTextParts(text, reasoning string) []aimodelruntime.ContentPart {
	parts := make([]aimodelruntime.ContentPart, 0, 2)
	if reasoning != "" {
		parts = append(parts, aimodelruntime.ContentPart{Type: aimodelruntime.PartReasoningText, Text: reasoning})
	}
	if strings.TrimSpace(text) != "" {
		parts = append(parts, aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: text})
	}
	return parts
}

func (s *AgentRuntimeService) appendAssistantToolCalls(ctx context.Context, run *AgentRun, step *AgentStep, text, reasoning string, toolCalls []aimodelruntime.OutputItem, turnSeq int) error {
	parts := assistantTextParts(text, reasoning)
	for _, call := range toolCalls {
		// Persist the dispatcher's real target so cards and history show the
		// actual action, not the generic call wrapper.
		if realID, innerArgs, dispatched := tooling.UnwrapActionCall(call.ToolName, call.Arguments); dispatched && realID != "" {
			call = aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall, ToolCallID: call.ToolCallID, ToolName: tooling.ModelToolName(realID), Arguments: innerArgs}
		}
		args := call.Arguments
		if len(args) == 0 || !json.Valid(args) {
			args = json.RawMessage(`{}`)
		}
		part := aimodelruntime.ContentPart{
			Type:       aimodelruntime.PartToolCall,
			ToolCallID: call.ToolCallID,
			ToolName:   call.ToolName,
			Arguments:  args,
		}
		if toolID := s.registryToolID(call.ToolName); toolID != "" {
			if definition, ok := s.tools.Registry().Get(toolID); ok {
				presentation := aitool.PresentationFor(definition)
				part.Presentation = &presentation
			}
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return fmt.Errorf("empty assistant tool call message")
	}
	_, err := s.conversations.AppendRuntimeMessage(
		ctx,
		run.ConversationID,
		run.ID,
		"assistant",
		fmt.Sprintf("run:%s:assistant-tools:%s:%d", run.ID, step.ID, turnSeq),
		parts,
	)
	return err
}

func (s *AgentRuntimeService) appendToolResult(ctx context.Context, run *AgentRun, step *AgentStep, call aimodelruntime.OutputItem, value any, err error) (bool, error) {
	if err != nil {
		failedResult, recoverable := toolExecutionFailure(call.ToolCallID, err)
		category := failedResult.ErrorCategory
		encoded, _ := json.Marshal(failedResult)
		_, messageErr := s.conversations.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "tool", fmt.Sprintf("run:%s:tool-result:%s", run.ID, call.ToolCallID), []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: encoded}})
		stepErr := s.finishStep(ctx, run, step, "failed", map[string]any{"tool_call_id": call.ToolCallID, "reason": category}, category)
		if recoverable && messageErr == nil && stepErr == nil {
			return false, nil
		}
		return false, errors.Join(err, messageErr, stepErr)
	}
	encoded, _ := json.Marshal(value)
	var invocation tooling.ToolInvocation
	if s.db.WithContext(ctx).Where("agent_run_id=? AND tool_call_id=?", run.ID, call.ToolCallID).Order("created_at DESC").First(&invocation).Error == nil {
		step.ToolInvocationID = &invocation.ID
		_ = s.db.WithContext(ctx).Model(&AgentStep{}).Where("id=?", step.ID).Update("tool_invocation_id", invocation.ID).Error
	}
	_, err = s.conversations.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "tool", fmt.Sprintf("run:%s:tool-result:%s", run.ID, call.ToolCallID), []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: encoded}})
	if err == nil {
		summary := map[string]any{"tool_call_id": call.ToolCallID}
		category := ""
		status := "completed"
		toolID := s.registryToolID(call.ToolName)
		if result, resultOK := value.(*aitool.Result); resultOK {
			category = result.ErrorCategory
			if result.Status == aitool.ResultStatusFailed {
				status = "failed"
			}
			if metadata, exists := s.tools.Registry().SlotMetadata(toolID); exists {
				data, _ := result.Data.(map[string]any)
				for _, observation := range metadata.Observations {
					switch observation.Source {
					case "result_data":
						if item, ok := data[observation.Field]; ok {
							summary[observation.Field] = item
						}
					case "resource_ref_count":
						summary[observation.Field] = len(result.ResourceRefs)
					}
				}
			}
			_ = s.finishStep(ctx, run, step, status, summary, category)
			return false, nil
		}
		_ = s.finishStep(ctx, run, step, status, summary, category)
	}
	return false, err
}

func (s *AgentRuntimeService) appendSyntheticToolFailure(ctx context.Context, run *AgentRun, call aimodelruntime.OutputItem, category, summary string) error {
	result := syntheticToolFailure(call.ToolCallID, category, summary)
	encoded, _ := json.Marshal(result)
	_, err := s.conversations.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "tool", fmt.Sprintf("run:%s:tool-result:%s", run.ID, call.ToolCallID), []aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolResult, ToolCallID: call.ToolCallID, Result: encoded}})
	return err
}

type DeferredConfirmationQueueItem struct {
	OriginalCallID string
	RetryCallID    string
	ToolName       string
	Arguments      json.RawMessage
	RetryPersisted bool
}

type DeferredConfirmationQueueState struct {
	Next          *DeferredConfirmationQueueItem
	Blocked       bool
	ExecutedCalls int
}

type canonicalToolCallBatch struct {
	Calls []aimodelruntime.ContentPart
}

type canonicalToolResult struct {
	Status        string `json:"status"`
	ErrorCategory string `json:"error_category"`
}

func DeferredConfirmationRetryCallID(runID, originalCallID string) string {
	digest := sha256.Sum256([]byte(runID + "\x00" + originalCallID))
	return fmt.Sprintf("confirmation_retry_%x", digest[:16])
}

func BuildDeferredConfirmationQueue(runID string, messages []ConversationMessage) DeferredConfirmationQueueState {
	batches := make([]canonicalToolCallBatch, 0)
	callsByID := make(map[string]aimodelruntime.ContentPart)
	retriesByOriginal := make(map[string][]aimodelruntime.ContentPart)
	resultsByID := make(map[string][]canonicalToolResult)
	for _, message := range messages {
		var parts []aimodelruntime.ContentPart
		if json.Unmarshal(message.Content, &parts) != nil {
			return DeferredConfirmationQueueState{Blocked: true}
		}
		if message.Role == string(aimodelruntime.RoleAssistant) {
			batch := canonicalToolCallBatch{}
			for _, part := range parts {
				if part.Type != aimodelruntime.PartToolCall || part.ToolCallID == "" {
					continue
				}
				if _, exists := callsByID[part.ToolCallID]; exists {
					return DeferredConfirmationQueueState{Blocked: true}
				}
				callsByID[part.ToolCallID] = part
				if part.RetryOfToolCallID != "" {
					retriesByOriginal[part.RetryOfToolCallID] = append(retriesByOriginal[part.RetryOfToolCallID], part)
					continue
				}
				batch.Calls = append(batch.Calls, part)
			}
			if len(batch.Calls) > 0 {
				batches = append(batches, batch)
			}
		}
		if message.Role == string(aimodelruntime.RoleTool) {
			for _, part := range parts {
				if part.Type != aimodelruntime.PartToolResult || part.ToolCallID == "" {
					continue
				}
				var result canonicalToolResult
				if json.Unmarshal(part.Result, &result) != nil {
					return DeferredConfirmationQueueState{Blocked: true}
				}
				resultsByID[part.ToolCallID] = append(resultsByID[part.ToolCallID], result)
			}
		}
	}
	for originalCallID, retries := range retriesByOriginal {
		original, exists := callsByID[originalCallID]
		if !exists || original.RetryOfToolCallID != "" || len(retries) != 1 {
			return DeferredConfirmationQueueState{Blocked: true}
		}
	}
	executedCalls := 0
	for callID, results := range resultsByID {
		if _, exists := callsByID[callID]; !exists || len(results) != 1 {
			return DeferredConfirmationQueueState{Blocked: true}
		}
		if results[0].ErrorCategory != "deferred_for_confirmation" {
			executedCalls++
		}
	}

batchLoop:
	for _, batch := range batches {
		firstDeferred := -1
		for index, call := range batch.Calls {
			results := resultsByID[call.ToolCallID]
			if len(results) == 1 && results[0].ErrorCategory == "deferred_for_confirmation" {
				firstDeferred = index
				break
			}
		}
		if firstDeferred < 0 {
			continue
		}
		if firstDeferred == 0 {
			return DeferredConfirmationQueueState{Blocked: true}
		}
		for _, call := range batch.Calls[:firstDeferred] {
			results := resultsByID[call.ToolCallID]
			if len(results) != 1 || results[0].Status != "completed" || results[0].ErrorCategory != "" {
				continue batchLoop
			}
		}
		for _, call := range batch.Calls[firstDeferred:] {
			results := resultsByID[call.ToolCallID]
			if len(results) != 1 || results[0].ErrorCategory != "deferred_for_confirmation" {
				return DeferredConfirmationQueueState{Blocked: true}
			}
			retryCallID := DeferredConfirmationRetryCallID(runID, call.ToolCallID)
			retries := retriesByOriginal[call.ToolCallID]
			if len(retries) > 1 {
				return DeferredConfirmationQueueState{Blocked: true}
			}
			if len(retries) == 0 {
				if _, collision := callsByID[retryCallID]; collision {
					return DeferredConfirmationQueueState{Blocked: true}
				}
				return DeferredConfirmationQueueState{Next: &DeferredConfirmationQueueItem{OriginalCallID: call.ToolCallID, RetryCallID: retryCallID, ToolName: call.ToolName, Arguments: append(json.RawMessage(nil), call.Arguments...)}, ExecutedCalls: executedCalls}
			}
			retry := retries[0]
			if retry.ToolCallID != retryCallID || retry.ToolName != call.ToolName || !sameJSON(retry.Arguments, call.Arguments) {
				return DeferredConfirmationQueueState{Blocked: true}
			}
			retryResults := resultsByID[retryCallID]
			if len(retryResults) == 0 {
				return DeferredConfirmationQueueState{Next: &DeferredConfirmationQueueItem{OriginalCallID: call.ToolCallID, RetryCallID: retryCallID, ToolName: call.ToolName, Arguments: append(json.RawMessage(nil), call.Arguments...), RetryPersisted: true}, ExecutedCalls: executedCalls}
			}
			if len(retryResults) != 1 || retryResults[0].Status != "completed" {
				continue batchLoop
			}
		}
	}
	return DeferredConfirmationQueueState{ExecutedCalls: executedCalls}
}

func sameJSON(left, right json.RawMessage) bool {
	var leftValue, rightValue any
	return json.Unmarshal(left, &leftValue) == nil && json.Unmarshal(right, &rightValue) == nil && reflect.DeepEqual(leftValue, rightValue)
}

func (s *AgentRuntimeService) deferredConfirmationQueue(ctx context.Context, run *AgentRun) (DeferredConfirmationQueueState, error) {
	var messages []ConversationMessage
	err := s.db.WithContext(ctx).Where("conversation_id=? AND run_id=? AND status=?", run.ConversationID, run.ID, "committed").Order("sequence ASC").Find(&messages).Error
	if err != nil {
		return DeferredConfirmationQueueState{}, err
	}
	return BuildDeferredConfirmationQueue(run.ID, messages), nil
}

func (s *AgentRuntimeService) appendDeferredConfirmationRetry(ctx context.Context, run *AgentRun, item DeferredConfirmationQueueItem) error {
	arguments := item.Arguments
	if len(arguments) == 0 || !json.Valid(arguments) {
		arguments = json.RawMessage(`{}`)
	}
	part := aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: item.RetryCallID, RetryOfToolCallID: item.OriginalCallID, ToolName: item.ToolName, Arguments: arguments}
	if toolID := s.registryToolID(item.ToolName); toolID != "" {
		if definition, ok := s.tools.Registry().Get(toolID); ok {
			presentation := aitool.PresentationFor(definition)
			part.Presentation = &presentation
		}
	}
	_, err := s.conversations.AppendRuntimeMessage(ctx, run.ConversationID, run.ID, "assistant", fmt.Sprintf("run:%s:confirmation-retry:%s", run.ID, item.RetryCallID), []aimodelruntime.ContentPart{part})
	return err
}

func (s *AgentRuntimeService) continueDeferredConfirmationQueue(ctx context.Context, run *AgentRun, scopeID string) (waiting, toolResultsPending bool, resultErr error) {
	for {
		queue, err := s.deferredConfirmationQueue(ctx, run)
		if err != nil {
			return false, toolResultsPending, err
		}
		if queue.Blocked {
			return false, toolResultsPending, errs.New(errs.CodeConflict, "deferred confirmation queue is inconsistent")
		}
		if err = s.persistToolCallFloor(ctx, run, queue.ExecutedCalls); err != nil {
			return false, toolResultsPending, err
		}
		if queue.Next == nil {
			return false, toolResultsPending, nil
		}
		item := *queue.Next
		if item.RetryPersisted {
			var invocation tooling.ToolInvocation
			err = s.db.WithContext(ctx).Where("agent_run_id=? AND tool_call_id=?", run.ID, item.RetryCallID).Order("created_at DESC").First(&invocation).Error
			if err == nil {
				if err = s.persistToolCallFloor(ctx, run, queue.ExecutedCalls+1); err != nil {
					return false, toolResultsPending, err
				}
				switch invocation.Status {
				case tooling.ToolInvocationWaitingConfirmation:
					return true, toolResultsPending, s.finalizeConfirmationWait(ctx, run)
				case tooling.ToolInvocationCompleted, tooling.ToolInvocationFailed:
					var result aitool.Result
					if json.Unmarshal(invocation.ResultJSON, &result) != nil {
						return false, toolResultsPending, errs.New(errs.CodeConflict, "persisted confirmation retry result is unavailable")
					}
					var step AgentStep
					if stepErr := s.db.WithContext(ctx).Where("run_id=? AND tool_invocation_id=? AND status IN ?", run.ID, invocation.ID, []string{"running", "waiting"}).Order("step_index DESC").First(&step).Error; stepErr != nil {
						return false, toolResultsPending, stepErr
					}
					call := aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall, ToolCallID: item.RetryCallID, ToolName: item.ToolName, Arguments: item.Arguments}
					if _, appendErr := s.appendToolResult(ctx, run, &step, call, &result, nil); appendErr != nil {
						return false, toolResultsPending, appendErr
					}
					toolResultsPending = true
					if step.ParentStepID != nil {
						var parent AgentStep
						if parentErr := s.db.WithContext(ctx).Where("id=?", *step.ParentStepID).First(&parent).Error; parentErr != nil {
							return false, toolResultsPending, parentErr
						}
						parentStatus, category := "completed", ""
						if invocation.Status == tooling.ToolInvocationFailed {
							parentStatus, category = "failed", result.ErrorCategory
						}
						if parentErr := s.finishStep(ctx, run, &parent, parentStatus, map[string]any{"confirmation_id": invocation.ConfirmationID, "executed": true, "recovered": true}, category); parentErr != nil {
							return false, toolResultsPending, parentErr
						}
					}
					continue
				default:
					return false, toolResultsPending, errs.New(errs.CodeConflict, "persisted confirmation retry execution is not recoverable")
				}
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return false, toolResultsPending, err
			}
		}
		if !item.RetryPersisted {
			if err = s.appendDeferredConfirmationRetry(ctx, run, item); err != nil {
				return false, toolResultsPending, err
			}
		}
		call := aimodelruntime.OutputItem{Type: aimodelruntime.PartToolCall, ToolCallID: item.RetryCallID, ToolName: item.ToolName, Arguments: item.Arguments}
		waitMode, executeErr := s.executeToolCall(ctx, run, scopeID, call)
		if executeErr != nil {
			return false, toolResultsPending, executeErr
		}
		run.ToolCalls++
		if err = s.persistCounters(ctx, run); err != nil {
			return false, toolResultsPending, err
		}
		if waitMode == toolWaitPageCapture {
			return true, toolResultsPending, s.finalizePageCaptureWait(ctx, run)
		}
		if waitMode == toolWaitBackgroundTask {
			return true, toolResultsPending, s.finalizeBackgroundTaskWait(ctx, run)
		}
		if waitMode == toolWaitConfirmation {
			return true, toolResultsPending, s.finalizeConfirmationWait(ctx, run)
		}
		toolResultsPending = true
	}
}

func (s *AgentRuntimeService) persistToolCallFloor(ctx context.Context, run *AgentRun, floor int) error {
	if run.ToolCalls >= floor {
		return nil
	}
	run.ToolCalls = floor
	return s.persistCounters(ctx, run)
}

func syntheticToolFailure(callID, category, summary string) *aitool.Result {
	return &aitool.Result{CallID: callID, Status: "failed", Summary: summary, ErrorCategory: category}
}

type toolRuntimeError struct {
	category    string
	summary     string
	recoverable bool
}

func (e *toolRuntimeError) Error() string { return e.summary }

func toolExecutionFailure(callID string, err error) (*aitool.Result, bool) {
	var runtimeErr *toolRuntimeError
	if errors.As(err, &runtimeErr) {
		return &aitool.Result{CallID: callID, Status: "failed", Summary: runtimeErr.summary, ErrorCategory: runtimeErr.category}, runtimeErr.recoverable
	}
	category := toolExecutionErrorCategory(err)
	summary := "tool execution failed"
	recoverable := category == "invalid_arguments"
	var details *errs.SafeDetails
	if recoverable {
		var appErr *errs.AppError
		if errors.As(err, &appErr) && strings.TrimSpace(appErr.Message) != "" {
			summary = appErr.Message
			details = appErr.Details
			if appErr.Details != nil && appErr.Details.Reason != "" {
				category = appErr.Details.Reason
			}
		} else {
			summary = "tool arguments are invalid; correct them to match the input schema and retry"
		}
	}
	return &aitool.Result{CallID: callID, Status: "failed", Summary: summary, ErrorCategory: category, ErrorDetails: details}, recoverable
}

func toolExecutionErrorCategory(err error) string {
	var appErr *errs.AppError
	if !errors.As(err, &appErr) {
		return "execution_failed"
	}
	switch appErr.Code {
	case errs.CodeValidation:
		return "invalid_arguments"
	case errs.CodeUnauthorized, errs.CodeForbidden:
		return "authorization_failed"
	case errs.CodeConflict, errs.CodeRevisionConflict:
		return "authorization_changed"
	case errs.CodeNotFound, errs.CodeActionNotFound:
		return "tool_unavailable"
	default:
		return "execution_failed"
	}
}

func (s *AgentRuntimeService) resumeConfirmation(ctx context.Context, run *AgentRun) (bool, error) {
	var step AgentStep
	if err := s.db.WithContext(ctx).Where("run_id=? AND status=? AND confirmation_id IS NOT NULL", run.ID, "waiting").Order("step_index DESC").First(&step).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var c tooling.ToolConfirmation
	if err := s.db.WithContext(ctx).Where("principal_id=? AND id=?", run.UserID, *step.ConfirmationID).First(&c).Error; err != nil {
		return false, s.fail(ctx, run, "confirmation_missing")
	}
	call := aimodelruntime.OutputItem{ToolCallID: c.ToolCallID, ToolName: tooling.ModelToolName(c.ToolID)}
	if c.Status == tooling.ToolConfirmationPending {
		if c.ExpiresAt.After(s.now()) {
			return false, s.waitForConfirmation(ctx, run, c.ID)
		}
		if s.tools == nil {
			return false, s.fail(ctx, run, "confirmation_execution_unavailable")
		}
		if err := s.tools.ExpireConfirmation(ctx, &c, s.now()); err != nil {
			return false, err
		}
		return false, s.finishRejectedConfirmation(ctx, run, &step, call, "confirmation_expired", tooling.ConfirmationResultSummary("confirmation_expired"))
	}
	if c.Status == tooling.ToolConfirmationRejected {
		return false, s.finishRejectedConfirmation(ctx, run, &step, call, "confirmation_rejected", tooling.ConfirmationResultSummary("confirmation_rejected"))
	}
	if c.Status == tooling.ToolConfirmationExpired {
		return false, s.finishRejectedConfirmation(ctx, run, &step, call, "confirmation_expired", tooling.ConfirmationResultSummary("confirmation_expired"))
	}
	if c.Status == tooling.ToolConfirmationCancelled {
		return false, s.finishRejectedConfirmation(ctx, run, &step, call, "confirmation_cancelled", tooling.ConfirmationResultSummary("confirmation_cancelled"))
	}
	if c.Status != tooling.ToolConfirmationConsumed {
		return false, s.fail(ctx, run, "confirmation_execution_unavailable")
	}
	// An approved wait-mode tool keeps its invocation open until the background
	// task settles. Let resumeBackgroundTask release the worker lease while it
	// is pending; once settled, the normal confirmation path below commits the
	// tool result and completes both the confirmation and parent steps.
	var backgroundTask BackgroundTask
	if err := s.db.WithContext(ctx).Where("invocation_id=? AND run_id=? AND delivery_mode=?", c.InvocationID, run.ID, TaskDeliveryWait).First(&backgroundTask).Error; err == nil {
		if backgroundTask.Status == TaskQueued || backgroundTask.Status == TaskRunning {
			return false, nil
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	valid, err := s.waitRevisionMatches(ctx, run)
	if err != nil {
		return false, err
	}
	if !valid {
		return false, s.fail(ctx, run, "conversation_revision_changed")
	}
	var inv tooling.ToolInvocation
	if err := s.db.WithContext(ctx).Where("id=? AND status IN ?", c.InvocationID, []string{tooling.ToolInvocationCompleted, tooling.ToolInvocationFailed}).First(&inv).Error; err != nil {
		return false, s.fail(ctx, run, "confirmation_execution_unavailable")
	}
	var result aitool.Result
	if json.Unmarshal(inv.ResultJSON, &result) != nil {
		return false, s.fail(ctx, run, "confirmation_result_unavailable")
	}
	_, err = s.appendToolResult(ctx, run, &step, call, &result, nil)
	if err == nil && step.ParentStepID != nil {
		var parent AgentStep
		if s.db.WithContext(ctx).Where("id=?", *step.ParentStepID).First(&parent).Error == nil {
			parentStatus, category := "completed", ""
			if inv.Status == tooling.ToolInvocationFailed {
				parentStatus, category = "failed", result.ErrorCategory
			}
			_ = s.finishStep(ctx, run, &parent, parentStatus, map[string]any{"confirmation_id": c.ID, "executed": true}, category)
		}
	}
	return err == nil && inv.Status == tooling.ToolInvocationCompleted, err
}

func (s *AgentRuntimeService) finishRejectedConfirmation(ctx context.Context, run *AgentRun, step *AgentStep, call aimodelruntime.OutputItem, category, summary string) error {
	// The decision already finalized the invocation. Keep the waiting step
	// linked to that durable audit fact before releasing the model loop.
	if step.ToolInvocationID == nil && step.ConfirmationID != nil {
		var confirmation tooling.ToolConfirmation
		if err := s.db.WithContext(ctx).Select("invocation_id").Where("id=?", *step.ConfirmationID).First(&confirmation).Error; err != nil {
			return err
		}
		if err := s.db.WithContext(ctx).Model(step).Where("id=?", step.ID).Update("tool_invocation_id", confirmation.InvocationID).Error; err != nil {
			return err
		}
		step.ToolInvocationID = &confirmation.InvocationID
	}
	messageErr := s.appendSyntheticToolFailure(ctx, run, call, category, summary)
	stepErr := s.finishStep(ctx, run, step, "failed", map[string]any{"tool_call_id": call.ToolCallID, "reason": category}, category)
	if step.ParentStepID != nil {
		var parent AgentStep
		if s.db.WithContext(ctx).Where("id=?", *step.ParentStepID).First(&parent).Error == nil {
			stepErr = errors.Join(stepErr, s.finishStep(ctx, run, &parent, "failed", map[string]any{"confirmation_id": step.ConfirmationID, "reason": category}, category))
		}
	}
	if err := errors.Join(messageErr, stepErr); err != nil {
		return err
	}
	return nil
}

func (s *AgentRuntimeService) currentConversationRevision(ctx context.Context, run *AgentRun) uint64 {
	tdb, err := s.db.Tenant(ctx)
	if err != nil {
		return 0
	}
	rows, err := tenantdata.TenantRaw[struct{ Revision uint64 }](tdb, `SELECT revision FROM ai_conversations WHERE tenant_id=? AND id=? LIMIT 1`, run.ConversationID)
	if err != nil || len(rows) != 1 {
		return 0
	}
	return rows[0].Revision
}
func (s *AgentRuntimeService) pause(ctx context.Context, run *AgentRun, reason string) error {
	return s.terminalLike(ctx, run, "paused", reason, "", false)
}
func (s *AgentRuntimeService) waitForConfirmation(ctx context.Context, run *AgentRun, confirmationID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND lease_owner=?", run.ID, "running", run.LeaseOwner).Updates(map[string]any{"status": "waiting_confirmation", "lease_owner": "", "lease_expires_at": nil, "revision": gorm.Expr("revision+1")})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "run lease changed")
		}
		return s.appendEvent(ctx, tx, run, "run.waiting_confirmation", nil, map[string]any{"confirmation_id": confirmationID})
	})
}
func (s *AgentRuntimeService) fail(ctx context.Context, run *AgentRun, category string) error {
	return s.terminalLike(ctx, run, "failed", category, "", true)
}
func (s *AgentRuntimeService) complete(ctx context.Context, run *AgentRun) error {
	return s.completeWithReason(ctx, run, "")
}
func (s *AgentRuntimeService) completeWithReason(ctx context.Context, run *AgentRun, completionReason string) error {
	return s.terminalLike(ctx, run, "completed", "", completionReason, true)
}

type terminalOperationSummary struct {
	Completed  int `gorm:"column:completed"`
	Failed     int `gorm:"column:failed"`
	Unfinished int `gorm:"column:unfinished"`
}

func loadTerminalOperationSummary(tx *gorm.DB, runID string) (terminalOperationSummary, error) {
	var summary terminalOperationSummary
	err := tx.Model(&AgentStep{}).Where("run_id=? AND type=?", runID, string(aiagentruntime.StepToolExecute)).
		Select(`COUNT(*) FILTER (WHERE status='completed' AND tool_invocation_id IS NOT NULL) AS completed,
			COUNT(*) FILTER (WHERE status='failed' AND tool_invocation_id IS NOT NULL) AS failed,
			COUNT(*) FILTER (WHERE status NOT IN ('completed','failed','cancelled')) AS unfinished`).
		Scan(&summary).Error
	return summary, err
}

func terminalSafeArgs(decision aiagentruntime.TerminalDecision, operations terminalOperationSummary) json.RawMessage {
	value, _ := json.Marshal(map[string]any{
		"retryable":                  decision.Retryable,
		"completed_operation_count":  operations.Completed,
		"failed_operation_count":     operations.Failed,
		"unfinished_operation_count": operations.Unfinished,
	})
	return value
}

func terminalDecision(run *AgentRun, status, category, completionReason string) aiagentruntime.TerminalDecision {
	if status == string(aiagentruntime.RunCompleted) && category == "" {
		decision := aiagentruntime.TerminalDecision{
			ProtocolVersion:  aiagentruntime.TerminalProtocolVersion,
			Status:           aiagentruntime.RunCompleted,
			TerminalReason:   completionReason,
			CompletionReason: completionReason,
			Mode:             aiagentruntime.FinalizationNone,
		}
		return decision
	}
	return aiagentruntime.DecideTerminal(aiagentruntime.TerminalDecisionInput{
		Status:        aiagentruntime.RunStatus(status),
		ErrorCategory: category,
	})
}

func (s *AgentRuntimeService) terminalLike(ctx context.Context, run *AgentRun, status, category, completionReason string, finished bool) error {
	return s.terminalWithDecision(ctx, run, status, category, completionReason, finished, terminalDecision(run, status, category, completionReason))
}

func (s *AgentRuntimeService) terminalWithDecision(ctx context.Context, run *AgentRun, status, category, completionReason string, finished bool, decision aiagentruntime.TerminalDecision) error {
	return s.commitTerminal(ctx, run, status, category, completionReason, finished, decision, nil)
}
func (s *AgentRuntimeService) commitTerminal(ctx context.Context, run *AgentRun, status, category, completionReason string, finished bool, decision aiagentruntime.TerminalDecision, save func(*gorm.DB) error) error {
	if err := aiagentruntime.ValidateRunTransition(aiagentruntime.RunStatus(run.Status), aiagentruntime.RunStatus(status)); err != nil {
		return errs.New(errs.CodeConflict, err.Error())
	}
	now := s.now()
	updates := map[string]any{
		"status": status, "error_category": category, "completion_reason": completionReason,
		"terminal_protocol_version": decision.ProtocolVersion, "terminal_reason": decision.TerminalReason,
		"finalization_mode": decision.Mode, "retryable": decision.Retryable,
		"user_message_key": decision.UserMessageKey, "safe_summary": decision.SafeSummary,
		"terminal_message_id": run.TerminalMessageID,
		"lease_owner":         "", "lease_expires_at": nil, "revision": gorm.Expr("revision+1"),
	}
	if finished {
		updates["finished_at"] = now
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if save != nil {
			if err := save(tx); err != nil {
				return err
			}
		}
		var followUpID string
		if finished && run.WorkflowRunID == nil {
			var err error
			followUpID, err = s.startQueuedFollowUp(ctx, tx, run)
			if err != nil {
				return err
			}
		}
		operations, e := loadTerminalOperationSummary(tx, run.ID)
		if e != nil {
			return e
		}
		updates["completed_operation_count"] = operations.Completed
		updates["failed_operation_count"] = operations.Failed
		updates["unfinished_operation_count"] = operations.Unfinished
		safeArgs := terminalSafeArgs(decision, operations)
		updates["safe_args"] = safeArgs
		res := tx.Model(&AgentRun{}).Where("id=? AND status=? AND lease_owner=?", run.ID, run.Status, run.LeaseOwner).Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errs.New(errs.CodeConflict, "agent run lease changed")
		}
		if finished && run.WorkflowRunID != nil {
			// Expire handles atomically with every terminal transition, including worker takeover.
			if err := tx.Model(&tooling.ToolScope{}).Where("agent_run_id=? AND expires_at>?", run.ID, now).Update("expires_at", now).Error; err != nil {
				return err
			}
		}
		event := "run." + status
		payload := map[string]any{
			"error_category": category, "completion_reason": completionReason,
			"terminal_protocol_version": decision.ProtocolVersion, "terminal_reason": decision.TerminalReason,
			"finalization_mode": decision.Mode, "finalization_attempted": run.FinalizationAttempted,
			"retryable": decision.Retryable, "user_message_key": decision.UserMessageKey,
			"safe_args": safeArgs, "safe_summary": decision.SafeSummary, "terminal_message_id": run.TerminalMessageID,
			"completed_operation_count": operations.Completed, "failed_operation_count": operations.Failed,
			"unfinished_operation_count": operations.Unfinished,
		}
		if run.WorkflowRunID != nil {
			payload["workflow_run_id"] = *run.WorkflowRunID
			payload["workflow_node_run_id"] = *run.WorkflowNodeRunID
		}
		if followUpID != "" {
			payload["follow_up_run_id"] = followUpID
		}
		if e := s.appendEvent(ctx, tx, run, event, nil, payload); e != nil {
			return e
		}
		if finished && s.writer != nil {
			payload["run_id"], payload["status"] = run.ID, status
			if _, e := s.writer.Append(ctx, tx, outbox.AppendInput{EventType: agentRunTerminalEvent, AggregateType: "ai_agent_run", AggregateID: run.ID, AggregateVersion: int64(run.Revision + 1), Payload: payload}); e != nil {
				return e
			}
			if run.WorkflowRunID == nil {
				return s.enqueuePendingDetachedDeliveries(ctx, tx, run.ConversationID)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	run.Status = status
	run.ErrorCategory = category
	run.CompletionReason = completionReason
	run.TerminalProtocolVersion = decision.ProtocolVersion
	run.TerminalReason = decision.TerminalReason
	run.FinalizationMode = string(decision.Mode)
	run.Retryable = decision.Retryable
	run.UserMessageKey = decision.UserMessageKey
	run.SafeSummary = decision.SafeSummary
	if summary, summaryErr := loadTerminalOperationSummary(s.db.WithContext(ctx), run.ID); summaryErr == nil {
		run.CompletedOperationCount = summary.Completed
		run.FailedOperationCount = summary.Failed
		run.UnfinishedOperationCount = summary.Unfinished
	}
	run.SafeArgsJSON = terminalSafeArgs(decision, terminalOperationSummary{
		Completed: run.CompletedOperationCount, Failed: run.FailedOperationCount, Unfinished: run.UnfinishedOperationCount,
	})
	run.LeaseOwner = ""
	run.LeaseExpiresAt = nil
	if finished {
		run.FinishedAt = &now
	}
	return nil
}

var _ = action.StreamEvent{}
