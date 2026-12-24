package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/httpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/state"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/operations/runners"
)

type runnerReply struct {
	Code int             `json:"code"`
	Key  string          `json:"message_key"`
	Data json.RawMessage `json:"data"`
}

func TestSandboxRunnerGovernance(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("PostgreSQL fixture required")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "runner_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err = root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec("DROP SCHEMA " + schema + " CASCADE"); sql, _ := root.DB(); sql.Close() })
	dir := t.TempDir()
	scoped := dsn + " search_path=" + schema
	cfg := hostTestConfig(scoped, dir)
	cfg.SandboxRunner.HeartbeatTTL = time.Second
	platform, err := host.OpenInstalled(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if migration, err := migrations.Find(117); err != nil {
		t.Fatal(err)
	} else if err := platform.DB.Exec(migration.SQL).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { platform.App.Outbox = nil; platform.Close() })
	for _, id := range []string{"tenant-a", "tenant-b"} {
		if err := platform.DB.Create(&tenant.Tenant{ID: id, Name: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	a := platform.App
	router := httpserver.New(httpserver.Options{Mode: "test", Installed: &a.Installed, DevTokenEnabled: true, Tokens: a.Tokens, Authorization: a.Authorization, ClientSurfaces: a.ClientSurfaces, Actions: a.Actions, Menus: a.Menus, OnHTTP: a.OnHTTP})
	server := httptest.NewServer(router)
	defer server.Close()
	post := func(path, credential string, body any) runnerReply {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("POST", server.URL+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "test-"+uuid.NewString())
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var reply runnerReply
		if err = json.NewDecoder(resp.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	const base = "/api/v1/operations/runners/"
	const admin = "dev:tenant-a:operator:*"
	const other = "dev:tenant-b:operator:*"
	expect := func(r runnerReply, key string) {
		t.Helper()
		if (key == "" && r.Code != 0) || (key != "" && r.Key != key) {
			t.Fatalf("code=%d key=%q want %q", r.Code, r.Key, key)
		}
	}
	field := func(r runnerReply, key string) string {
		t.Helper()
		expect(r, "")
		var m map[string]any
		if json.Unmarshal(r.Data, &m) != nil {
			t.Fatal("invalid response")
		}
		v, _ := m[key].(string)
		if v == "" {
			t.Fatalf("missing %s", key)
		}
		return v
	}
	mint := func(admin string) (string, string) {
		t.Helper()
		id := field(post(base+"tokens/create", admin, map[string]string{"name": "node"}), "id")
		body := map[string]string{"id": id}
		if post(base+"tokens/issue", "dev:tenant-a:another:*", body).Code == 0 {
			t.Fatal("another creator collected a secret")
		}
		secret := field(post(base+"tokens/issue", admin, body), "token")
		if post(base+"tokens/issue", admin, body).Code == 0 {
			t.Fatal("replayed secret")
		}
		if r := post(base+"tokens/list", admin, map[string]any{}); r.Code != 0 || bytes.Contains(r.Data, []byte(secret)) || bytes.Contains(r.Data, []byte("token_hash")) {
			t.Fatal("token list violated disclosure contract")
		}
		return id, secret
	}
	tokenID, secret := mint(admin)
	_, foreign := mint(other)
	h := protocol.Handshake{ProtocolVersion: protocol.ProtocolVersion, TenantID: "tenant-a"}
	declare := protocol.Declare{Handshake: h, Name: "alpha", Capacity: 2, Labels: []string{"cpu"}}
	expect(post(protocol.DeclarePath, "invalid", declare), protocol.InvalidToken)
	expect(post(protocol.DeclarePath, foreign, declare), protocol.TenantMismatch)
	declare.ProtocolVersion++
	expect(post(protocol.DeclarePath, secret, declare), protocol.VersionMismatch)
	declare.ProtocolVersion--
	node := field(post(protocol.DeclarePath, secret, declare), "runner_id")
	if field(post(protocol.DeclarePath, secret, declare), "runner_id") != node {
		t.Fatal("declare was not idempotent")
	}
	declare.Labels = []string{"cuda12.4.1", "playwright"}
	if field(post(protocol.DeclarePath, secret, declare), "runner_id") != node {
		t.Fatal("label refresh changed node identity")
	}
	page := post(base+"list", admin, map[string]int{"page": 1, "page_size": 10})
	expect(page, "")
	var listed struct {
		Items []struct {
			Labels []string `json:"labels"`
		} `json:"items"`
	}
	if json.Unmarshal(page.Data, &listed) != nil || len(listed.Items) != 1 || !slices.Equal(listed.Items[0].Labels, declare.Labels) {
		t.Fatal("management list did not refresh declared labels")
	}
	hb := protocol.Heartbeat{Handshake: h, RunnerID: node}
	expect(post(protocol.HeartbeatPath, secret, hb), "")
	expect(post(protocol.HeartbeatPath, foreign, hb), protocol.TenantMismatch)
	hb.TenantID = "tenant-b"
	expect(post(protocol.HeartbeatPath, foreign, hb), protocol.NodeUnavailable)
	hb.TenantID = "tenant-a"
	hb.ProtocolVersion++
	expect(post(protocol.HeartbeatPath, secret, hb), protocol.VersionMismatch)
	hb.ProtocolVersion--
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a"})
	online := func(want int) {
		t.Helper()
		rows, err := a.RunnerDirectory.OnlineRunners(ctx, "tenant-a")
		if err != nil || len(rows) != want {
			t.Fatalf("online nodes=%d want=%d err=%v", len(rows), want, err)
		}
	}
	online(1)
	detail := func() runners.NodeDetail {
		t.Helper()
		reply := post(base+"get", "dev:tenant-a:ops:operations.runner_list", map[string]string{"id": node})
		expect(reply, "")
		var got runners.NodeDetail
		if json.Unmarshal(reply.Data, &got) != nil || got.ID != node || got.Name != declare.Name ||
			got.Capacity != declare.Capacity || !slices.Equal(got.Labels, declare.Labels) ||
			got.CurrentProtocolVersion != protocol.ProtocolVersion || got.Credential.Prefix != secret[:11] {
			t.Fatal("incorrect runner detail or credential prefix")
		}
		var wire struct {
			Credential map[string]any `json:"credential"`
		}
		if json.Unmarshal(reply.Data, &wire) != nil || len(wire.Credential) != 2 ||
			bytes.Contains(reply.Data, []byte(secret)) || bytes.Contains(reply.Data, []byte(tokenID)) ||
			bytes.Contains(reply.Data, []byte("token_hash")) || bytes.Contains(reply.Data, []byte("command_full")) {
			t.Fatal("runner detail violated disclosure contract")
		}
		return got
	}
	if got := detail(); got.Status != protocol.Online || got.Credential.RevokedAt != nil || got.Stats != (runners.JobStats{}) {
		t.Fatal("newly registered runner must be online with empty statistics")
	}
	if r := post(base+"get", other, map[string]string{"id": node}); r.Code != errs.CodeNotFound {
		t.Fatalf("cross-tenant runner detail code=%d", r.Code)
	}
	if r := post(base+"get", "dev:tenant-a:ops:operations.runner_job_list", map[string]string{"id": node}); r.Code != errs.CodeForbidden {
		t.Fatalf("runner detail without list grant code=%d", r.Code)
	}
	if _, err := a.RunnerDirectory.OnlineRunners(ctx, "tenant-b"); err == nil {
		t.Fatal("cross-tenant directory access")
	}
	if post(base+"tokens/revoke", other, map[string]string{"id": tokenID}).Code == 0 {
		t.Fatal("cross-tenant revoke")
	}
	if post(base+"tokens/list", "dev:tenant-a:ops:operations.runner_list", map[string]any{}).Code == 0 {
		t.Fatal("operations read allowed credential access")
	}
	if err := platform.DB.Exec("UPDATE sandbox_runners SET last_heartbeat_at=now()-interval '5 minutes' WHERE id=?", node).Error; err != nil {
		t.Fatal(err)
	}
	online(0)
	if got := detail(); got.Status != protocol.Offline || got.RevokedAt != nil {
		t.Fatal("expired heartbeat must be offline before the worker sweep")
	}
	t.Run("separate_ai_worker", func(t *testing.T) {
		addr := os.Getenv("AINP_TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("Redis fixture required")
		}
		enabled := true
		stateFile := filepath.Join(dir, "state.yaml")
		if err := state.Save(stateFile, &state.State{Installed: true, Redis: state.Redis{Addr: addr}, Jobs: state.Jobs{Enabled: &enabled}}); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestSandboxRunnerWorkerProcess$")
		cmd.Env = append(os.Environ(), "RUNNER_TEST_STATE="+stateFile, "RUNNER_TEST_SCHEMA="+schema)
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			input.Close()
			timeout := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
			defer timeout.Stop()
			if err := cmd.Wait(); err != nil {
				t.Errorf("worker shutdown: %v", err)
			}
		}()
		waitOffline := func() {
			t.Helper()
			deadline := time.Now().Add(20 * time.Second)
			for time.Now().Before(deadline) {
				var status string
				if err := platform.DB.Raw("SELECT status FROM sandbox_runners WHERE id=?", node).Scan(&status).Error; err != nil {
					t.Fatal(err)
				}
				if status == protocol.Offline {
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			t.Fatal("worker failed to persist heartbeat expiry")
		}
		waitOffline()
		expect(post(protocol.HeartbeatPath, secret, hb), "")
		online(1)
		waitOffline() // second expiry requires a periodic sweep after worker startup
	})
	expect(post(protocol.HeartbeatPath, secret, hb), "")
	online(1)
	expect(post(base+"tokens/revoke", admin, map[string]string{"id": tokenID}), "")
	online(0)
	if got := detail(); got.Status != protocol.Offline || got.RevokedAt == nil || got.Credential.RevokedAt == nil {
		t.Fatal("revoked credential and runner must both be visible")
	}
	expect(post(protocol.HeartbeatPath, secret, hb), protocol.RevokedToken)
	expect(post(protocol.DeclarePath, secret, declare), protocol.RevokedToken)
	_, secret = mint(admin)
	id := field(post(protocol.DeclarePath, secret, declare), "runner_id")
	expect(post(base+"force-offline", admin, map[string]string{"id": id}), "")
	hb.RunnerID = id
	expect(post(protocol.HeartbeatPath, secret, hb), protocol.NodeUnavailable)
	expect(post(protocol.DeclarePath, secret, declare), protocol.NodeUnavailable)
	var audits int64
	if err := platform.DB.Raw("SELECT count(*) FROM audit_logs WHERE tenant_id=? AND action_id=? AND resource_id=?", "tenant-a", "operations.runner_declare", node).Scan(&audits).Error; err != nil || audits != 1 {
		t.Fatalf("declare audits %d, %v", audits, err)
	}
	for _, id := range []string{"runner_list", "runner_force_offline", "runner_token_list", "runner_token_create", "runner_token_revoke"} {
		act, ok := a.Actions.Get("operations." + id)
		if !ok || !act.Meta.AI.ExposeTool {
			t.Fatalf("missing governance tool %s", id)
		}
		if strings.HasSuffix(id, "list") {
			if act.Meta.AI.Risk != "low" || act.Meta.AI.SideEffect != "read" {
				t.Fatal(id)
			}
		} else if !act.Meta.AI.RequiresConfirmation || act.Meta.AI.SideEffect != "write" {
			t.Fatal(id)
		}
	}
	t.Run("permission_projection", func(t *testing.T) {
		actor := &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "operator", SessionID: "session", AuthVersion: 1, Permissions: []string{"operations.runner_list", "operations.runner_force_offline"}}
		projected := a.Menus.TreeForUser(actor.Realm, actor.HasPermission)
		if !slices.ContainsFunc(projected, func(m menu.Menu) bool { return m.ID == "ai.runners" && m.ParentID == "ai.root" && m.Order == 7 }) {
			t.Fatal("missing operations menu")
		}
		buttons := a.Menus.ButtonsForUser(actor.Realm, actor.HasPermission)
		if !slices.ContainsFunc(buttons, func(m menu.Menu) bool { return m.Permission == "operations.runner_force_offline" }) || slices.ContainsFunc(buttons, func(m menu.Menu) bool { return strings.HasPrefix(m.Permission, "operations.runner_token_") }) {
			t.Fatal("incorrect operations buttons")
		}

		contract, ok := a.AgentContracts.Get("system.operations", "1.0.0")
		if !ok {
			t.Fatal("missing operations agent")
		}
		searchCtx := auth.WithContext(context.Background(), actor)
		service := ai.NewToolService(platform.DB, a.ToolRegistry, nil, nil)
		scopeID, _, err := service.ProjectModelTools(searchCtx, "")
		if err != nil {
			t.Fatal(err)
		}
		sources, _ := json.Marshal(contract.AllowedToolSources)
		caps, _ := json.Marshal(contract.AllowedToolCapabilities)
		if err := tenant.GuardedDB(platform.DB).WithContext(searchCtx).Model(&ai.ToolScope{}).Where("id=?", scopeID).Updates(map[string]any{"allowed_sources_json": string(sources), "allowed_capabilities_json": string(caps)}).Error; err != nil {
			t.Fatal(err)
		}
		search := func(query string) []aitool.Candidate {
			t.Helper()
			value, err := service.Search(searchCtx, ai.ToolSearchRequest{ScopeID: scopeID, Capability: "operations", Query: query})
			if err != nil {
				t.Fatal(err)
			}
			return value.(ai.ToolSearchResponse).Items
		}
		if !slices.ContainsFunc(search("运行器列表"), func(c aitool.Candidate) bool { return c.ID == "action:operations.runner_list" }) {
			t.Fatal("permitted runner tool missing")
		}
		if !slices.ContainsFunc(search("执行器详情"), func(c aitool.Candidate) bool { return c.ID == "action:operations.runner_get" }) {
			t.Fatal("runner detail tool unreachable with list permission")
		}
		if slices.ContainsFunc(search("凭据列表"), func(c aitool.Candidate) bool { return c.ID == "action:operations.runner_token_list" }) {
			t.Fatal("credential tool visible without permission")
		}
		if slices.ContainsFunc(search("删除执行器"), func(c aitool.Candidate) bool { return c.ID == "action:operations.runner_delete" }) {
			t.Fatal("delete tool visible without permission")
		}
		actor.Permissions = append(actor.Permissions, "operations.runner_delete")
		if !slices.ContainsFunc(search("删除执行器"), func(c aitool.Candidate) bool { return c.ID == "action:operations.runner_delete" }) {
			t.Fatal("permitted delete tool unreachable from operations Contract")
		}

	})
	t.Run("delete", func(t *testing.T) {
		newNode := func() (string, string, string) {
			t.Helper()
			token, credential := mint(admin)
			nodeID := field(post(protocol.DeclarePath, credential, declare), "runner_id")
			return nodeID, token, credential
		}
		update := func(query string, args ...any) {
			t.Helper()
			if err := platform.DB.Exec(query, args...).Error; err != nil {
				t.Fatal(err)
			}
		}
		deleteNode := func(nodeID, actor string) runnerReply {
			return post(base+"delete", actor, map[string]string{"id": nodeID})
		}
		assertState := func(nodeID, token string, exists, revoked bool) {
			t.Helper()
			var count int64
			if err := platform.DB.Raw("SELECT count(*) FROM sandbox_runners WHERE id=?", nodeID).Scan(&count).Error; err != nil {
				t.Fatal(err)
			}
			if (count == 1) != exists {
				t.Fatalf("node exists=%v count=%d", exists, count)
			}
			var isRevoked bool
			if err := platform.DB.Raw("SELECT revoked_at IS NOT NULL FROM sandbox_runner_tokens WHERE id=?", token).Scan(&isRevoked).Error; err != nil {
				t.Fatal(err)
			}
			if isRevoked != revoked {
				t.Fatalf("credential revoked=%v want=%v", isRevoked, revoked)
			}
		}
		id, token, credential := newNode()
		// Heartbeat age, not the stale status snapshot, is the online delete guard.
		update("UPDATE sandbox_runners SET last_heartbeat_at=now()+interval '1 hour', status='offline' WHERE id=?", id)
		expect(deleteNode(id, admin), "runner.delete_online")
		assertState(id, token, true, false)
		update("UPDATE sandbox_runners SET last_heartbeat_at=now()-interval '5 minutes' WHERE id=?", id)
		if r := deleteNode(id, other); r.Code == 0 {
			t.Fatal("cross-tenant delete succeeded")
		}
		if r := deleteNode(id, "dev:tenant-a:reader:operations.runner_list"); r.Code == 0 {
			t.Fatal("unprivileged delete succeeded")
		}
		expect(deleteNode("invalid", admin), "common.validation_failed")
		assertState(id, token, true, false)
		expect(deleteNode(id, admin), "")
		assertState(id, token, false, true)
		expect(post(protocol.DeclarePath, credential, declare), protocol.RevokedToken)
		expect(post(protocol.HeartbeatPath, credential, protocol.Heartbeat{Handshake: h, RunnerID: id}), protocol.RevokedToken)
		var count int64
		if err := platform.DB.Raw("SELECT count(*) FROM audit_logs WHERE action_id='operations.runner_delete' AND result='success' AND resource_type='sandbox_runner' AND resource_id=? AND tenant_id='tenant-a' AND actor_id='operator' AND request_id<>''", id).Scan(&count).Error; err != nil || count != 1 {
			t.Fatalf("delete audit count=%d error=%v", count, err)
		}
		if r := deleteNode(id, admin); r.Code == 0 {
			t.Fatal("missing runner delete succeeded")
		}

		for _, mode := range []string{"force-offline", "tokens/revoke"} {
			id, token, credential := newNode()
			target := id
			if mode == "tokens/revoke" {
				target = token
			}
			expect(post(base+mode, admin, map[string]string{"id": target}), "")
			expect(deleteNode(id, admin), "")
			assertState(id, token, false, true)
			expect(post(protocol.DeclarePath, credential, declare), protocol.RevokedToken)
		}

		t.Run("audit_failure_rolls_back", func(t *testing.T) {
			id, token, _ := newNode()
			update("UPDATE sandbox_runners SET last_heartbeat_at=now()-interval '5 minutes' WHERE id=?", id)
			update(`CREATE FUNCTION reject_runner_delete_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action_id='operations.runner_delete' AND NEW.result='success' THEN RAISE EXCEPTION 'test audit unavailable'; END IF; RETURN NEW; END $$`)
			update(`CREATE TRIGGER reject_runner_delete_audit BEFORE INSERT ON audit_logs FOR EACH ROW EXECUTE FUNCTION reject_runner_delete_audit()`)
			t.Cleanup(func() {
				update("DROP TRIGGER reject_runner_delete_audit ON audit_logs")
				update("DROP FUNCTION reject_runner_delete_audit()")
			})
			if r := deleteNode(id, admin); r.Code == 0 {
				t.Fatal("audit failure committed deletion")
			}
			assertState(id, token, true, false)
		})
	})

}

func TestSandboxRunnerWorkerProcess(t *testing.T) {
	path := os.Getenv("RUNNER_TEST_STATE")
	if path == "" {
		t.Skip("subprocess only")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+os.Getenv("RUNNER_TEST_SCHEMA"), t.TempDir())
	cfg.StateFile = path
	cfg.SandboxRunner.HeartbeatTTL = time.Second
	disabled := false
	cfg.Database.AutoMigrate = &disabled
	cfg.Jobs.ShutdownTimeout = "1s"
	cfg.Outbox.ShutdownTimeout = "1s"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, err := host.OpenWorker(ctx, cfg, job.WorkerProfile{Concurrency: 1, Queues: map[string]int{job.QueueAI: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); cancel() }()
	if err = worker.Run(ctx); err != nil {
		t.Fatal(fmt.Errorf("worker: %w", err))
	}
}
