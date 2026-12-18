package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/yzxingtu2026/ainp/platform/framework/aiagentruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

var errEinoToolWait = errors.New("agent tool is waiting for user input")

// runEinoTurn keeps the database as the source of truth for every Tool Call and
// Result. ADK drives model and tool execution, then returns directly so the
// next turn can use a freshly projected Scope.
func (s *AgentRuntimeService) runEinoTurn(ctx context.Context, run *AgentRun, step *AgentStep, version agentpkg.AgentVersion, request aimodelruntime.GenerateRequest, contextWindow int, repetition *aiagentruntime.ToolCallRepetition) (response aimodelruntime.GenerateResponse, reasoningText string, waitMode toolWaitMode, err error) {
	if s.modelRuntime == nil || s.tools == nil {
		return response, "", toolWaitNone, fmt.Errorf("Eino runtime is unavailable")
	}
	model, err := s.modelRuntime.NewChatModel(ctx, request.ModelAlias, aimodel.FeatureStreaming, aimodel.FeatureToolCalling)
	if err != nil {
		return response, "", toolWaitNone, err
	}
	native, ok := model.(einoadapter.RuntimeModel)
	if !ok {
		return response, "", toolWaitNone, fmt.Errorf("resolved model does not support Eino ADK")
	}
	_, definitions, err := s.tools.ProjectModelTools(ctx, request.ToolScopeID)
	if err != nil {
		return response, "", toolWaitNone, err
	}
	var previous modelruntime.ModelInvocation
	baseline := 0
	if err := s.db.WithContext(ctx).Where("agent_run_id=? AND mode=? AND usage_reported=?", run.ID, "stream", true).
		Order("started_at DESC").First(&previous).Error; err == nil && previous.InputTokens != nil {
		baseline = int(*previous.InputTokens)
		if previous.OutputTokens != nil {
			baseline += int(*previous.OutputTokens)
		}
	}
	if err := s.startDeltaStream(ctx, run); err != nil {
		return response, "", toolWaitNone, err
	}
	defer func() {
		if flushErr := s.endDeltaStream(ctx, run); flushErr != nil {
			err = errors.Join(err, flushErr)
		}
	}()
	called := make(map[string]bool)
	middleware := s.middleware
	middleware.ContextWindowTokens = contextWindow
	middleware.UsageBaselineTokens = baseline
	if trusted, ok := runtimecontext.FromContext(ctx); ok && trusted.AutoMemoryEnabled && s.nativeMemory != nil && s.nativeMemoryStore != nil && s.nativeMemoryAuth != nil {
		agentID := trusted.AgentID
		namespace, err := s.nativeMemoryAuth.Resolve(ctx, &agentID, trusted.MemoryProjectID)
		if err != nil {
			return response, "", toolWaitNone, err
		}
		middleware.NativeMemory = &einoadapter.NativeMemoryConfig{Backend: s.nativeMemory, Store: s.nativeMemoryStore, Namespace: namespace, SessionID: run.ConversationID}
	}
	middleware.MemoryRecall = func(ctx context.Context, query string) (string, error) {
		trusted, ok := runtimecontext.FromContext(ctx)
		if !ok {
			return "", nil
		}
		messages, refs := s.injectMemoryRecall(ctx, run, version, []aimodelruntime.Message{{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: query}}}}, trusted)
		if len(refs) == 0 {
			return "", nil
		}
		if run.ContextSnapshotID != nil {
			if err := s.attachMemoryRecallRefs(ctx, *run.ContextSnapshotID, refs); err != nil {
				return "", err
			}
		}
		return messages[0].Content[0].Text, nil
	}
	middleware.OnSummaryFallback = func(ctx context.Context) {
		logging.Warn(ctx, "agent summary degraded to compacted context", "run_id", run.ID)
	}
	middleware.OnSummaryStart = func(ctx context.Context, tokens, messages int) error {
		return s.emitCompactionEvent(ctx, run, step, "run.compaction_started", map[string]any{"estimated_tokens": tokens, "messages": messages})
	}
	middleware.OnSummaryFailed = func(ctx context.Context) error {
		return s.emitCompactionEvent(ctx, run, step, "run.compaction_failed", map[string]any{"status": "failed"})
	}
	summaryIndex := 0
	middleware.OnSummary = func(ctx context.Context, event einoadapter.SummaryEvent) error {
		if flusher, ok := s.compactor.(interface {
			FlushBeforeSummarization(context.Context, string) error
		}); ok {
			if err := flusher.FlushBeforeSummarization(ctx, run.ConversationID); err != nil {
				return err
			}
		}
		recorder, ok := s.compactor.(interface {
			RecordSummary(context.Context, *AgentRun, string, string, int, einoadapter.SummaryEvent) (*ContextSnapshot, error)
		})
		if !ok {
			return fmt.Errorf("session summary recorder unavailable")
		}
		summaryIndex++
		snapshot, err := recorder.RecordSummary(ctx, run, step.ID, request.ModelAlias, summaryIndex, event)
		if err != nil {
			return err
		}
		if trusted, ok := runtimecontext.FromContext(ctx); ok {
			if err := s.attachRuntimeContextRefs(ctx, snapshot.ID, trusted); err != nil {
				return err
			}
		}
		if page, ok := pagecontext.FromContext(ctx); ok {
			if err := s.attachPageContextRefs(ctx, snapshot.ID, page); err != nil {
				return err
			}
		}
		run.Compactions++
		run.ContextSnapshotID = &snapshot.ID
		if err := s.persistCounters(ctx, run); err != nil {
			return err
		}
		return s.emitCompactionEvent(ctx, run, step, "run.compaction_completed", map[string]any{"before_messages": event.BeforeMessages, "after_messages": event.AfterMessages, "after_estimated_tokens": event.AfterTokens, "compactions": run.Compactions})
	}
	if s.invocations != nil {
		releaseImages, err := s.invocations.ResolveRequestImages(ctx, &request)
		if err != nil {
			return response, "", toolWaitNone, err
		}
		defer releaseImages()
	}
	// Unprojected tools are not ReturnDirectly, so one turn may loop through
	// several model calls; each assistant persist needs its own idempotency key.
	assistantPersistSeq := 0
	result, err := einoadapter.RunAgentTurn(ctx, native, request, definitions, middleware,
		einoadapter.TurnCallbacks{
			ToolCallRepetition: repetition,
			AfterModelWithReasoning: func(ctx context.Context, answer aimodelruntime.GenerateResponse, reasoning string) error {
				response = answer
				reasoningText = reasoning
				var calls []aimodelruntime.OutputItem
				text := ""
				for _, item := range answer.Output {
					if item.Type == aimodelruntime.PartToolCall {
						calls = append(calls, item)
					} else if item.Type == aimodelruntime.PartOutputText {
						text += item.Text
					}
				}
				if len(calls) == 0 {
					return nil
				}
				assistantPersistSeq++
				return s.appendAssistantToolCalls(ctx, run, step, text, reasoning, calls, assistantPersistSeq)
			},
			ExecuteTool: func(ctx context.Context, call aimodelruntime.OutputItem) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				// eino's sequential runner does not halt on a prior tool error,
				// so once a call waits for confirmation/page capture, every later
				// call in the batch must short-circuit to a deferred result instead
				// of executing and spawning parallel confirmations.
				if waitMode != toolWaitNone {
					return errEinoToolWait
				}
				if cancelled, err := s.runAlreadyCancelled(ctx, run.ID); err != nil {
					return err
				} else if cancelled {
					return context.Canceled
				}
				if called[call.ToolCallID] {
					return fmt.Errorf("duplicate tool call ID")
				}
				called[call.ToolCallID] = true
				mode, err := s.executeToolCall(ctx, run, request.ToolScopeID, call)
				if err != nil {
					return err
				}
				run.ToolCalls++
				if err := s.persistCounters(ctx, run); err != nil {
					return err
				}
				if mode != toolWaitNone {
					waitMode = mode
					return errEinoToolWait
				}
				return nil
			},
			OnDelta: func(ctx context.Context, delta string) error {
				return s.emitDelta(ctx, run, delta)
			},
			OnReasoningDelta: func(ctx context.Context, delta string) error {
				return s.emitReasoningDelta(ctx, run, delta)
			},
		})
	if result.Response.FinishReason != "" {
		response = result.Response
	}
	if waitMode != toolWaitNone {
		if err != nil && !errors.Is(err, errEinoToolWait) {
			return response, reasoningText, waitMode, err
		}
		for _, call := range response.Output {
			if call.Type == aimodelruntime.PartToolCall && !called[call.ToolCallID] {
				if e := s.appendSyntheticToolFailure(ctx, run, call, "deferred_for_confirmation", "tool call was not executed because another call requires confirmation; retry after confirmation if still needed"); e != nil {
					return response, reasoningText, waitMode, e
				}
			}
		}
		return response, reasoningText, waitMode, nil
	}
	if err != nil {
		return response, reasoningText, toolWaitNone, err
	}
	if response.FinishReason == "" {
		return response, reasoningText, toolWaitNone, fmt.Errorf("Eino agent returned no model response")
	}
	return response, reasoningText, toolWaitNone, nil
}
