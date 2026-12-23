package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestRunTokenAudienceAndTTL(t *testing.T) {
	tokens, err := auth.NewTokenService("test-signing-key", "test", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	b := auth.RunBinding{Type: auth.AgentRun, StepID: "invocation", JobID: "job", Owner: auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "owner"}}
	deadline := time.Now().Truncate(time.Second).Add(2 * time.Second)
	token, err := tokens.IssueRun("tenant", "run", b, 7, deadline)
	if err != nil {
		t.Fatal(err)
	}
	c, err := tokens.ParseFor(token, auth.RunAudience)
	if err != nil || c.Subject != "run" || *c.Run != b || c.SessionID != "" || c.AuthVersion != 7 || !c.ExpiresAt.Equal(deadline) {
		t.Fatal("run identity or deadline mismatch")
	}
	if _, err := tokens.Parse(token); err == nil {
		t.Fatal("console accepted run audience")
	}
	time.Sleep(time.Until(deadline))
	if _, err := tokens.ParseFor(token, auth.RunAudience); err == nil {
		t.Fatal("expired run JWT accepted")
	}
}

func seedRunOwner(t *testing.T, f *sandboxExecFixture) {
	t.Helper()
	for _, row := range []any{

		&model.Role{ID: "run-role", TenantID: "tenant-a", Code: "run-role", Name: "Run owner"},
		&model.AccountRole{ID: "run-binding", TenantID: "tenant-a", AccountID: "user-a", RoleID: "run-role"},
	} {
		if err := f.fresh().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, perm := range []string{"system.role_list", "workflow.list", "workflow.run", "workflow.script_execute"} {
		if err := f.fresh().Create(&model.RolePermission{ID: uuid.NewString(), RoleID: "run-role", Permission: perm}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestSandboxRunTokenAccess(t *testing.T) {
	for _, kind := range []string{auth.AgentRun, auth.WorkflowRun} {
		t.Run(kind, func(t *testing.T) {
			f := newSandboxExecFixture(t)
			seedRunOwner(t, f)
			app := f.platform.App
			ctx := f.ownerCtx
			actor := *auth.MustFromContext(ctx)
			actor.Permissions = []string{"system.role_list", "workflow.run", "workflow.script_execute"}
			ctx = auth.WithContext(ctx, &actor)
			runID, step := f.runID, uuid.NewString()
			submit := protocol.Submit{RunnerID: f.node.RunnerID, Command: "printf test", Timeout: time.Minute}
			table := "ai_agent_runs"
			if kind == auth.AgentRun {
				actor.AgentRunID = runID
				inv := tooling.ToolInvocation{ID: step, TenantID: "tenant-a", PrincipalID: "user-a", ScopeID: f.scopeID, AgentRunID: &runID, ToolCallID: step, ToolID: "builtin:sandbox_exec", Source: "builtin", Risk: "medium", SideEffect: "external", Status: tooling.ToolInvocationRunning, StartedAt: time.Now(), ResultJSON: json.RawMessage(`{}`)}
				if err := f.fresh().Create(&inv).Error; err != nil {
					t.Fatal(err)
				}
				if err := f.fresh().Exec(`UPDATE ai_tool_scopes SET loaded_tools_json='["action:system.role_list"]',allowed_sources_json='["action"]',allowed_capabilities_json='["system"]' WHERE id=?`, f.scopeID).Error; err != nil {
					t.Fatal(err)
				}
				submit.RunID, submit.InvocationID = runID, step
			} else {
				table = "workflow_runs"
				runID = uuid.NewString()
				w := publishSandboxWorkflow(t, f, "start", "trigger.manual")
				run := studio.WorkflowRun{ID: runID, TenantID: "tenant-a", WorkflowID: w.ID, VersionID: w.Version.ID, TriggeredBy: "user-a", AuthVersion: 1, OwnerAuthVersion: 1, Audience: auth.TenantAudience, ClientSurface: auth.TenantConsoleSurface, TriggerSource: "action_event", Depth: 1, RunSnapshot: studio.RunSnapshot{Status: studio.Running, StartedAt: time.Now()}}
				node := studio.WorkflowNodeRun{ID: step, TenantID: "tenant-a", RunID: runID, NodeID: "start", RunSnapshot: run.RunSnapshot}
				tdb, err := tenant.TenantDB(ctx, f.platform.DB)
				if err != nil {
					t.Fatal(err)
				}
				runs, err := tenant.NewTenantRepository[studio.WorkflowRun](tdb)
				if err != nil {
					t.Fatal(err)
				}
				if err := runs.Create(&run); err != nil {
					t.Fatal(err)
				}
				nodes, err := tenant.NewTenantRepository[studio.WorkflowNodeRun](tdb)
				if err != nil {
					t.Fatal(err)
				}
				if err := nodes.Create(&node); err != nil {
					t.Fatal(err)
				}
				root, err := app.Tokens.IssueRun("tenant-a", runID, auth.RunBinding{Type: kind, Owner: actor.Principal}, 1, time.Now().Add(time.Minute))
				if err != nil {
					t.Fatal(err)
				}
				ctx = auth.WithWorkflowCredential(ctx, root)
				actor.WorkflowRunID, actor.WorkflowNodeRunID = runID, step
				submit.WorkflowRunID, submit.NodeRunID = runID, step
			}
			job, err := app.SandboxJobs.Create(ctx, submit)
			if err != nil || job.OwnerType != kind {
				t.Fatalf("dispatch: %v", err)
			}
			replay, err := app.SandboxJobs.Create(ctx, submit)
			if err != nil || replay.ID != job.ID || replay.RunnerID != job.RunnerID {
				t.Fatalf("same %s step did not reuse the job: %v", kind, err)
			}
			r := f.post(protocol.ClaimPath, f.secret, protocol.Claim{Heartbeat: f.hb, JobID: job.ID})
			var claim protocol.ClaimedJob
			if r.Code != 0 || json.Unmarshal(r.Data, &claim) != nil || claim.Env["AINP_TOKEN"] == "" {
				t.Fatal("missing credential in claimed payload")
			}
			if err := f.fresh().Exec("UPDATE sandbox_jobs SET lease_expires_at=deadline WHERE id=?", job.ID).Error; err != nil {
				t.Fatal(err)
			}
			token := claim.Env["AINP_TOKEN"]
			check := func(path string, want int) {
				t.Helper()
				req, err := http.NewRequest(http.MethodPost, f.server.URL+path, strings.NewReader("{}"))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+token)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				if resp.StatusCode != want {
					t.Fatalf("%s: HTTP %d, want %d", path, resp.StatusCode, want)
				}
			}
			const allowed = auth.RunPrefix + "actions/system.role_list"
			check(allowed, 200)
			check(auth.RunPrefix+"actions/workflow.list", 403)
			check(auth.RunPrefix+"actions/system.role_create", 403)
			check("/api/v1/system/roles/list", 401)
			lease := protocol.Lease{Claim: protocol.Claim{Heartbeat: f.hb, JobID: job.ID}, LeaseID: claim.LeaseID}
			for i, data := range []string{token[:20], token[20:]} {
				f.expect(f.post(protocol.StreamPath, f.secret, protocol.Chunk{Lease: lease, Sequence: int64(i + 1), Stream: "stdout", Data: data}), "")
			}
			got, err := app.SandboxJobs.GetJob(ctx, job.ID)
			if err != nil || got.Stdout != "[REDACTED]" {
				t.Fatal("split token not redacted")
			}
			for _, table := range []string{"audit_logs", "sandbox_jobs", "sandbox_job_events", "workflow_versions", "workflow_node_runs", "workflow_runs"} {
				var leaks int64
				if err := f.fresh().Raw("SELECT count(*) FROM "+table+" t WHERE strpos(row_to_json(t)::text,?)>0", token).Scan(&leaks).Error; err != nil || leaks != 0 {
					t.Fatalf("plaintext in %s or query failed: %v", table, err)
				}
			}
			if err := f.fresh().Exec("UPDATE "+table+" SET status='failed' WHERE id=?", runID).Error; err != nil {
				t.Fatal(err)
			}
			check(allowed, 401)
			if err := f.fresh().Exec("UPDATE "+table+" SET status='running' WHERE id=?", runID).Error; err != nil {
				t.Fatal(err)
			}
			if err := f.fresh().Exec("UPDATE tenant_accounts SET auth_version=auth_version+1 WHERE id='user-a'").Error; err != nil {
				t.Fatal(err)
			}
			check(allowed, 401)
		})
	}
}

func publishSandboxWorkflow(t *testing.T, f *sandboxExecFixture, nodeID, nodeType string) studio.Detail {
	t.Helper()
	code := "run-test"
	nodes := []map[string]any{{"id": "start", "type": "trigger.manual", "config": map[string]any{}, "position": map[string]int{"x": 0, "y": 0}}}
	edges := []map[string]string{}
	if nodeID != "start" {
		nodes = append(nodes, map[string]any{"id": nodeID, "type": nodeType, "config": map[string]any{}, "position": map[string]int{"x": 1, "y": 0}})
		edges = append(edges, map[string]string{"source": "start", "target": nodeID})
	}
	graph := map[string]any{"schema_version": 1, "nodes": nodes, "edges": edges, "sandbox": map[string]any{"nodes": []string{nodeID}, "actions": []string{"system.role_list"}}}
	admin := "dev:tenant-a:user-a:*"
	r := f.post("/api/v1/workflows/create", admin, map[string]any{"code": code, "name": code, "enabled": true, "graph_json": graph})
	var w studio.Detail
	if r.Code != 0 || json.Unmarshal(r.Data, &w) != nil {
		t.Fatalf("workflow create: %s", r.Key)
	}
	f.expect(f.post("/api/v1/workflows/publish", admin, map[string]any{"code": code, "revision": 1}), "")
	return w
}

func TestSandboxRunMigrationRoundTrip(t *testing.T) {
	f := newSandboxExecFixture(t)
	up, err := migrations.Find(95)
	if err != nil {
		t.Fatal(err)
	}
	iterationUp, err := migrations.Find(99)
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../migrations/down/0095_run_sandbox.sql")
	if err != nil {
		t.Fatal(err)
	}
	iterationDown, err := os.ReadFile("../migrations/down/0099_workflow_iteration.sql")
	if err != nil {
		t.Fatal(err)
	}
	// 0099's parent-run foreign key and 0102's converged agent-run foreign key
	// depend on the 0095 binding index, so roll back the newer schemas before
	// exercising 0095's down script.
	dropAgentRunBinding := "ALTER TABLE ai_agent_runs DROP CONSTRAINT IF EXISTS fk_ai_agent_run_workflow_node"
	for _, stmt := range []string{up.SQL, up.SQL, string(iterationDown), dropAgentRunBinding, string(down), string(down), up.SQL, iterationUp.SQL} {
		if err := f.platform.DB.WithContext(context.Background()).Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
}
