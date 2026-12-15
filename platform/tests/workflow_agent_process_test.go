package tests

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/status"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	agentpkg "github.com/yzxingtu2026/ainp/platform/modules/ai/agent"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func grantWorkflowChat(t *testing.T, f *sandboxExecFixture) {
	t.Helper()
	for _, perm := range []string{aimodelruntime.AliasPermission, "workflow.update"} {
		if err := f.fresh().Create(&model.RolePermission{ID: uuid.NewString(), RoleID: "run-role", Permission: perm}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

const workflowManualText = "PRIVATE product instructions from the uploaded manual"

func seedWorkflowManual(t *testing.T, f *sandboxExecFixture) workflow.MediaRef {
	t.Helper()
	key, err := storage.BuildKey(storage.KeyParts{TenantID: "tenant-a", Namespace: "attachments"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.platform.App.Storage.Put(f.ownerCtx, storage.PutRequest{Key: key, Body: strings.NewReader(workflowManualText), ContentType: "text/plain", Size: int64(len(workflowManualText))})
	if err != nil {
		t.Fatal(err)
	}
	row := model.Attachment{ID: uuid.NewString(), TenantID: "tenant-a", Provider: info.Provider, ObjectKey: key, OriginalName: "manual.txt", ContentType: "text/plain", Size: info.Size, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(workflowManualText))), Status: status.AttachmentReady, UploaderID: "user-a", UploaderKind: string(auth.PrincipalKindAccount)}
	if err := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx).Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	return workflow.MediaRef{AttachmentID: row.ID, Revision: row.SHA256, MediaType: "file", MIME: row.ContentType}
}

// Only the isolated schema name, storage root and run IDs cross the process boundary. The
// worker reloads the actual graph snapshot, roles, session and model catalog.
func TestWorkflowAgentCustomAcrossProcesses(t *testing.T) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	grantWorkflowChat(t, f)
	seedWorkflowChatCapabilities(t, f, false, true)
	photo := func(name string) workflow.MediaRef {
		id, revision, err := f.platform.App.CreateGeneratedImage(f.ownerCtx, uuid.NewString(), name, "image/png", productFile(t, name))
		if err != nil {
			t.Fatal(err)
		}
		return workflow.MediaRef{AttachmentID: id, Revision: revision, MediaType: "image", MIME: "image/png"}
	}
	refs := []workflow.MediaRef{photo("product.png"), seedWorkflowManual(t, f), photo("detail.png")}
	const admin = "dev:tenant-a:user-a:*"
	const code = "custom-agent"
	cfg := map[string]any{"mode": "custom", "system_prompt": "fixed\n\nnode", "temperature": 0, "max_output_tokens": 321, "mapping": map[string]any{"model_alias": "$input/alias"}, "arguments": map[string]any{"message": "task:\n${$input/request}"}}
	storyboard, _ := storyboardAgent(t)
	cfg["arguments"].(map[string]any)["references"] = refs
	cfg["output_mode"] = workflow.AgentStructured
	cfg["output_schema"] = storyboard.Nodes[1].Config["output_schema"]
	graph := workflowModelGraph("agent", cfg)
	f.expect(f.post("/api/v1/workflows/create", admin, map[string]any{"code": code, "name": code, "enabled": true, "graph_json": graph}), "")
	var ids []string
	for _, verb := range []string{"draft_run", "node_debug", "run"} {
		body := map[string]any{"code": code, "input": map[string]string{"alias": "fake-chat", "request": verb}}
		if verb == "run" {
			f.expect(f.post("/api/v1/workflows/publish", admin, map[string]any{"code": code, "revision": 1}), "")
		} else {
			body["revision"] = 1
		}
		if verb == "node_debug" {
			body["node_id"] = "generate"
		}
		reply := f.post("/api/v1/workflows/"+verb, token, body)
		f.expect(reply, "")
		var run studio.WorkflowRun
		if json.Unmarshal(reply.Data, &run) != nil || run.ID == "" {
			t.Fatal("missing workflow run")
		}
		ids = append(ids, run.ID)
	}
	cfg["system_prompt"] = "new draft"
	cfg["output_mode"] = workflow.AgentText
	delete(cfg, "output_schema")
	f.expect(f.post("/api/v1/workflows/update", admin, map[string]any{"code": code, "revision": 2, "graph_json": graph}), "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	worker := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkflowAgentCustomWorkerProcess$")
	worker.Env = append(os.Environ(), "WORKFLOW_AGENT_SCHEMA="+f.schema, "WORKFLOW_AGENT_ROOT="+f.platform.App.Config.Storage.Local.RootDir, "WORKFLOW_AGENT_RUNS="+strings.Join(ids, ","))
	worker.Stdout, worker.Stderr = os.Stdout, os.Stderr
	if err := worker.Run(); err != nil {
		t.Fatal("isolated workflow worker", err)
	}
	db := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx)
	var count int64
	if err := db.Model(&agentpkg.Agent{}).Where("id<>? AND source<>?", "agent-exec", "builtin").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("custom node created an agent", err)
	}
	for _, id := range ids {
		var runs []ai.AgentRun
		if err := db.Where("workflow_run_id=? AND agent_version_id IS NULL", id).Find(&runs).Error; err != nil || len(runs) != 1 || runs[0].Status != "completed" || runs[0].ModelAliasOverride != "fake-chat" {
			t.Fatal("invalid custom run", err)
		}
		if err := db.Model(&audit.Record{}).Where("workflow_run_id=? AND agent_run_id=?", id, runs[0].ID).Count(&count).Error; err != nil || count == 0 {
			t.Fatal("missing start audit", err)
		}
		if err := db.Model(&tooling.ToolScope{}).Where("agent_run_id=?", runs[0].ID).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("disabled tools created a scope", err)
		}
		var row studio.WorkflowNodeRun
		if err := db.First(&row, "id=?", *runs[0].WorkflowNodeRunID).Error; err != nil || row.Status != studio.Succeeded || !strings.Contains(string(row.OutputJSON), runs[0].ID) {
			t.Fatal("missing result", err)
		}
		if strings.Contains(string(row.InputJSON)+string(row.OutputJSON), workflowManualText) || workflow.CheckMediaSnapshot(row.InputJSON) != nil {
			t.Fatal("unsafe material history")
		}
		var output workflow.AgentOutput
		var result struct{ Scenes []struct{ Duration int } }
		if json.Unmarshal(row.OutputJSON, &output) != nil || output.Text != directorScenes || json.Unmarshal(output.Structured, &result) != nil || len(result.Scenes) != 3 || result.Scenes[1].Duration != 5 {
			t.Fatal("missing structured result in published, draft or debug snapshot")
		}
	}
}

func TestWorkflowAgentCustomWorkerProcess(t *testing.T) {
	schema := os.Getenv("WORKFLOW_AGENT_SCHEMA")
	if schema == "" {
		t.Skip("isolated worker helper")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+schema, os.Getenv("WORKFLOW_AGENT_ROOT"))
	enabled, disabled := true, false
	cfg.Database.AutoMigrate = &disabled
	cfg.Redis.Addr = os.Getenv("AINP_TEST_REDIS_ADDR")
	cfg.Jobs.Enabled = &enabled
	cfg.Outbox.Enabled = &enabled
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a", Realm: auth.RealmTenant, Client: "job", RequestID: uuid.NewString()})
	p, err := host.OpenInstalled(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	adapter := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{execFinalEvents(directorScenes)}}
	p.App.WorkflowAgent.(*ai.AgentRuntimeService).SetModelRuntime(migratedRuntimeModelFactory{source: adapter})
	handler, ok := p.App.Jobs.Registry.Handler(studio.RunJobType)
	def, registered := p.App.Jobs.Registry.Definition(studio.RunJobType)
	if !ok || !registered || def.Timeout != time.Hour {
		t.Fatal("workflow job protection missing")
	}
	for i, id := range strings.Split(os.Getenv("WORKFLOW_AGENT_RUNS"), ",") {
		payload, _ := json.Marshal(studio.RunRequest{RunID: id})
		env := job.Envelope{ID: uuid.NewString(), TenantID: "tenant-a", ActorID: "user-a", Attempt: 1}
		for range 2 {
			if err := handler.Handle(ctx, env, payload, nil); err != nil {
				t.Fatal("worker failed", err)
			}
		}
		if adapter.calls != i+1 {
			t.Fatal("duplicate model calls")
		}
		req := adapter.requests[i]
		parts := req.Messages[0].Content
		if len(parts) != 4 || parts[1].ResolvedImage == nil || parts[3].ResolvedImage == nil || parts[2].DerivedSource == nil || !parts[2].DerivedSource.Untrusted || !strings.Contains(parts[2].Text, workflowManualText) {
			t.Fatal("worker did not assemble ordered attachments")
		}
		for pos, name := range map[int]string{1: "product.png", 3: "detail.png"} {
			if parts[pos].AttachmentRevision != fmt.Sprintf("%x", sha256.Sum256(productFile(t, name))) {
				t.Fatal("wrong worker image revision")
			}
		}
		if req.ModelAlias != "fake-chat" || !strings.HasPrefix(req.Instructions, "fixed\n\nnode\n\n") || req.StructuredOutput == nil || !strings.Contains(string(req.StructuredOutput.Schema), "scenes") || req.Temperature == nil || *req.Temperature != 0 || req.MaxOutputTokens == nil || *req.MaxOutputTokens != 321 || req.EnableTools || req.ToolScopeID != "" || req.Messages[0].Content[0].Text != "task:\n"+[]string{"draft_run", "node_debug", "run"}[i] {
			t.Fatal("model request did not match frozen node")
		}
	}
}

func TestWorkflowAgentCustomActionScope(t *testing.T) {
	for _, target := range []string{"system.role_list", "workflow.list"} {
		t.Run(target, func(t *testing.T) {
			f := workflowModelFixture(t)
			token := workflowOwnerToken(t, f)
			grantWorkflowChat(t, f)
			seedWorkflowChat(t, f, true)
			const selected = "action:system.role_list"
			catalog := f.post("/api/v1/workflows/node_catalog", "dev:tenant-a:user-a:*", struct{}{})
			f.expect(catalog, "")
			var view studio.Catalog
			if json.Unmarshal(catalog.Data, &view) != nil || !slices.ContainsFunc(view.Agent.Tools, func(d workflow.AgentTool) bool { return d.Key == selected }) || slices.ContainsFunc(view.Agent.Tools, func(d workflow.AgentTool) bool { return d.Key == "action:system.role_create" }) {
				t.Fatal("workflow action catalog")
			}
			events := execToolCallEvents("test-call", fmt.Sprintf(`{"tool_id":"action:%s","arguments":{}}`, target))
			events[1].Item.ToolName = tooling.ModelToolName(tooling.ActionCallToolID)
			adapter := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{events, execFinalEvents("verified")}}
			f.platform.App.WorkflowAgent.(*ai.AgentRuntimeService).SetModelRuntime(migratedRuntimeModelFactory{source: adapter})
			run, node, err := executeModelWorkflow(t, f, token, "agent", map[string]any{"mode": "custom", "arguments": map[string]string{"model_alias": "fake-chat", "message": "lookup"}, "tools": []string{selected}}, "")
			allowed := target == "system.role_list"
			if (err == nil) != allowed || (node.Status == studio.Succeeded) != allowed {
				t.Fatal("action scope", node.Status, err)
			}
			db := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx)
			var record ai.AgentRun
			if err := db.First(&record, "workflow_run_id=?", run.ID).Error; err != nil {
				t.Fatal(err)
			}
			var count int64
			if err := db.Model(&tooling.ToolInvocation{}).Where("agent_run_id=?", record.ID).Count(&count).Error; err != nil || allowed && count != 1 || !allowed && count != 0 {
				t.Fatal("unexpected tool invocation", count, err)
			}
		})
	}
}

func TestWorkflowAgentRejectsInvalidOutputBeforeCommit(t *testing.T) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	grantWorkflowChat(t, f)
	seedWorkflowChat(t, f, false)
	graph, _ := storyboardAgent(t)
	bad := strings.Replace(directorScenes, `"duration": 5`, `"duration": "5"`, 1)
	adapter := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{execFinalEvents(bad), execFinalEvents(directorScenes)}}
	f.platform.App.WorkflowAgent.(*ai.AgentRuntimeService).SetModelRuntime(migratedRuntimeModelFactory{source: adapter})
	run, node, err := executeModelWorkflow(t, f, token, "agent", graph.Nodes[1].Config, "")
	if err == nil || node.Status != studio.Failed || !strings.Contains(node.Error, "scenes[1].duration") || adapter.calls != 1 || strings.Contains(string(node.OutputJSON), "structured") {
		t.Fatal("invalid output retried or checkpointed", node.Status, node.Error, adapter.calls)
	}
	var agent ai.AgentRun
	if err := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx).First(&agent, "workflow_run_id=?", run.ID).Error; err != nil || agent.Status != "failed" {
		t.Fatal("invalid output must fail agent", err)
	}
}
