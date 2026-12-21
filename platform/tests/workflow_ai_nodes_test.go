package tests

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	access "github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func workflowModelFixture(t *testing.T) *sandboxExecFixture {
	t.Helper()
	addr := os.Getenv("AINP_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("工作流队列需要 Redis")
	}
	return newSandboxExecFixture(t, func(c *config.Config) {
		enabled := true
		c.Redis.Addr = addr
		c.Jobs.Enabled = &enabled
		c.Outbox.Enabled = &enabled
	})
}

func workflowModelGraph(kind string, config map[string]any) map[string]any {
	node := func(id, kind string, c map[string]any) any {
		return map[string]any{"id": id, "type": kind, "config": c, "position": map[string]int{"x": 0, "y": 0}}
	}
	return map[string]any{"schema_version": 1, "nodes": []any{node("start", "trigger.manual", map[string]any{}), node("generate", kind, config)}, "edges": []any{map[string]string{"source": "start", "target": "generate"}}}
}

func workflowOwnerToken(t *testing.T, f *sandboxExecFixture) string {
	t.Helper()
	seedRunOwner(t, f)
	now := time.Now()
	actor := auth.MustFromContext(f.ownerCtx)
	session := access.AuthSession{ID: actor.SessionID, TenantID: actor.TenantID, PrincipalID: actor.PrincipalID, AccountID: &actor.PrincipalID, PrincipalKind: string(auth.PrincipalKindAccount), Realm: "tenant", ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, AuthVersion: 1, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := f.fresh().Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	token, _, err := f.platform.App.Tokens.Issue(actor.TenantID, actor.PrincipalID, session.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestWorkflowAgentCreateCompletion(t *testing.T) {
	f := workflowModelFixture(t)
	const token = "dev:tenant-a:user-a:*"
	catalog := f.post("/api/v1/workflows/node_catalog", token, struct{}{})
	f.expect(catalog, "")
	var nodes studio.Catalog
	if err := json.Unmarshal(catalog.Data, &nodes); err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(nodes.Actions, func(a studio.ActionNode) bool { return a.ActionID == ai.ActionAgentCreate })
	if index < 0 {
		t.Fatal("agent_create missing from catalog")
	}
	source := nodes.Actions[index]
	if !source.EventTriggerCandidate || !source.EventFields.Resource || !slices.Equal(source.EventFields.Input, []string{"code", "name"}) || !slices.Equal(source.EventFields.Output, []string{"code", "name", "status", "revision"}) {
		t.Fatalf("unexpected agent event contract: %+v", source.EventFields)
	}

	models := f.platform.App.ModelResolver.(*ai.Service)
	provider, err := models.CreateProvider(f.ownerCtx, ai.ProviderCreateRequest{Code: "event-model", Name: "Event fixture", Protocols: []string{aimodel.ProtocolOpenAICompatible}, BaseURL: "https://example.org/v1", Credential: "fixture", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	deployment, err := models.CreateDeployment(f.ownerCtx, ai.DeploymentCreateRequest{
		Code: "event-chat", DisplayName: "Chat", RemoteModelID: "chat", ProviderID: provider.(ai.Provider).ID, ModelType: aimodel.ModelTypeChat, Status: "enabled",
		Capabilities: aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText}, OutputModalities: []aimodel.Modality{aimodel.ModalityText}, Features: []aimodel.Feature{aimodel.FeatureStreaming, aimodel.FeatureToolCalling}},
		Limits:       aimodel.Limits{ContextWindow: 32000, MaxOutputTokens: 4096},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = models.UpsertAlias(f.ownerCtx, ai.AliasUpsertRequest{Code: "event-chat", DeploymentID: deployment.(ai.Deployment).ID}); err != nil {
		t.Fatal(err)
	}
	reply := f.post("/api/v1/ai/agents/create", token, map[string]string{"code": "event-agent", "name": "Event agent", "model_alias": "event-chat", "tenant_instructions": "private fixture prompt"})
	f.expect(reply, "")
	var created agentpkg.Agent
	if err := json.Unmarshal(reply.Data, &created); err != nil || created.ID == "" {
		t.Fatalf("agent creation: %v", err)
	}
	var row outbox.Event
	if err := f.fresh().Where("event_type = ? AND aggregate_id = ? AND tenant_id = ?", "action.completed", ai.ActionAgentCreate, "tenant-a").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	var event action.Completion
	if err := json.Unmarshal(row.PayloadJSON, &event); err != nil {
		t.Fatal(err)
	}
	if event.ResourceID != created.ID || event.ResourceType != agentpkg.AgentAvatarResourceType ||
		len(event.Input) != 2 || string(event.Input["code"]) != `"event-agent"` || string(event.Input["name"]) != `"Event agent"` ||
		len(event.Output) != 4 || string(event.Output["code"]) != `"event-agent"` || string(event.Output["name"]) != `"Event agent"` || string(event.Output["status"]) != `"draft"` || string(event.Output["revision"]) != "1" {
		t.Fatalf("unexpected agent completion: %+v", event)
	}
}

func TestWorkflowAgentPublishConfirmationGate(t *testing.T) {
	f := workflowModelFixture(t)
	seedWorkflowChat(t, f, true)
	const admin = "dev:tenant-a:user-a:*"
	cfg := map[string]any{"agent_code": "exec-agent", "agent_version": 1, "arguments": map[string]string{"message": "ping"}}
	if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"contract_key": "", "contract_version": ""}).Error; err != nil {
		t.Fatal(err)
	}
	f.expect(f.post("/api/v1/workflows/create", admin, map[string]any{"code": "gate", "name": "gate", "enabled": true, "graph_json": workflowModelGraph("agent", cfg)}), "")
	// Use persisted bindings and the actual publisher. The declaration on a
	// slot or Action controls acceptance independently of the workflow config.
	registry := f.platform.App.ToolRegistry
	if err := registry.Refresh(f.ownerCtx); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{"confirmation": "builtin:image.generate"}
	for _, d := range registry.List() {
		if d.Risk == "high" || d.Risk == "critical" {
			cases[string(d.Risk)] = d.ID
		}
	}
	if len(cases) != 3 {
		t.Fatal("缺少高风险或关键风险工具夹具")
	}
	for label, id := range cases {
		t.Run(label, func(t *testing.T) {
			binding := agentpkg.AgentToolBinding{ID: uuid.NewString(), TenantID: "tenant-a", AgentID: "agent-exec", ToolID: id, Status: "enabled"}
			if err := f.fresh().Create(&binding).Error; err != nil {
				t.Fatal(err)
			}
			reply := f.post("/api/v1/workflows/publish", admin, map[string]any{"code": "gate", "revision": 1})
			if reply.Key != "workflow.invalid_graph" {
				t.Fatalf("unexpected publish result %s", reply.Key)
			}
			if err := f.fresh().Delete(&binding).Error; err != nil {
				t.Fatal(err)
			}
		})
	}
	f.expect(f.post("/api/v1/workflows/publish", admin, map[string]any{"code": "gate", "revision": 1}), "")
}

func TestWorkflowLiveModelNodes(t *testing.T) {
	for _, tc := range []struct {
		kind, prefix, protocol, key string
		model                       aimodel.ModelType
	}{
		{"agent", "AINP_TEST_LLM_", aimodel.ProtocolOpenAICompatible, "message", aimodel.ModelTypeChat},
		{"image.generate", "AINP_TEST_IMAGE_", aimodel.ProtocolOpenAICompatible, "prompt", aimodel.ModelTypeImage},
		{"video.generate", "AINP_TEST_VIDEO_BAILIAN_", aimodel.ProtocolDashScopeVideo, "prompt", aimodel.ModelTypeVideo},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			cfg, ok := liveLLMFromEnv(tc.prefix, tc.protocol)
			if !ok && tc.model == aimodel.ModelTypeVideo {
				cfg, ok = liveLLMFromEnv("AINP_TEST_VIDEO_ARK_", aimodel.ProtocolArkVideo)
			}
			if !ok {
				t.Skip("对应的真实模型测试配置缺失")
			}
			f := workflowModelFixture(t)
			token := workflowOwnerToken(t, f)
			a := f.platform.App
			svc := a.ModelResolver.(*ai.Service)
			ctx := f.ownerCtx
			pv, err := svc.CreateProvider(ctx, ai.ProviderCreateRequest{Code: "wf-model", Name: "Workflow", BaseURL: cfg.baseURL, Protocols: []string{cfg.protocol}, Credential: cfg.apiKey, Status: "enabled"})
			if err != nil {
				t.Fatalf("创建测试供应商失败 (%T)", err)
			}
			provider := pv.(ai.Provider)
			capabilities := aimodel.Capabilities{InputModalities: []aimodel.Modality{aimodel.ModalityText}}
			req := ai.DeploymentCreateRequest{Code: "wf-model", DisplayName: "Workflow", RemoteModelID: cfg.model, ProviderID: provider.ID, ModelType: tc.model, Status: "enabled"}
			switch tc.model {
			case aimodel.ModelTypeChat:
				capabilities.OutputModalities = []aimodel.Modality{aimodel.ModalityText}
				capabilities.Features = []aimodel.Feature{aimodel.FeatureStreaming, aimodel.FeatureToolCalling}
				req.Limits = aimodel.Limits{ContextWindow: 32000, MaxOutputTokens: 4096}
			case aimodel.ModelTypeImage:
				capabilities.OutputModalities = []aimodel.Modality{aimodel.ModalityImage}
				capabilities.Features = []aimodel.Feature{aimodel.FeatureImageGeneration}
			case aimodel.ModelTypeVideo:
				pt, _ := a.AIProviderTypes.Get(cfg.protocol)
				capabilities = pt.Capabilities
			}
			req.Capabilities = capabilities
			dep, err := svc.CreateDeployment(ctx, req)
			if err != nil {
				t.Fatal("创建测试部署失败", err)
			}
			if _, err = svc.UpsertAlias(ctx, ai.AliasUpsertRequest{Code: "wf-model", DeploymentID: dep.(ai.Deployment).ID}); err != nil {
				t.Fatal(err)
			}
			nodeConfig := map[string]any{"mapping": map[string]string{tc.key: "$input/request"}}
			prompt := "一艘红色纸船漂浮在平静的蓝色湖面上，无人。"
			if tc.model == aimodel.ModelTypeChat {
				prompt = "Reply with this JSON object only, without markdown: {\"workflow\":true}"
				nodeConfig["agent_code"], nodeConfig["agent_version"] = "exec-agent", 1
				if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"contract_key": "", "contract_version": ""}).Error; err != nil {
					t.Fatal(err)
				}
				if err := f.fresh().Model(&agentpkg.AgentVersion{}).Where("id=?", "version-exec").Update("model_alias", "wf-model").Error; err != nil {
					t.Fatal(err)
				}
			} else {
				nodeConfig["waive_confirmation"] = true
				key := "ai.default_" + string(tc.model) + "_model"
				if err := f.fresh().Create(&model.TenantSettingValue{ID: uuid.NewString(), TenantID: "tenant-a", SettingKey: key, SchemaVersion: 1, ValueJSON: []byte(`{"model_alias":"wf-model"}`)}).Error; err != nil {
					t.Fatal(err)
				}
			}
			run, row, err := executeModelWorkflow(t, f, token, tc.kind, nodeConfig, prompt)
			if err != nil || row.Status != studio.Succeeded {
				t.Fatalf("节点终态 %s: %v", row.Status, err)
			}
			var mapped map[string]string
			if json.Unmarshal(row.InputJSON, &mapped) != nil || mapped[tc.key] != prompt {
				t.Fatal("输入映射未落库")
			}
			db := tenant.GuardedDB(f.platform.DB).WithContext(ctx)
			if tc.model == aimodel.ModelTypeChat {
				var out struct {
					AgentRunID string `json:"agent_run_id"`
					Text       string
					Structured map[string]bool
				}
				if json.Unmarshal(row.OutputJSON, &out) != nil || !out.Structured["workflow"] || out.Text == "" {
					t.Fatal("智能体最终输出未落库")
				}
				var count int64
				if err := db.Model(&ai.AgentRun{}).Where("id=? AND status='completed' AND workflow_run_id=? AND workflow_node_run_id=? AND conversation_id IS NULL AND trigger_message_id IS NULL", out.AgentRunID, run.ID, row.ID).Count(&count).Error; err != nil || count != 1 {
					t.Fatal("智能体来源关联错误", err)
				}
				if err := db.Model(&audit.Record{}).Where("workflow_run_id=? AND agent_run_id=?", run.ID, out.AgentRunID).Count(&count).Error; err != nil || count == 0 {
					t.Fatal("缺少工作流智能体审计", err)
				}
				if err := db.Model(&ai.ConversationMessage{}).Where("run_id=?", out.AgentRunID).Count(&count).Error; err != nil || count != 0 {
					t.Fatal("工作流写入了会话消息", err)
				}
			} else {
				var out struct {
					AttachmentID string `json:"attachment_id"`
				}
				if json.Unmarshal(row.OutputJSON, &out) != nil || out.AttachmentID == "" {
					t.Fatal("节点未返回附件")
				}
				var scheduled int64
				if err := db.Model(&job.Run{}).Where("job_type IN ?", []string{"ai.background_task.execute", studio.RunJobType}).Count(&scheduled).Error; err != nil || scheduled != 0 {
					t.Fatal("媒体生成额外调度了 worker 作业", err)
				}
				var asset model.Attachment
				if err := db.First(&asset, "id=? AND tenant_id=?", out.AttachmentID, "tenant-a").Error; err != nil || !strings.HasPrefix(asset.ContentType, string(tc.model)+"/") {
					t.Fatal("生成附件不可用", err)
				}
			}
		})
	}
}

func executeModelWorkflow(t *testing.T, f *sandboxExecFixture, token, kind string, config map[string]any, input string) (studio.WorkflowRun, studio.WorkflowNodeRun, error) {
	t.Helper()
	const admin = "dev:tenant-a:user-a:*"
	f.expect(f.post("/api/v1/workflows/create", admin, map[string]any{"code": "model-node", "name": "model-node", "enabled": true, "graph_json": workflowModelGraph(kind, config)}), "")
	f.expect(f.post("/api/v1/workflows/publish", admin, map[string]any{"code": "model-node", "revision": 1}), "")
	reply := f.post("/api/v1/workflows/run", token, map[string]any{"code": "model-node", "input": map[string]string{"request": input}})
	f.expect(reply, "")
	var run studio.WorkflowRun
	if err := json.Unmarshal(reply.Data, &run); err != nil {
		t.Fatal(err)
	}
	handler, ok := f.platform.App.Jobs.Registry.Handler(studio.RunJobType)
	if !ok {
		t.Fatal("缺少工作流 worker")
	}
	payload, _ := json.Marshal(studio.RunRequest{RunID: run.ID})
	// Only this workflow job runs; no other worker consumes generated tasks.
	err := handler.Handle(f.ownerCtx, job.Envelope{ID: uuid.NewString(), TenantID: "tenant-a", ActorID: "user-a", Attempt: 1}, payload, nil)
	var row studio.WorkflowNodeRun
	if read := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx).Where("run_id=? AND node_id=?", run.ID, "generate").First(&row).Error; read != nil {
		t.Fatal(read)
	}
	return run, row, err
}

type unavailableWorkflowModel struct{ wait bool }

func (m unavailableWorkflowModel) NewChatModel(ctx context.Context, _ string, _ ...aimodel.Feature) (einoadapter.ChatModel, error) {
	if m.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, errors.New("provider unavailable")
}

func TestWorkflowAgentFailureAndTimeout(t *testing.T) {
	for _, tc := range []struct {
		summary string
		wait    bool
	}{{"执行失败", false}, {"执行超时", true}} {
		t.Run(tc.summary, func(t *testing.T) {
			f := workflowModelFixture(t)
			token := workflowOwnerToken(t, f)
			f.runtime.SetModelRuntime(unavailableWorkflowModel{tc.wait})
			f.platform.App.WorkflowAgent = f.runtime
			if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"contract_key": "", "contract_version": ""}).Error; err != nil {
				t.Fatal(err)
			}
			run, node, err := executeModelWorkflow(t, f, token, "agent", map[string]any{"agent_code": "exec-agent", "agent_version": 1, "arguments": map[string]string{"message": "ping"}, "timeout_seconds": 1}, "")
			if err == nil || node.Status != studio.Failed || !strings.Contains(node.Error, tc.summary) {
				t.Fatalf("节点错误摘要 %s", node.Error)
			}
			var record ai.AgentRun
			if err := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx).First(&record, "workflow_run_id=?", run.ID).Error; err != nil || record.Status != "failed" || !strings.Contains(node.Error, record.ID) {
				t.Fatal("失败状态或智能体运行关联错误", err)
			}
		})
	}
}

func TestWorkflowAgentBoundReadTool(t *testing.T) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	const toolID = "builtin:test.lookup"
	slot := &fakeRuntimeSlot{id: toolID, runtimeRef: "test.lookup", visible: true}
	if err := f.tools.Registry().RegisterSlot(slot); err != nil {
		t.Fatal(err)
	}
	if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"contract_key": "", "contract_version": ""}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.fresh().Create(&agentpkg.AgentToolBinding{ID: uuid.NewString(), TenantID: "tenant-a", AgentID: "agent-exec", ToolID: toolID, Status: "enabled"}).Error; err != nil {
		t.Fatal(err)
	}
	events := execToolCallEvents("wf-call", "{}")
	events[1].Item.ToolName = tooling.ModelToolName(toolID)
	adapter := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{events, execFinalEvents("verified")}}
	f.runtime.SetModelRuntime(migratedRuntimeModelFactory{source: adapter})
	f.platform.App.WorkflowAgent = f.runtime
	run, node, err := executeModelWorkflow(t, f, token, "agent", map[string]any{"agent_code": "exec-agent", "agent_version": 1, "mapping": map[string]string{"message": "$input/request"}}, "lookup")
	if err != nil || node.Status != studio.Succeeded || !strings.Contains(string(node.OutputJSON), "verified") {
		t.Fatal("智能体工具调用或末轮输出失败", err)
	}
	var agent ai.AgentRun
	db := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx)
	if err := db.First(&agent, "workflow_run_id=?", run.ID).Error; err != nil || agent.ToolCalls != 1 || agent.ModelCalls != 2 {
		t.Fatal("模型或工具计数错误", err)
	}
	var count int64
	if err := db.Model(&tooling.ToolInvocation{}).Where("agent_run_id=? AND tool_id=? AND status='completed'", agent.ID, toolID).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("缺少已完成工具调用记录", err)
	}
	var scope tooling.ToolScope
	if err := db.First(&scope, "agent_run_id=?", agent.ID).Error; err != nil || scope.ExpiresAt.After(time.Now()) {
		t.Fatal("终态工具授权未收回", err)
	}
	if _, _, err := f.tools.ProjectModelTools(f.ownerCtx, scope.ID); err == nil {
		t.Fatal("终态工具授权仍可复用")
	}
}

func seedWorkflowChat(t *testing.T, f *sandboxExecFixture, tools bool) {
	t.Helper()
	seedWorkflowChatCapabilities(t, f, tools, false)
}

func seedWorkflowChatCapabilities(t *testing.T, f *sandboxExecFixture, tools, vision bool) {
	t.Helper()
	svc := f.platform.App.ModelResolver.(*ai.Service)
	provider, err := svc.CreateProvider(f.ownerCtx, ai.ProviderCreateRequest{Code: "test-provider", Name: "test", Protocols: []string{aimodel.ProtocolOpenAICompatible}, BaseURL: "https://example.org/v1", Credential: "fixture", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	m := workflowChatModel(aimodel.ProtocolOpenAICompatible)
	if vision {
		m.Capabilities.Features = append(m.Capabilities.Features, aimodel.FeatureVision)
		m.Capabilities.InputModalities = append(m.Capabilities.InputModalities, aimodel.ModalityImage)
	}
	if tools {
		m.Capabilities.Features = append(m.Capabilities.Features, aimodel.FeatureToolCalling)
	}
	dep, err := svc.CreateDeployment(f.ownerCtx, ai.DeploymentCreateRequest{Code: "test-chat", DisplayName: "Test", RemoteModelID: "test", ModelType: m.ModelType, ProviderID: provider.(ai.Provider).ID, Capabilities: m.Capabilities, Limits: m.Limits, Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertAlias(f.ownerCtx, ai.AliasUpsertRequest{Code: "fake-chat", DeploymentID: dep.(ai.Deployment).ID}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowAgentReleaseIsPinned(t *testing.T) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	seedWorkflowChat(t, f, true)
	const admin = "dev:tenant-a:user-a:*"
	const code = "pinned-reference"
	if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"contract_key": "", "contract_version": ""}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"agent_code": "exec-agent", "agent_version": 1, "system_prompt": "node", "message_template": "read {{message}}", "arguments": map[string]string{"message": "data"}}
	f.expect(f.post("/api/v1/workflows/create", admin, map[string]any{"code": code, "name": code, "enabled": true, "graph_json": workflowModelGraph("agent", cfg)}), "")
	f.expect(f.post("/api/v1/workflows/publish", admin, map[string]any{"code": code, "revision": 1}), "")
	if err := f.fresh().Create(&agentpkg.AgentVersion{ID: "next-release", TenantID: "tenant-a", AgentID: "agent-exec", Version: 2, Kind: "release", ModelAlias: "another", TenantInstructions: "new", CreatedBy: "user-a"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.fresh().Model(&agentpkg.Agent{}).Where("id=?", "agent-exec").Updates(map[string]any{"current_version": 2, "has_draft": true, "draft_tenant_instructions": "draft"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.fresh().Create(&agentpkg.AgentToolBinding{ID: uuid.NewString(), TenantID: "tenant-a", AgentID: "agent-exec", ToolID: "builtin:image.generate", Status: "enabled", CreatedBy: "user-a"}).Error; err != nil {
		t.Fatal(err)
	}
	adapter := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{execFinalEvents("pinned")}}
	f.platform.App.WorkflowAgent.(*ai.AgentRuntimeService).SetModelRuntime(migratedRuntimeModelFactory{source: adapter})
	reply := f.post("/api/v1/workflows/run", token, map[string]any{"code": code})
	f.expect(reply, "")
	var run studio.WorkflowRun
	if err := json.Unmarshal(reply.Data, &run); err != nil {
		t.Fatal(err)
	}
	handler, _ := f.platform.App.Jobs.Registry.Handler(studio.RunJobType)
	payload, _ := json.Marshal(studio.RunRequest{RunID: run.ID})
	if err := handler.Handle(f.ownerCtx, job.Envelope{ID: uuid.NewString(), TenantID: "tenant-a", ActorID: "user-a", Attempt: 1}, payload, nil); err != nil {
		t.Fatal(err)
	}
	if len(adapter.requests) != 1 {
		t.Fatal("unexpected model calls")
	}
	req := adapter.requests[0]
	if req.ModelAlias != "fake-chat" || req.EnableTools || req.Instructions != "node" || req.Messages[0].Content[0].Text != "read data" {
		t.Fatal("release, task or tool selection drifted")
	}
	var agent ai.AgentRun
	if err := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx).First(&agent, "workflow_run_id=?", run.ID).Error; err != nil || agent.AgentVersionID != "version-exec" {
		t.Fatal("wrong release reference", err)
	}
}
