package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"gorm.io/gorm"
)

// A persisted confirmation decision must become a tool result for the next
// model turn. The failed tool/step audit fact must not fail the whole Run.
func TestAgentRunConfirmationDecisionResumesModelPostgres(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	admin, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_confirm_resume_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
	db, err := database.Open(dsn + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	fixture, err := tenantdata.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	fixture = fixture.Session(&gorm.Session{})
	if err := fixture.Exec(`INSERT INTO ai_agents (id,tenant_id,owner_user_id,code,name,source,visibility,status,current_version,revision,created_at,updated_at) VALUES ('agent-confirm','tenant-a','user-a','confirm-agent','Confirmation agent','custom','private','enabled',1,1,now(),now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := fixture.Exec(`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by,created_at) VALUES ('version-confirm','tenant-a','agent-confirm',1,'release','fake-chat','{}','{}','{}','user-a',now())`).Error; err != nil {
		t.Fatal(err)
	}
	registry := aitool.NewRegistry()
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tools := ai.NewToolService(db, registry, signer, nil)
	resolver := stubVisionModelResolver{visionAliases: map[string]bool{"fake-chat": true}}
	assets := generatedImageResolver{images: map[string][]byte{"generated-image": makeSamplePNG(t)}}
	conversations := ai.NewConversationService(db, assets)
	invocations := ai.NewInvocationService(db, resolver, nil)
	invocations.SetToolProjector(tools)
	invocations.SetAssetResolver(assets)
	compactions := ai.NewContextCompactionService(db, conversations, resolver)
	if _, err := compactions.ContextTokenLimit(context.Background(), "fake-chat"); err != nil {
		t.Fatalf("fixture model budget: %v", err)
	}
	runtime := ai.NewAgentRuntimeService(db, conversations, invocations, tools, compactions, nil, staticAuthProvider{}, nil, stubRuntimeContextProvider{})
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Principal: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"}, Realm: auth.RealmTenant, SessionID: "session-a", AuthVersion: 1, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience})
	runtime.SetPageCaptureDependencies(assets, nil)
	for _, tc := range []struct {
		status, category string
		pending          bool
		external         bool
	}{
		{status: tooling.ToolConfirmationConsumed},
		{status: tooling.ToolConfirmationConsumed, external: true},
		{status: tooling.ToolConfirmationRejected, category: "confirmation_rejected"},
		{status: tooling.ToolConfirmationExpired, category: "confirmation_expired"},
		{status: tooling.ToolConfirmationCancelled, category: "confirmation_cancelled"},
		{status: tooling.ToolConfirmationPending, category: "confirmation_expired", pending: true},
	} {
		id := tc.status
		if tc.external {
			id += "-external"
		}
		t.Run(id, func(t *testing.T) {
			conversationID, runID := "conversation-"+id, "run-"+id
			confirmationID, invocationID, callID := "confirmation-"+id, "invocation-"+id, "call-"+id
			userContent, _ := json.Marshal([]aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "Execute the operation"}})
			callContent, _ := json.Marshal([]aimodelruntime.ContentPart{{Type: aimodelruntime.PartToolCall, ToolCallID: callID, ToolName: "action__demo_write", Arguments: json.RawMessage(`{}`)}})
			if err := fixture.Exec(`INSERT INTO ai_conversations (id,tenant_id,owner_user_id,title,agent_id,agent_version_id,purpose,visibility,status,revision,created_at,updated_at) VALUES (?,'tenant-a','user-a','Confirmation','agent-confirm','version-confirm','workspace','private','active',1,now(),now())`, conversationID).Error; err != nil {
				t.Fatal(err)
			}
			for seq, message := range []struct {
				role, key string
				content   []byte
			}{{"user", "trigger-" + id, userContent}, {"assistant", "assistant-" + id, callContent}} {
				var messageRunID any
				if message.role == "assistant" {
					messageRunID = runID
				}
				if err := fixture.Exec(`INSERT INTO ai_messages (id,tenant_id,conversation_id,role,status,sequence,content,idempotency_key,run_id) VALUES (?,'tenant-a',?,?,'committed',?,?::jsonb,?,?)`, message.key, conversationID, message.role, seq+1, string(message.content), message.key, messageRunID).Error; err != nil {
					t.Fatal(err)
				}
			}
			run := ai.AgentRun{ID: runID, TenantID: "tenant-a", UserID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, ConversationID: conversationID, ConversationRevision: 1, TriggerMessageID: "trigger-" + id, AgentVersionID: "version-confirm", SessionID: "session-a", AuthVersion: 1, Status: "queued", BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: runID, Revision: 1, CurrentStep: 2}
			if err := fixture.Create(&run).Error; err != nil {
				t.Fatal(err)
			}
			scope := tooling.ToolScope{ID: "scope-" + id, TenantID: "tenant-a", PrincipalID: "user-a", PrincipalKind: string(auth.PrincipalKindAccount), ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Realm: string(auth.RealmTenant), SessionID: "session-a", AuthVersion: 1, AgentRunID: &runID, ConversationID: &conversationID, AllowedSourcesJSON: json.RawMessage(`[]`), AllowedCapabilitiesJSON: json.RawMessage(`[]`), AllowedToolsJSON: json.RawMessage(`[]`), LoadedToolsJSON: json.RawMessage(`[]`), ReferenceEvidenceJSON: json.RawMessage(`[]`), ExpiresAt: time.Now().Add(time.Hour)}
			if err := fixture.Exec(`INSERT INTO ai_tool_scopes (id,tenant_id,principal_id,principal_kind,client_surface,audience,realm,session_id,auth_version,agent_run_id,conversation_id,allowed_sources_json,allowed_capabilities_json,allowed_tools_json,loaded_tools_json,reference_evidence_json,expires_at) VALUES (?,'tenant-a','user-a',?,?,?,'tenant','session-a',1,?,?, '[]','[]','[]','[]','[]',?)`, scope.ID, scope.PrincipalKind, scope.ClientSurface, scope.Audience, runID, conversationID, scope.ExpiresAt).Error; err != nil {
				t.Fatal(err)
			}
			wantStep := "failed"
			wantInvocation := tooling.ToolInvocationFailed
			wantResult := aitool.ResultStatusFailed
			if tc.status == tooling.ToolConfirmationConsumed {
				wantStep, wantInvocation, wantResult = "completed", tooling.ToolInvocationCompleted, aitool.ResultStatusCompleted
			}
			result, _ := json.Marshal(aitool.Result{CallID: callID, Status: wantResult, Summary: tooling.ConfirmationResultSummary(tc.category), ErrorCategory: tc.category})
			invocation := tooling.ToolInvocation{ID: invocationID, TenantID: "tenant-a", PrincipalID: "user-a", ScopeID: scope.ID, AgentRunID: &runID, ToolCallID: callID, ToolID: "action:demo.write", Source: string(aitool.SourceAction), Risk: string(aitool.RiskHigh), SideEffect: string(aitool.SideEffectWrite), Status: wantInvocation, StartedAt: time.Now(), ConfirmationID: &confirmationID, ErrorCategory: tc.category, ResultJSON: result}
			if tc.pending {
				invocation.Status = tooling.ToolInvocationWaitingConfirmation
				invocation.ErrorCategory = ""
			}
			if err := fixture.Exec(`INSERT INTO ai_tool_invocations (id,tenant_id,principal_id,scope_id,agent_run_id,tool_call_id,tool_id,source,risk,side_effect,status,started_at,confirmation_id,error_category,result_json) VALUES (?,'tenant-a','user-a',?,?,?,?,?,'high','write',?,?,?,?,?::jsonb)`, invocationID, scope.ID, runID, callID, invocation.ToolID, invocation.Source, invocation.Status, invocation.StartedAt, confirmationID, invocation.ErrorCategory, string(result)).Error; err != nil {
				t.Fatal(err)
			}
			confirmation := tooling.ToolConfirmation{ID: confirmationID, TenantID: "tenant-a", PrincipalID: "user-a", ScopeID: scope.ID, InvocationID: invocationID, ToolCallID: callID, ToolID: invocation.ToolID, ArgumentsJSON: json.RawMessage(`{}`), ArgumentsSummaryJSON: json.RawMessage(`{}`), Risk: string(aitool.RiskHigh), SideEffect: string(aitool.SideEffectWrite), Status: tc.status, ExpiresAt: time.Now().Add(time.Minute)}
			if tc.pending {
				confirmation.ExpiresAt = time.Now().Add(-time.Minute)
			}
			if err := fixture.Exec(`INSERT INTO ai_tool_confirmations (id,tenant_id,principal_id,scope_id,invocation_id,tool_call_id,tool_id,schema_hash,arguments_hash,arguments_json,arguments_summary_json,risk,side_effect,status,expires_at) VALUES (?,'tenant-a','user-a',?,?,?,?,'','', '{}'::jsonb,'{}'::jsonb,'high','write',?,?)`, confirmationID, scope.ID, invocationID, callID, invocation.ToolID, tc.status, confirmation.ExpiresAt).Error; err != nil {
				t.Fatal(err)
			}
			parentID := "parent-" + id
			for _, step := range []ai.AgentStep{
				{ID: parentID, TenantID: "tenant-a", RunID: runID, StepIndex: 1, Type: "model", Status: "waiting", InputSummary: json.RawMessage(`{}`), OutputSummary: json.RawMessage(`{}`)},
				{ID: "step-" + id, TenantID: "tenant-a", RunID: runID, StepIndex: 2, Type: "tool_execute", Status: "waiting", ParentStepID: &parentID, ConfirmationID: &confirmationID, InputSummary: json.RawMessage(`{}`), OutputSummary: json.RawMessage(`{}`)},
			} {
				if err := fixture.Exec(`INSERT INTO ai_agent_steps (id,tenant_id,run_id,step_index,type,status,parent_step_id,confirmation_id,input_summary,output_summary,created_at) VALUES (?,'tenant-a',?,?,?,?,?,?, '{}'::jsonb,'{}'::jsonb,now())`, step.ID, runID, step.StepIndex, step.Type, step.Status, step.ParentStepID, step.ConfirmationID).Error; err != nil {
					t.Fatal(err)
				}
			}
			if tc.status == tooling.ToolConfirmationConsumed {
				// The detached worker commits (and replays) the image notice while
				// approval is pending. The API and resumed worker read durable facts.
				if err := fixture.Model(&ai.AgentRun{}).Where("id=?", runID).Update("status", "waiting_confirmation").Error; err != nil {
					t.Fatal(err)
				}
				waitEvent := ai.AgentRunEvent{ID: "wait-" + id, TenantID: run.TenantID, RunID: runID, Sequence: 1, Type: "run.waiting_confirmation", Payload: json.RawMessage(`{"conversation_revision":1,"message_sequence":2}`)}
				if err := fixture.Create(&waitEvent).Error; err != nil {
					t.Fatal(err)
				}
				task := ai.BackgroundTask{ID: "image-" + id, TenantID: run.TenantID, PrincipalID: run.UserID,
					RunID: &runID, ConversationID: &conversationID, Kind: conversation.TaskKindExecuted, TaskType: aimodelruntime.ImageGenerationTaskType,
					Status: conversation.TaskCompleted, DeliveryMode: conversation.TaskDeliveryDetached, PayloadJSON: json.RawMessage(`{}`),
					DeadlineAt: time.Now().Add(time.Minute), ResultRef: "attachment:generated-image"}
				if err := fixture.Create(&task).Error; err != nil {
					t.Fatal(err)
				}
				for range 2 {
					if err := runtime.DeliverDetachedTask(ctx, task.ID); err != nil {
						t.Fatal(err)
					}
				}
				if err := runtime.OnConfirmationApprove(ctx, &confirmation); err != nil {
					t.Fatalf("own image blocked approval: %v", err)
				}
				if err := runtime.OnConfirmationDecided(ctx, &confirmation); err != nil {
					t.Fatal(err)
				}
				if tc.external {
					_, err := conversations.AppendRuntimeMessage(ctx, conversationID, "other-run", "assistant", "external", []aimodelruntime.ContentPart{{Type: aimodelruntime.PartOutputText, Text: "external update"}})
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			stream := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{{
				{Type: aimodelruntime.EventResponseStarted, Sequence: 1, ResponseID: "answer"},
				{Type: aimodelruntime.EventOutputItemStarted, Sequence: 2, ResponseID: "answer", ItemID: "answer-item", Item: &aimodelruntime.OutputItem{ID: "answer-item", Type: aimodelruntime.PartOutputText}},
				{Type: aimodelruntime.EventOutputTextDelta, Sequence: 3, ResponseID: "answer", ItemID: "answer-item", Delta: "I will suggest another option."},
				{Type: aimodelruntime.EventOutputItemCompleted, Sequence: 4, ResponseID: "answer", ItemID: "answer-item"},
				{Type: aimodelruntime.EventResponseCompleted, Sequence: 5, ResponseID: "answer", FinishReason: aimodelruntime.FinishCompleted},
			}}}
			runtime.SetModelRuntime(migratedRuntimeModelFactory{source: stream})
			if err := runtime.Execute(ctx, runID, "worker-a"); err != nil {
				t.Fatal(err)
			}
			var saved ai.AgentRun
			if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("id=?", runID).First(&saved).Error; err != nil {
				t.Fatal(err)
			}
			if tc.external {
				if saved.Status != "failed" || saved.ErrorCategory != "conversation_revision_changed" || len(stream.requests) != 0 {
					t.Fatalf("external update was accepted: %s/%s", saved.Status, saved.ErrorCategory)
				}
				return
			}
			if saved.Status != "completed" || saved.ErrorCategory != "" {
				t.Fatalf("run status=%s category=%s", saved.Status, saved.ErrorCategory)
			}
			if len(stream.requests) == 0 {
				t.Fatal("model was not called after confirmation decision")
			}
			found := false
			for i, message := range stream.requests[0].Messages {
				for _, part := range message.Content {
					if part.Type != aimodelruntime.PartToolResult || part.ToolCallID != callID {
						continue
					}
					if tc.status == tooling.ToolConfirmationConsumed {
						if i == 0 || stream.requests[0].Messages[i-1].Role != aimodelruntime.RoleAssistant || !slices.ContainsFunc(stream.requests[0].Messages[i-1].Content, func(p aimodelruntime.ContentPart) bool {
							return p.Type == aimodelruntime.PartToolCall && p.ToolCallID == callID
						}) {
							t.Fatal("image notice split the tool call from its result")
						}
					}
					var got aitool.Result
					if err := json.Unmarshal(part.Result, &got); err != nil || got.Status != wantResult || got.ErrorCategory != tc.category {
						t.Fatalf("model received wrong tool fact: %#v %v", got, err)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("decision tool result did not reach model")
			}
			var steps []ai.AgentStep
			if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("run_id=? AND step_index<=2", runID).Order("step_index").Find(&steps).Error; err != nil || len(steps) != 2 {
				t.Fatalf("audit steps missing: %#v %v", steps, err)
			}
			for _, step := range steps {
				if step.Status != wantStep || step.ErrorCategory != tc.category {
					t.Fatalf("decision step audit wrong: %#v", step)
				}
			}
			if steps[1].ToolInvocationID == nil || *steps[1].ToolInvocationID != invocationID {
				t.Fatalf("decision step lost invocation link: %#v", steps[1])
			}
			var savedInvocation tooling.ToolInvocation
			if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("id=?", invocationID).First(&savedInvocation).Error; err != nil || savedInvocation.Status != wantInvocation || savedInvocation.ErrorCategory != tc.category {
				t.Fatalf("decision invocation audit wrong: status=%s category=%s err=%v", savedInvocation.Status, savedInvocation.ErrorCategory, err)
			}
			if tc.pending {
				var savedConfirmation tooling.ToolConfirmation
				if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("id=?", confirmationID).First(&savedConfirmation).Error; err != nil || savedConfirmation.Status != tooling.ToolConfirmationExpired {
					t.Fatalf("pending confirmation was not expired: status=%s err=%v", savedConfirmation.Status, err)
				}
			}
			var events []ai.AgentRunEvent
			if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("run_id=?", runID).Find(&events).Error; err != nil {
				t.Fatal(err)
			}
			for _, event := range events {
				if event.Type == "run.failed" {
					t.Fatal("decision created a run-level failure event")
				}
			}
			before := len(events)
			if err := runtime.Execute(ctx, runID, "replay-worker"); err != nil {
				t.Fatal(err)
			}
			if err := tenantdata.GuardedDB(db).WithContext(ctx).Where("run_id=?", runID).Find(&events).Error; err != nil || len(events) != before || len(stream.requests) != 1 {
				t.Fatalf("replay duplicated model or audit: events=%d/%d requests=%d err=%v", len(events), before, len(stream.requests), err)
			}
		})
	}
}
