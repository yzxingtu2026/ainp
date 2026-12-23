package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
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

func checkRunAPI(t *testing.T, f *sandboxExecFixture, token, path string, want int) json.RawMessage {
	t.Helper()
	method := http.MethodPost
	if path == auth.RunPrefix+"actions" || strings.HasPrefix(path, auth.RunPrefix+"actions?") {
		method = http.MethodGet
	}
	req, err := http.NewRequest(method, f.server.URL+path, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply runnerReply
	if json.NewDecoder(resp.Body).Decode(&reply) != nil || resp.StatusCode != want || (reply.Code == 0) != (want == 200) {
		t.Fatalf("%s: HTTP %d code %d, want HTTP %d", path, resp.StatusCode, reply.Code, want)
	}
	if token != "" && strings.Contains(string(reply.Data), token) {
		t.Fatal("run credential in response")
	}
	return reply.Data
}

func checkRunDirectory(t *testing.T, f *sandboxExecFixture, token string, want ...string) {
	t.Helper()
	var items []action.RunAction
	var total int64
	for page := 1; ; page++ {
		var result pagination.Result[action.RunAction]
		raw := checkRunAPI(t, f, token, auth.RunPrefix+"actions?page="+strconv.Itoa(page)+"&page_size=100", 200)
		if json.Unmarshal(raw, &result) != nil {
			t.Fatalf("run directory decode: %s", raw)
		}
		total = result.Total
		items = append(items, result.Items...)
		if int64(len(items)) >= total || len(result.Items) == 0 {
			break
		}
	}
	if total != int64(len(want)) || !slices.Equal(action.RunProjection(items).IDs(), want) {
		t.Fatalf("run directory IDs %v, want %v", action.RunProjection(items).IDs(), want)
	}
	for _, item := range items {
		if item.ID == "system.role_list" || item.ID == "workflow.list" {
			if item.Title == "" || item.Description == "" || item.PermissionCode != item.ID || item.Risk != "low" || item.SideEffect != "read" || !strings.Contains(string(item.InputSchema), "page_size") {
				t.Fatalf("incomplete input contract for %s", item.ID)
			}
		}
	}
}

// Independent expected projection: resolve the owner's live permissions via
// the public principal provider, then project with the run-surface entry
// (#372 semantics: tenant + triggerer real-time permission boundary).
func expectedRunProjection(t *testing.T, registry *action.Registry, principals *auth.PrincipalRegistry, tenantID, userID string, authVersion uint64) []string {
	t.Helper()
	provider, ok := principals.Get(auth.PrincipalKindAccount)
	if !ok {
		t.Fatal("account principal provider missing")
	}
	principal := auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: userID}
	ctx := auth.WithContext(context.Background(), &auth.Context{TenantID: tenantID, Realm: auth.RealmTenant, Authenticated: true, Principal: principal, PrincipalID: userID})
	snapshot, err := provider.LoadAuthorization(ctx, auth.AuthorizationRequest{TenantID: tenantID, Realm: auth.RealmTenant, Principal: principal, PrincipalID: userID, AuthVersion: authVersion})
	if err != nil || snapshot == nil {
		t.Fatalf("resolve owner permissions: %v", err)
	}
	ac := &auth.Context{TenantID: tenantID, Realm: auth.RealmTenant, Authenticated: true, Principal: principal, PrincipalID: userID, Permissions: snapshot.Permissions}
	return action.ProjectRunActions(registry, ac).IDs()
}

func TestSandboxRunTokenAccess(t *testing.T) {
	for _, kind := range []string{auth.AgentRun, auth.WorkflowRun} {
		t.Run(kind, func(t *testing.T) {
			f := newSandboxExecFixture(t, func(c *config.Config) { c.SandboxRunner.LeaseTTL = 30 * time.Second })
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
				checkRunAPI(t, f, root, auth.RunPrefix+"actions", 401)
				checkRunAPI(t, f, root, auth.RunPrefix+"actions/system.role_list", 401)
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
				checkRunAPI(t, f, token, path, want)
			}
			const directory = auth.RunPrefix + "actions"
			const allowed = directory + "/system.role_list"
			const outsideGrant = directory + "/workflow.list"
			var snapshot json.RawMessage
			if err := f.fresh().Raw("SELECT action_scope FROM sandbox_jobs WHERE id=?", job.ID).Row().Scan(&snapshot); err != nil {
				t.Fatal(err)
			}
			want := expectedRunProjection(t, app.Actions, app.Principals, "tenant-a", "user-a", 1)
			if !slices.Contains(want, "system.role_list") || !slices.Contains(want, "workflow.list") || slices.Contains(want, "system.role_create") {
				t.Fatalf("owner projection boundary: %v", want)
			}
			var ids []string
			if json.Unmarshal(snapshot, &ids) != nil || !slices.Equal(ids, want) {
				t.Fatalf("dispatch audit snapshot: %v", ids)
			}
			checkRunAPI(t, f, "", directory, 401)
			checkRunDirectory(t, f, token, want...)
			check(allowed, 200)
			check(outsideGrant, 200)
			check(directory+"/system.role_create", 403)
			check("/api/v1/system/roles/list", 401)
			// Simulate a legacy snapshot and a permission change without a
			// version bump to exercise re-projection independently of JWT expiry.
			if err := f.fresh().Exec(`UPDATE sandbox_jobs SET action_scope='["system.role_list"]' WHERE id=?`, job.ID).Error; err != nil {
				t.Fatal(err)
			}
			check(outsideGrant, 200)
			if err := f.fresh().Exec("DELETE FROM role_permissions WHERE role_id='run-role' AND permission='workflow.list'").Error; err != nil {
				t.Fatal(err)
			}
			check(outsideGrant, 403)
			checkRunDirectory(t, f, token, expectedRunProjection(t, app.Actions, app.Principals, "tenant-a", "user-a", 1)...)
			if err := f.fresh().Create(&model.RolePermission{ID: uuid.NewString(), RoleID: "run-role", Permission: "workflow.list"}).Error; err != nil {
				t.Fatal(err)
			}
			checkRunDirectory(t, f, token, want...)
			check(outsideGrant, 200)
			if err := f.fresh().Exec("UPDATE sandbox_jobs SET lease_expires_at=now()-interval '1 second' WHERE id=?", job.ID).Error; err != nil {
				t.Fatal(err)
			}
			check(directory, 401)
			check(allowed, 401)
			if err := f.fresh().Exec("UPDATE sandbox_jobs SET lease_expires_at=deadline WHERE id=?", job.ID).Error; err != nil {
				t.Fatal(err)
			}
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
			check(allowed, 403)
			check(directory, 403)
			if err := f.fresh().Exec("UPDATE tenant_accounts SET auth_version=1 WHERE id='user-a'").Error; err != nil {
				t.Fatal(err)
			}
			check(allowed, 200)
			f.expect(f.post(protocol.TerminalPath, f.secret, protocol.Terminal{Lease: lease, Sequence: 3, ExitCode: 0}), "")
			check(allowed, 401)
			check(directory, 401)
			var cleared int64
			if err := f.fresh().Raw("SELECT count(*) FROM sandbox_jobs WHERE id=? AND status='completed' AND payload_cipher='' AND pending_cipher=''", job.ID).Scan(&cleared).Error; err != nil || cleared != 1 {
				t.Fatalf("terminal payload cleanup: %d %v", cleared, err)
			}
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

// Exercise the persisted trigger boundary with distinct identities and versions.
// Unattended sources write the owner's ID into triggered_by before dispatch.
func TestSandboxWorkflowTriggerIdentity(t *testing.T) {
	f := newSandboxExecFixture(t, func(c *config.Config) { c.SandboxRunner.LeaseTTL = 30 * time.Second })
	for _, row := range []any{
		&model.Role{ID: "owner-role", TenantID: "tenant-a", Code: "admin", Name: "Admin", IsBuiltin: true},
		&model.AccountRole{ID: "owner-binding", TenantID: "tenant-a", AccountID: "user-a", RoleID: "owner-role"},
		&model.TenantAccount{ID: "user-b", TenantID: "tenant-a", Username: "manual-trigger", AuthVersion: 7},
		&model.Role{ID: "manual-role", TenantID: "tenant-a", Code: "manual-role", Name: "Manual"},
		&model.AccountRole{ID: "manual-binding", TenantID: "tenant-a", AccountID: "user-b", RoleID: "manual-role"},
	} {
		if err := f.fresh().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, permission := range []string{"workflow.run", "workflow.script_execute", "system.role_list"} {
		if err := f.fresh().Create(&model.RolePermission{ID: uuid.NewString(), RoleID: "manual-role", Permission: permission}).Error; err != nil {
			t.Fatal(err)
		}
	}
	w := publishSandboxWorkflow(t, f, "start", "trigger.manual")
	app := f.platform.App
	for _, tc := range []struct {
		source, user string
		version      uint64
	}{
		{"manual", "user-b", 7},
		{"schedule", "user-a", 1},
	} {
		t.Run(tc.source, func(t *testing.T) {
			run := studio.WorkflowRun{ID: uuid.NewString(), TenantID: "tenant-a", WorkflowID: w.ID, VersionID: w.Version.ID, TriggeredBy: tc.user, AuthVersion: tc.version, OwnerAuthVersion: 1, Audience: auth.TenantAudience, ClientSurface: auth.TenantConsoleSurface, TriggerSource: tc.source, Depth: 1, RunSnapshot: studio.RunSnapshot{Status: studio.Running, StartedAt: time.Now()}}
			node := studio.WorkflowNodeRun{ID: uuid.NewString(), TenantID: run.TenantID, RunID: run.ID, NodeID: "start", RunSnapshot: run.RunSnapshot}
			principal := auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: tc.user}
			ac := &auth.Context{Authenticated: true, TenantID: run.TenantID, Realm: auth.RealmTenant, Principal: principal, PrincipalID: tc.user, AuthVersion: tc.version, WorkflowRunID: run.ID, WorkflowNodeRunID: node.ID}
			ctx := auth.WithContext(context.Background(), ac)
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
			owner, err := app.WorkflowSandboxEvents.ValidateJob(ctx, run.ID, "")
			want := expectedRunProjection(t, app.Actions, app.Principals, "tenant-a", tc.user, tc.version)
			if !slices.Contains(want, "system.role_list") || slices.Contains(want, "workflow.list") != (tc.source == "schedule") {
				t.Fatalf("trigger projection boundary: %v", want)
			}
			if err != nil || owner.Principal != principal || owner.UserID != tc.user || owner.AuthVersion != tc.version || !slices.Equal(owner.ActionIDs, want) {
				t.Fatalf("incorrect trigger projection %v: %v", owner.ActionIDs, err)
			}
			root, err := app.Tokens.IssueRun(run.TenantID, run.ID, auth.RunBinding{Type: auth.WorkflowRun, Owner: owner.Principal}, owner.AuthVersion, time.Now().Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			ctx = auth.WithWorkflowCredential(ctx, root)
			submit := protocol.Submit{RunnerID: f.node.RunnerID, WorkflowRunID: run.ID, NodeRunID: node.ID, Command: "printf test", Timeout: time.Minute}
			if tc.source == "manual" {
				for _, perm := range []string{"workflow.script_execute", "system.role_list"} {
					if err := f.fresh().Exec("DELETE FROM role_permissions WHERE role_id='manual-role' AND permission=?", perm).Error; err != nil {
						t.Fatal(err)
					}
					if _, err := app.SandboxJobs.Create(ctx, submit); err == nil {
						t.Fatalf("dispatch without %s", perm)
					}
					if err := f.fresh().Create(&model.RolePermission{ID: uuid.NewString(), RoleID: "manual-role", Permission: perm}).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			job, err := app.SandboxJobs.Create(ctx, submit)
			if err != nil {
				t.Fatal(err)
			}
			req := protocol.Claim{Heartbeat: f.hb, JobID: job.ID}
			reply := f.post(protocol.ClaimPath, f.secret, req)
			var claim protocol.ClaimedJob
			if reply.Code != 0 || json.Unmarshal(reply.Data, &claim) != nil || claim.UserID != tc.user {
				t.Fatal("job workspace identity mismatch")
			}
			token := claim.Env["AINP_TOKEN"]
			claims, err := app.Tokens.ParseFor(token, auth.RunAudience)
			if err != nil || claims.Run.Owner != principal || claims.AuthVersion != tc.version || claims.Run.JobID != job.ID || claims.Run.StepID != node.ID {
				t.Fatal("job binding mismatch")
			}
			checkRunDirectory(t, f, token, want...)
			checkRunAPI(t, f, token, auth.RunPrefix+"actions/system.role_list", 200)
			if tc.source == "manual" {
				checkRunAPI(t, f, token, auth.RunPrefix+"actions/workflow.list", 403)
				if err := f.fresh().Exec("UPDATE tenant_accounts SET auth_version=2 WHERE id='user-a'").Error; err != nil {
					t.Fatal(err)
				}
				checkRunAPI(t, f, token, auth.RunPrefix+"actions", 401)
				if err := f.fresh().Exec("UPDATE tenant_accounts SET auth_version=1 WHERE id='user-a'").Error; err != nil {
					t.Fatal(err)
				}
			} else {
				checkRunAPI(t, f, token, auth.RunPrefix+"actions/workflow.list", 200)
			}
			f.expect(f.post(protocol.TerminalPath, f.secret, protocol.Terminal{Lease: protocol.Lease{Claim: req, LeaseID: claim.LeaseID}, Sequence: 1}), "")
			checkRunAPI(t, f, token, auth.RunPrefix+"actions", 401)
			for _, id := range []string{"operations.run_token_issued", "system.role_list", "operations.run_token_invalidated"} {
				var count int64
				if err := f.fresh().Raw("SELECT count(*) FROM audit_logs WHERE tenant_id=? AND workflow_run_id=? AND actor_id=? AND action_id=? AND result='success' AND on_behalf_of=?", run.TenantID, run.ID, run.ID, id, tc.user).Scan(&count).Error; err != nil || count != 1 {
					t.Fatalf("trigger audit for %s: count=%d err=%v", id, count, err)
				}
			}
		})
	}
}

func TestSandboxJobRetentionMigrationRoundTrip(t *testing.T) {
	f := newSandboxExecFixture(t)
	up, err := migrations.Find(116)
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../migrations/down/0116_sandbox_job_retention.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{up.SQL, string(down), up.SQL, up.SQL} {
		if err := f.platform.DB.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"command_full", "stdout_full", "stderr_full"} {
		if !f.platform.DB.Migrator().HasColumn("sandbox_jobs", name) {
			t.Fatalf("missing %s", name)
		}
	}
}
