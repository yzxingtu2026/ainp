package ai

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"gorm.io/gorm"
)

type (
	Conversation                     = conversation.Conversation
	ConversationMessage              = conversation.ConversationMessage
	ContextSnapshot                  = conversation.ContextSnapshot
	AgentRun                         = conversation.AgentRun
	AgentStep                        = conversation.AgentStep
	AgentRunEvent                    = conversation.AgentRunEvent
	PageCaptureRequest               = conversation.PageCaptureRequest
	BackgroundTask                   = conversation.BackgroundTask
	BackgroundTaskStart              = conversation.BackgroundTaskStart
	BackgroundTaskIDRequest          = conversation.BackgroundTaskIDRequest
	BackgroundTaskListRequest        = conversation.BackgroundTaskListRequest
	TaskExecutor                     = conversation.TaskExecutor
	ConversationService              = conversation.ConversationService
	SessionService                   = conversation.SessionService
	Session                          = conversation.Session
	SessionValues                    = conversation.SessionValues
	ContextCompactionService         = conversation.ContextCompactionService
	AgentRuntimeService              = conversation.AgentRuntimeService
	ConversationListRequest          = conversation.ConversationListRequest
	ConversationCreateRequest        = conversation.ConversationCreateRequest
	ConversationCreateForSlotRequest = conversation.ConversationCreateForSlotRequest
	ConversationGetRequest           = conversation.ConversationGetRequest
	ConversationUpdateRequest        = conversation.ConversationUpdateRequest
	ConversationStateRequest         = conversation.ConversationStateRequest
	MessageListRequest               = conversation.MessageListRequest
	MessageGetRequest                = conversation.MessageGetRequest
	MessageCreateRequest             = conversation.MessageCreateRequest
	SnapshotCreateRequest            = conversation.SnapshotCreateRequest
	ModelContextBudget               = conversation.ModelContextBudget
	CompactionDiagnosticsRequest     = conversation.CompactionDiagnosticsRequest
	AgentRunStartRequest             = conversation.AgentRunStartRequest
	AgentRunIDRequest                = conversation.AgentRunIDRequest
	AgentRunListRequest              = conversation.AgentRunListRequest
	AgentRunEventsRequest            = conversation.AgentRunEventsRequest
	PageCaptureSubmitRequest         = conversation.PageCaptureSubmitRequest
	PageCaptureSubmitResponse        = conversation.PageCaptureSubmitResponse
)

const (
	ConversationPurposeWorkspace      = conversation.ConversationPurposeWorkspace
	ConversationPurposeBuilderPreview = conversation.ConversationPurposeBuilderPreview
	CodeSetAgentRunStatus             = conversation.CodeSetAgentRunStatus
	CodeSetAgentStepStatus            = conversation.CodeSetAgentStepStatus
	StateMachineAgentRun              = conversation.StateMachineAgentRun
	AgentRunJobType                   = conversation.AgentRunJobType
	PageCaptureAttachmentResourceType = conversation.PageCaptureAttachmentResourceType
	PageCaptureAttachmentField        = conversation.PageCaptureAttachmentField
	PageCaptureFulfillmentKind        = conversation.PageCaptureFulfillmentKind
)

const agentRunTerminalEvent = conversation.AgentRunTerminalEvent

func NewConversationService(db *gorm.DB, assets aimodelruntime.AssetResolver) *ConversationService {
	return conversation.NewConversationService(db, assets)
}

func NewSessionService(service *ConversationService) *SessionService {
	return conversation.NewSessionService(service)
}

func NewContextCompactionService(db *gorm.DB, service *ConversationService, models aimodel.Resolver) *ContextCompactionService {
	return conversation.NewContextCompactionService(db, service, models)
}

func NewAgentRuntimeService(db *gorm.DB, service *ConversationService, invocations *InvocationService, tools *ToolService, compactor any, writer outbox.Writer, authorization auth.AuthorizationProvider, pages *pagecontext.Registry, providers ...runtimecontext.Provider) *AgentRuntimeService {
	return conversation.NewAgentRuntimeService(db, service, invocations, tools, compactor, writer, authorization, pages, providers...)
}

func ResolveModelContextBudget(limits aimodel.Limits) (ModelContextBudget, error) {
	return conversation.ResolveModelContextBudget(limits)
}
func AgentRunJobDefinition() job.Definition { return conversation.AgentRunJobDefinition() }
func RegisterTaskExecutor(taskType string, executor TaskExecutor) error {
	return conversation.RegisterTaskExecutor(taskType, executor)
}
func RegisterAgentRuntime(a *app.App, service *AgentRuntimeService) error {
	return conversation.RegisterAgentRuntime(a, service)
}

func NewPageCaptureAttachmentPolicy(db *gorm.DB) attachment.AccessPolicy {
	return conversation.NewPageCaptureAttachmentPolicy(db)
}

func memoryRecallAdapter(service *MemoryRetrievalService) conversation.MemoryRecallFunc {
	return func(ctx context.Context, request conversation.MemoryRecallRequest) (conversation.MemoryRecallResponse, error) {
		response, err := service.Retrieve(ctx, MemoryRecallRequest{Automatic: request.Automatic, IncludeExperience: request.IncludeExperience, ExperienceOnly: request.ExperienceOnly, ToolCallIDs: request.ToolCallIDs, Revisions: request.Revisions, SelectTopics: request.SelectTopics, Query: request.Query, AgentID: request.AgentID, Types: request.Types, DateFrom: request.DateFrom, DateTo: request.DateTo, Limit: request.Limit, MaxTokens: request.MaxTokens, NormalOnly: request.NormalOnly})
		if err != nil {
			return conversation.MemoryRecallResponse{}, err
		}
		out := conversation.MemoryRecallResponse{Items: make([]conversation.MemoryRecallItem, len(response.Items))}
		for i, item := range response.Items {
			out.Items[i] = conversation.MemoryRecallItem{Type: item.Type, Inferred: item.Inferred, MemoryClass: item.MemoryClass, Status: item.Status, Expired: item.Expired, Summary: item.Summary, Content: item.Content, Confidence: item.Confidence, Score: item.Score, OccurredAt: item.OccurredAt, OccurredEndAt: item.OccurredEndAt, OccurredTimezone: item.OccurredTimezone, ValidFrom: item.ValidFrom, LocalDate: item.LocalDate, DatePrecision: item.DatePrecision, Provenance: conversation.MemoryProvenanceRef{ItemID: item.Provenance.ItemID, ItemRevision: item.Provenance.ItemRevision, EvidenceIDs: item.Provenance.EvidenceIDs}}
		}
		return out, nil
	}
}

func asGenerateResponse(value any) (aimodelruntime.GenerateResponse, bool) {
	response, ok := value.(aimodelruntime.GenerateResponse)
	if ok {
		return response, true
	}
	pointer, ok := value.(*aimodelruntime.GenerateResponse)
	if ok && pointer != nil {
		return *pointer, true
	}
	return aimodelruntime.GenerateResponse{}, false
}
