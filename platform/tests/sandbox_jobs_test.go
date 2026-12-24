package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/httpserver"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/state"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/operations/runners"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	"gorm.io/gorm"
)

func sandboxEnvDefinition(t *testing.T, p *host.Platform) {
	t.Helper()
	if err := p.App.Settings.RegisterCategory(setting.Category{Key: "sandbox_test", Title: "sandbox test", Surface: auth.RealmTenant, Icon: "mdi:console"}); err != nil {
		t.Fatal(err)
	}
	if err := p.App.Settings.RegisterDefinition(setting.Definition{Key: runners.SandboxEnvSetting, CategoryKey: "sandbox_test", Title: "sandbox env", Scope: setting.ScopeTenant, Surface: auth.RealmTenant, SchemaVersion: 1, Fields: []setting.Field{{Key: "variables", Type: setting.FieldSecret, Label: "variables"}, {Key: "grants", Type: setting.FieldTextarea, Label: "grants"}}}); err != nil {
		t.Fatal(err)
	}
}
func sandboxRunFixture(t *testing.T, db *gorm.DB) (string, func() string) {
	t.Helper()
	for _, sql := range []string{
		`INSERT INTO ai_agents (id,tenant_id,code,name,source,visibility,status) VALUES ('agent-a','tenant-a','sandbox-test','Sandbox test','tenant','private','enabled')`,
		`INSERT INTO ai_agent_versions (id,tenant_id,agent_id,version,kind,model_alias,generation_config,tool_policy,memory_policy,created_by) VALUES ('version-a','tenant-a','agent-a',1,'release','test','{}','{}','{}','user-a')`,
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	createConversationDocumentFixture(t, db, nil)
	accountDB, err := tenant.MigrationDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := accountDB.Create(&model.TenantAccount{ID: "user-a", TenantID: "tenant-a", Username: "jobs-owner", AuthVersion: 1}).Error; err != nil {
		t.Fatal(err)
	}
	runID := uuid.NewString()
	fixture, _ := tenant.MigrationDB(db)
	run := ai.AgentRun{ID: runID, TenantID: "tenant-a", UserID: "user-a", ConversationID: "conversation-document", ConversationRevision: 1, TriggerMessageID: "message-document", AgentVersionID: "version-a", SessionID: "test", AuthVersion: 1, Status: "running", BudgetJSON: json.RawMessage(`{}`), IdempotencyKey: runID, Revision: 1}
	if err := fixture.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	scope := tooling.ToolScope{ID: uuid.NewString(), TenantID: "tenant-a", PrincipalID: "user-a", Realm: "tenant", SessionID: "test", AuthVersion: 1, AgentRunID: &runID, ExpiresAt: time.Now().Add(time.Hour)}
	fixture, _ = tenant.MigrationDB(db)
	if err := fixture.Create(&scope).Error; err != nil {
		t.Fatal(err)
	}
	return runID, func() string {
		id := uuid.NewString()
		fixture, _ := tenant.MigrationDB(db)
		inv := tooling.ToolInvocation{ID: id, TenantID: "tenant-a", PrincipalID: "user-a", ScopeID: scope.ID, AgentRunID: &runID, ToolCallID: id, ToolID: "sandbox.exec", Source: "local", Risk: "high", SideEffect: "write", Status: tooling.ToolInvocationRunning, StartedAt: time.Now(), ResultJSON: json.RawMessage(`{}`)}
		if err := fixture.Create(&inv).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
}
func TestSandboxJobs(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("PostgreSQL fixture required")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "sandbox_jobs_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err = root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec("DROP SCHEMA " + schema + " CASCADE"); sql, _ := root.DB(); sql.Close() })
	dir := t.TempDir()
	cfg := hostTestConfig(dsn+" search_path="+schema, dir)
	cfg.SandboxRunner.PollTimeout = 5 * time.Millisecond
	cfg.SandboxRunner.LeaseTTL = time.Second
	p, err := host.OpenInstalled(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if migration, err := migrations.Find(117); err != nil {
		t.Fatal(err)
	} else if err := p.DB.Exec(migration.SQL).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.App.Outbox = nil; p.Close() })
	for _, id := range []string{"tenant-a", "tenant-b"} {
		if err = p.DB.Create(&tenant.Tenant{ID: id, Name: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	runID, newInvocation := sandboxRunFixture(t, p.DB)
	ac := &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a", AgentRunID: runID, SessionID: "test", AuthVersion: 1}
	ctx := auth.WithContext(context.Background(), ac)
	a := p.App
	server := httptest.NewServer(httpserver.New(httpserver.Options{Mode: "test", Installed: &a.Installed, DevTokenEnabled: true, Tokens: a.Tokens, Authorization: a.Authorization, ClientSurfaces: a.ClientSurfaces, Actions: a.Actions, Menus: a.Menus, OnHTTP: a.OnHTTP}))
	defer server.Close()
	postWithLocale := func(path, token string, body any, locale string) runnerReply {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept-Language", locale)
		req.Header.Set("Idempotency-Key", uuid.NewString())
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result runnerReply
		if err = json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	post := func(path, token string, body any) runnerReply {
		t.Helper()
		return postWithLocale(path, token, body, "")
	}
	expect := func(reply runnerReply, key string) {
		t.Helper()
		if (key != "" && reply.Key != key) || (key == "" && reply.Code != 0) {
			t.Fatalf("code=%d category=%s want=%s", reply.Code, reply.Key, key)
		}
	}
	mint := func(tenantID string) string {
		admin := "dev:" + tenantID + ":user-a:*"
		r := post("/api/v1/operations/runners/tokens/create", admin, map[string]string{"name": "test"})
		expect(r, "")
		var id struct {
			ID string `json:"id"`
		}
		json.Unmarshal(r.Data, &id)
		r = post("/api/v1/operations/runners/tokens/issue", admin, map[string]string{"id": id.ID})
		expect(r, "")
		var secret struct {
			Token string `json:"token"`
		}
		json.Unmarshal(r.Data, &secret)
		return secret.Token
	}
	secret, foreign := mint("tenant-a"), mint("tenant-b")
	h := protocol.Handshake{ProtocolVersion: protocol.ProtocolVersion, TenantID: "tenant-a"}
	declared := post(protocol.DeclarePath, secret, protocol.Declare{Handshake: h, Name: "fake", Capacity: 2})
	expect(declared, "")
	var node protocol.Acknowledgement
	json.Unmarshal(declared.Data, &node)
	hb := protocol.Heartbeat{Handshake: h, RunnerID: node.RunnerID}
	expect(post(protocol.HeartbeatPath, secret, hb), "")
	submit := func(timeout time.Duration) protocol.Receipt {
		t.Helper()
		r, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: node.RunnerID, RunID: runID, InvocationID: newInvocation(), Command: "printf test", Timeout: timeout})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("legacy_payload_without_owner", func(t *testing.T) {
		row := submit(0)
		payload, err := a.CredentialCipher.Encrypt(ctx, `{"command":"printf test","env":{}}`, []byte("sandbox_job\x00tenant-a\x00"+row.ID+"\x00payload"))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.DB.Exec("UPDATE sandbox_jobs SET payload_cipher = ? WHERE id = ?", payload, row.ID).Error; err != nil {
			t.Fatal(err)
		}
		reply := post(protocol.ClaimPath, secret, protocol.Claim{Heartbeat: hb, JobID: row.ID})
		if reply.Code != errs.CodeForbidden {
			t.Fatalf("legacy claim code = %d", reply.Code)
		}
		got, err := a.SandboxJobs.GetJob(ctx, row.ID)
		if err != nil || got.Status != protocol.Queued || got.StartedAt != nil {
			t.Fatalf("legacy claim changed job: status=%q err=%v", got.Status, err)
		}
		if err := a.SandboxJobs.CancelJob(ctx, row.ID); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("conflicting_user_id", func(t *testing.T) {
		_, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: node.RunnerID, RunID: runID, InvocationID: newInvocation(), UserID: "other-user", Command: "printf test"})
		if e, ok := errs.AsAppError(err); !ok || e.Code != errs.CodeForbidden {
			t.Fatalf("expected conflicting user ID to be rejected, got %v", err)
		}
	})
	t.Run("invalid_workdir", func(t *testing.T) {
		inv := newInvocation()
		for _, dir := range []string{"/absolute", "../other", "a/../b", `a\..\b`, "C:/other", `\\server\share`, "a\x00b", strings.Repeat("a", 513)} {
			_, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: node.RunnerID, RunID: runID, InvocationID: inv, Command: "printf test", Workdir: dir})
			if e, ok := errs.AsAppError(err); !ok || e.Code != errs.CodeValidation {
				t.Fatalf("workdir %q: expected validation error, got %v", dir, err)
			}
		}
		var count int64
		if err := p.DB.Raw("SELECT count(*) FROM sandbox_jobs WHERE invocation_id = ?", inv).Scan(&count).Error; err != nil || count != 0 {
			t.Fatalf("invalid workdir created jobs: count=%d err=%v", count, err)
		}
	})
	first := submit(0) // missing sandbox_env definition means empty env
	expect(post(protocol.PollPath, foreign, protocol.Poll{Heartbeat: hb}), protocol.TenantMismatch)
	expect(post(protocol.ClaimPath, foreign, protocol.Claim{Heartbeat: hb, JobID: first.ID}), protocol.TenantMismatch)
	foreignHB := hb
	foreignHB.TenantID = "tenant-b"
	expect(post(protocol.PollPath, foreign, protocol.Poll{Heartbeat: foreignHB}), protocol.NodeUnavailable)
	reply := post(protocol.PollPath, secret, protocol.Poll{Heartbeat: hb})
	expect(reply, "")
	if !bytes.Contains(reply.Data, []byte(first.ID)) {
		t.Fatal("poll did not find job")
	}
	claimReq := protocol.Claim{Heartbeat: hb, JobID: first.ID}
	var claims [2]runnerReply
	var wg sync.WaitGroup
	for i := range claims {
		wg.Add(1)
		go func(i int) { defer wg.Done(); claims[i] = post(protocol.ClaimPath, secret, claimReq) }(i)
	}
	wg.Wait()
	var claimed protocol.ClaimedJob
	success := 0
	for _, r := range claims {
		if r.Code == 0 {
			success++
			json.Unmarshal(r.Data, &claimed)
		} else {
			expect(r, protocol.LeaseConflict)
		}
	}
	if claimed.Workdir != "" {
		t.Fatalf("default workdir = %q", claimed.Workdir)
	}
	if success != 1 || len(claimed.Env) != 2 || claimed.Env["AINP_TOKEN"] == "" || claimed.Env["AINP_API_BASE_URL"] == "" {
		t.Fatal("claim must be exclusive with only the run credential and API URL")
	}
	lease := protocol.Lease{Claim: claimReq, LeaseID: claimed.LeaseID}
	bad := lease
	bad.LeaseID = uuid.NewString()
	expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: bad, Sequence: 1, Stream: "stdout", Data: "bad"}), protocol.LeaseConflict)
	expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: lease, Sequence: 2, Stream: "stdout", Data: "gap"}), protocol.InvalidSequence)
	expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: lease, Sequence: 1, Stream: "stdout", Data: "hello"}), "")
	expect(post(protocol.TerminalPath, secret, protocol.Terminal{Lease: lease, Sequence: 2}), "")
	expect(post(protocol.TerminalPath, secret, protocol.Terminal{Lease: lease, Sequence: 2}), "")
	got, err := a.SandboxJobs.GetJob(ctx, first.ID)
	if err != nil || got.Status != protocol.Completed || got.Stdout != "hello" {
		t.Fatal("terminal result missing", err)
	}
	same, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: node.RunnerID, RunID: runID, InvocationID: first.InvocationID, Command: "printf test"})
	if err != nil || same.ID != first.ID || same.Status != protocol.Completed {
		t.Fatal("invocation replay created new execution")
	}
	expect(post(protocol.ClaimPath, secret, claimReq), protocol.LeaseConflict)
	t.Run("signal_exit_summary", func(t *testing.T) {
		row := submit(0)
		req := protocol.Claim{Heartbeat: hb, JobID: row.ID}
		reply := post(protocol.ClaimPath, secret, req)
		expect(reply, "")
		var job protocol.ClaimedJob
		if err := json.Unmarshal(reply.Data, &job); err != nil {
			t.Fatal(err)
		}
		terminal := protocol.Terminal{Lease: protocol.Lease{Claim: req, LeaseID: job.LeaseID}, Sequence: 1, ExitCode: 128 + 5}
		expect(post(protocol.TerminalPath, secret, terminal), "")
		expect(post(protocol.TerminalPath, secret, terminal), "")
		got, err := a.SandboxJobs.GetJob(ctx, row.ID)
		if err != nil || got.Status != protocol.Failed || got.FailureCategory != protocol.ExecutionFailed || got.ExitCode == nil || *got.ExitCode != 133 ||
			!strings.Contains(got.Summary, "退出码 133") || !strings.Contains(got.Summary, "信号 5") {
			t.Fatalf("signal terminal: status=%s summary=%q err=%v", got.Status, got.Summary, err)
		}
		var summaries []string
		if err := p.DB.Raw("SELECT summary FROM sandbox_job_events WHERE job_id=? AND status='failed'", row.ID).Scan(&summaries).Error; err != nil || len(summaries) != 1 || summaries[0] != got.Summary {
			t.Fatalf("terminal event mismatch: %v %v", summaries, err)
		}
	})
	// Same tenant but different token cannot claim another runner's job.
	secondSecret := mint("tenant-a")
	r := post(protocol.DeclarePath, secondSecret, protocol.Declare{Handshake: h, Name: "second", Capacity: 1})
	expect(r, "")
	var node2 protocol.Acknowledgement
	json.Unmarshal(r.Data, &node2)
	queued := submit(0)
	otherClaim := protocol.Claim{Heartbeat: protocol.Heartbeat{Handshake: h, RunnerID: node2.RunnerID}, JobID: queued.ID}
	expect(post(protocol.ClaimPath, secondSecret, otherClaim), protocol.JobNotFound)
	if _, err = a.SandboxJobs.GetJob(auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-b"}), first.ID); err == nil {
		t.Fatal("cross-tenant job read")
	}
	for _, test := range []struct {
		name   string
		expire bool
	}{{"deadline", true}, {"lease", false}} {
		t.Run(test.name, func(t *testing.T) {
			row := submit(0)
			claim := protocol.Claim{Heartbeat: hb, JobID: row.ID}
			response := post(protocol.ClaimPath, secret, claim)
			expect(response, "")
			var claimed protocol.ClaimedJob
			json.Unmarshal(response.Data, &claimed)
			column := "lease_expires_at"
			category := protocol.LeaseExpired
			if test.expire {
				column = "deadline"
				category = protocol.JobTimeout
			}
			if err := p.DB.Exec("UPDATE sandbox_jobs SET "+column+"=now()-interval '1 second' WHERE id=?", row.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := a.SweepRunners(context.Background()); err != nil {
				t.Fatal(err)
			}
			result, err := a.SandboxJobs.GetJob(ctx, row.ID)
			if err != nil || result.Status != protocol.Failed || result.FailureCategory != category {
				t.Fatalf("failed terminal category=%s err=%v", result.FailureCategory, err)
			}
			expect(post(protocol.ClaimPath, secret, claim), protocol.LeaseConflict)
		})
	}
	// Cancellation is terminal, including queued jobs, and never requeues.
	if err = a.SandboxJobs.CancelJob(ctx, queued.ID); err != nil {
		t.Fatal(err)
	}
	t.Run("chunked_ndjson", func(t *testing.T) {
		row := submit(0)
		claim := protocol.Claim{Heartbeat: hb, JobID: row.ID}
		response := post(protocol.ClaimPath, secret, claim)
		expect(response, "")
		var claimed protocol.ClaimedJob
		json.Unmarshal(response.Data, &claimed)
		lease := protocol.Lease{Claim: claim, LeaseID: claimed.LeaseID}
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		req, _ := http.NewRequest(http.MethodPost, server.URL+protocol.StreamPath, reader)
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/x-ndjson")
		done := make(chan error, 1)
		go func() {
			response, err := http.DefaultClient.Do(req)
			if err != nil {
				done <- err
				return
			}
			defer response.Body.Close()
			var reply runnerReply
			err = json.NewDecoder(response.Body).Decode(&reply)
			if err == nil && reply.Code != 0 {
				err = fmt.Errorf("stream category %s", reply.Key)
			}
			done <- err
		}()
		encoder := json.NewEncoder(writer)
		if err := encoder.Encode(protocol.Chunk{Lease: lease, Sequence: 1, Stream: "stdout", Data: "before EOF"}); err != nil {
			t.Fatal(err)
		}
		// The first output is persisted while the request body remains open.
		until := time.Now().Add(2 * time.Second)
		for {
			result, err := a.SandboxJobs.GetJob(ctx, row.ID)
			if err != nil {
				t.Fatal(err)
			}
			if result.Stdout == "before EOF" {
				break
			}
			if time.Now().After(until) {
				t.Fatal("stream buffered until EOF")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := encoder.Encode(protocol.Chunk{Lease: lease, Sequence: 2, Stream: "stderr", Data: "streamed"}); err != nil {
			t.Fatal(err)
		}
		writer.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("stream response timed out")
		}
		expect(post(protocol.TerminalPath, secret, protocol.Terminal{Lease: lease, Sequence: 3}), "")
	})
	readRecord := func(t *testing.T, jobID string) protocol.JobRecord {
		t.Helper()
		reply := post("/api/v1/operations/runners/jobs/list", "dev:tenant-a:user-a:operations.runner_job_list", map[string]any{"runner_id": node.RunnerID, "page": 1, "page_size": 20})
		expect(reply, "")
		var data struct {
			Items []protocol.JobRecord `json:"items"`
		}
		if err := json.Unmarshal(reply.Data, &data); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(reply.Data, []byte(`"env":`)) || bytes.Contains(reply.Data, []byte(`"payload_cipher":`)) {
			t.Fatal("private job payload exposed")
		}
		for _, item := range data.Items {
			if item.ID == jobID {
				return item
			}
		}
		t.Fatal("missing job record")
		return protocol.JobRecord{}
	}
	t.Run("verbatim_retention_and_legacy_events", func(t *testing.T) {
		command := "  printf '原文'\r\n" + strings.Repeat("#", 65536-len("  printf '原文'\r\n"))
		row, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: node.RunnerID, RunID: runID, InvocationID: newInvocation(), Command: command})
		if err != nil {
			t.Fatal(err)
		}
		req := protocol.Claim{Heartbeat: hb, JobID: row.ID}
		reply := post(protocol.ClaimPath, secret, req)
		expect(reply, "")
		var claimed protocol.ClaimedJob
		if json.Unmarshal(reply.Data, &claimed) != nil || claimed.Command != command {
			t.Fatal("claim command changed")
		}
		lease := protocol.Lease{Claim: req, LeaseID: claimed.LeaseID}
		marker := claimed.Env["AINP_API_BASE_URL"]
		if len(marker) < 2 {
			t.Fatal("missing fixture environment value")
		}
		stdout := strings.Repeat("字", 4000) + "\r\n" + marker
		stderr := "\tfirst\x00line\n" + strings.Repeat("z", 12000)
		frames := []protocol.Chunk{
			{Lease: lease, Sequence: 1, Stream: "stdout", Data: stdout[:len(stdout)-1]},
			{Lease: lease, Sequence: 2, Stream: "stderr", Data: stderr},
			{Lease: lease, Sequence: 3, Stream: "stdout", Data: stdout[len(stdout)-1:]},
		}
		for _, frame := range frames {
			expect(post(protocol.StreamPath, secret, frame), "")
		}
		expect(post(protocol.StreamPath, secret, frames[2]), protocol.InvalidSequence)
		terminal := protocol.Terminal{Lease: lease, Sequence: 4, ExitCode: 7}
		expect(post(protocol.TerminalPath, secret, terminal), "")
		expect(post(protocol.TerminalPath, secret, terminal), "")
		record := readRecord(t, row.ID)
		if !strings.Contains(record.Summary, "退出码 7") || strings.Contains(record.Summary, "信号") {
			t.Fatalf("ordinary exit summary: %q", record.Summary)
		}
		if record.WorkflowName != "" {
			t.Fatal("assistant job must not have a workflow name")
		}
		if !record.CommandAvailable || record.OutputLegacy || record.CommandFull != command || record.StdoutFull != stdout || record.StderrFull != stderr || record.ScriptKind != "agent_command" || record.ScriptLanguage != "shell" || record.VersionID != "version-a" {
			t.Fatal("raw record changed after terminal or replay")
		}
		if len(record.Stdout) > 8192 || len(record.Stderr) > 8192 {
			t.Fatal("runtime summary overflow")
		}
		var retained struct {
			CommandFull, StdoutFull, StderrFull []byte
			PayloadCipher, PendingCipher        string
		}
		if err := p.DB.Raw("SELECT command_full, stdout_full, stderr_full, payload_cipher, pending_cipher FROM sandbox_jobs WHERE id=?", row.ID).Scan(&retained).Error; err != nil {
			t.Fatal(err)
		}
		if string(retained.CommandFull) != command || string(retained.StdoutFull) != stdout || string(retained.StderrFull) != stderr || retained.PayloadCipher != "" || retained.PendingCipher != "" {
			t.Fatal("retention or cipher destruction mismatch")
		}
		if err := a.SweepRunners(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := p.DB.Exec("UPDATE sandbox_jobs SET command_full=NULL,stdout_full=NULL,stderr_full=NULL WHERE id=?", row.ID).Error; err != nil {
			t.Fatal(err)
		}
		// Simulate independently retained event stores. One stream exists only on
		// the Run, the other only in the durable delivery log.
		if err := p.DB.Exec("DELETE FROM sandbox_job_events WHERE job_id=? AND stream='stderr'", row.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := p.DB.Exec("DELETE FROM ai_agent_run_events WHERE run_id=? AND payload->>'job_id'=? AND payload->>'stream'='stdout'", runID, row.ID).Error; err != nil {
			t.Fatal(err)
		}
		legacy := readRecord(t, row.ID)
		if legacy.CommandAvailable || !legacy.OutputLegacy || legacy.StdoutFull != strings.Repeat("字", 4000)+"\r\n[REDACTED]" || legacy.StderrFull != strings.ReplaceAll(stderr, "\x00", `\u0000`) {
			t.Fatal("legacy job did not reassemble ordered redacted events")
		}
	})
	t.Run("output_limit", func(t *testing.T) {
		row := submit(0)
		claim := protocol.Claim{Heartbeat: hb, JobID: row.ID}
		response := post(protocol.ClaimPath, secret, claim)
		expect(response, "")
		var claimed protocol.ClaimedJob
		json.Unmarshal(response.Data, &claimed)
		lease := protocol.Lease{Claim: claim, LeaseID: claimed.LeaseID}
		for sequence := int64(1); sequence <= 32; sequence++ {
			expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: lease, Sequence: sequence, Stream: "stdout", Data: strings.Repeat("x", 32768)}), "")
		}
		expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: lease, Sequence: 33, Stream: "stderr", Data: "overflow"}), protocol.OutputLimit)
		result, err := a.SandboxJobs.GetJob(ctx, row.ID)
		if err != nil || result.Status != protocol.Failed || result.FailureCategory != protocol.OutputLimit || len(result.Stdout) > 8192 {
			t.Fatal("output bound failed", err)
		}
		if record := readRecord(t, row.ID); record.StdoutFull != strings.Repeat("x", 1024*1024) || record.StderrFull != "" || record.OutputLegacy {
			t.Fatal("retention lost accepted output or included the rejected frame")
		}
	})
	t.Run("cancel_wait", func(t *testing.T) {
		row := submit(0)
		canceled, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		result, err := a.SandboxJobs.Wait(canceled, row.ID)

		if err != nil || result.Status != protocol.Cancelled {
			t.Fatal("job cancellation failed", err)
		}
		expect(post(protocol.ClaimPath, secret, protocol.Claim{Heartbeat: hb, JobID: row.ID}), protocol.LeaseConflict)
	})
	t.Run("detail_statistics_and_job_filter", func(t *testing.T) {
		const base = "/api/v1/operations/runners/"
		const reader = "dev:tenant-a:user-a:operations.runner_job_list"
		// Seed a second runner through the protocol so this test is independent of other subtests.
		credential := mint("tenant-a")
		declared := post(protocol.DeclarePath, credential, protocol.Declare{Handshake: h, Name: "stats", Capacity: 2})
		expect(declared, "")
		var ack protocol.Acknowledgement
		if err := json.Unmarshal(declared.Data, &ack); err != nil {
			t.Fatal(err)
		}
		for _, status := range []string{protocol.Completed, protocol.Failed, protocol.Cancelled, protocol.Queued, protocol.Running} {
			row, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: ack.RunnerID, RunID: runID, InvocationID: newInvocation(), Command: "printf stats"})
			if err != nil {
				t.Fatal(err)
			}
			if status == protocol.Queued {
				continue
			}
			if status == protocol.Cancelled {
				if err := a.SandboxJobs.CancelJob(ctx, row.ID); err != nil {
					t.Fatal(err)
				}
				continue
			}
			claim := protocol.Claim{Heartbeat: protocol.Heartbeat{Handshake: h, RunnerID: ack.RunnerID}, JobID: row.ID}
			reply := post(protocol.ClaimPath, credential, claim)
			expect(reply, "")
			var claimed protocol.ClaimedJob
			if err := json.Unmarshal(reply.Data, &claimed); err != nil {
				t.Fatal(err)
			}
			if status != protocol.Running {
				terminal := protocol.Terminal{Lease: protocol.Lease{Claim: claim, LeaseID: claimed.LeaseID}, Sequence: 1}
				if status == protocol.Failed {
					terminal.ExitCode = 1
				}
				expect(post(protocol.TerminalPath, credential, terminal), "")
			}
		}
		var dbStats struct {
			Total, Completed, Failed, Running, Queued int64
			Average                                   float64
			Latest                                    time.Time
		}
		err := p.DB.Raw(`SELECT count(*) AS total, sum((status='completed')::int) AS completed, sum((status='failed')::int) AS failed,
			sum((status='running')::int) AS running, sum((status='queued')::int) AS queued,
			extract(epoch FROM avg(finished_at - started_at))*1000 AS average, max(started_at) AS latest
			FROM sandbox_jobs WHERE tenant_id=? AND runner_id=?`, "tenant-a", ack.RunnerID).Scan(&dbStats).Error
		if err != nil || dbStats.Total != 5 || dbStats.Completed != 1 || dbStats.Failed != 1 || dbStats.Queued != 1 || dbStats.Running != 1 {
			t.Fatalf("invalid statistics fixture: %+v %v", dbStats, err)
		}
		reply := post(base+"get", "dev:tenant-a:user-a:operations.runner_list", map[string]string{"id": ack.RunnerID})
		expect(reply, "")
		var got runners.NodeDetail
		if err := json.Unmarshal(reply.Data, &got); err != nil {
			t.Fatal(err)
		}
		s := got.Stats
		if s.Total != dbStats.Total || s.Failed != dbStats.Failed || s.Running != dbStats.Running || s.Queued != dbStats.Queued ||
			s.SuccessRate == nil || *s.SuccessRate != 50 || s.LastStartedAt == nil || !s.LastStartedAt.Equal(dbStats.Latest) ||
			s.AverageDurationMS == nil || math.Abs(*s.AverageDurationMS-dbStats.Average) > 0.001 {
			t.Fatalf("detail stats disagree with persisted records: %+v vs %+v", s, dbStats)
		}
		query := map[string]any{"runner_id": ack.RunnerID, "status": protocol.Failed, "page_size": 1}
		filtered := post(base+"jobs/list", reader, query)
		expect(filtered, "")
		var result struct {
			Total int64                `json:"total"`
			Items []protocol.JobRecord `json:"items"`
		}
		if json.Unmarshal(filtered.Data, &result) != nil || result.Total != 1 || len(result.Items) != 1 ||
			result.Items[0].Status != protocol.Failed || !bytes.Contains(filtered.Data, []byte(`"workflow_name":""`)) {
			t.Fatal("status filter must apply before count and pagination and preserve assistant jobs")
		}
		english := postWithLocale(base+"jobs/list", reader, query, "en-US")
		expect(english, "")
		if !bytes.Contains(english.Data, []byte("exit code 1")) || !bytes.Contains(english.Data, []byte("printf stats")) {
			t.Fatal("localized record must preserve the original command")
		}
		query["status"] = "unknown"
		if reply := post(base+"jobs/list", reader, query); reply.Code != errs.CodeValidation {
			t.Fatalf("invalid status code=%d", reply.Code)
		}
		expect(post(base+"force-offline", "dev:tenant-a:user-a:*", map[string]string{"id": ack.RunnerID}), "")
		if err := a.SweepRunners(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("job_record_permissions", func(t *testing.T) {
		path := "/api/v1/operations/runners/jobs/list"
		request := map[string]any{"runner_id": node.RunnerID, "page": 1, "page_size": 20}
		if post(path, "dev:tenant-a:user-a:operations.runner_list", request).Code == 0 {
			t.Fatal("job records exposed without permission")
		}
		expect(post(path, "dev:tenant-a:user-a:operations.runner_job_list", request), "")
		response := post(path, "dev:tenant-b:user-a:operations.runner_job_list", request)
		expect(response, "")
		var data struct {
			Items []protocol.Receipt `json:"items"`
		}
		json.Unmarshal(response.Data, &data)
		if len(data.Items) != 0 {
			t.Fatal("job records crossed tenant boundary")
		}
	})
	t.Run("separate_worker_dispatch_env_events", func(t *testing.T) {
		addr := os.Getenv("AINP_TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("Redis fixture required")
		}
		sandboxEnvDefinition(t, p)
		secretValue := "fixture-only-tenant-secret-118"
		envJSON, _ := json.Marshal(map[string]string{"API_TOKEN": secretValue, "OTHER_SECRET": "ungranted"})
		encrypted, err := a.CredentialCipher.Encrypt(ctx, string(envJSON), setting.SecretAAD("tenant-a", runners.SandboxEnvSetting, "variables", 1))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = settings.NewSettingValueStore(p.DB).Put(ctx, "tenant-a", runners.SandboxEnvSetting, 0, 1, map[string]any{"variables": encrypted, "grants": fmt.Sprintf(`{"agent:%s":["API_TOKEN"]}`, runID)}, "user-a"); err != nil {
			t.Fatal(err)
		}
		stateFile := filepath.Join(dir, "worker.yaml")
		enabled := true
		if err = state.Save(stateFile, &state.State{Installed: true, Redis: state.Redis{Addr: addr}, Jobs: state.Jobs{Enabled: &enabled}}); err != nil {
			t.Fatal(err)
		}
		runnerID := node.RunnerID
		var stub *sandboxStubProcess
		if binDir := os.Getenv("AINP_TEST_SANDBOX_RUNNER_BIN_DIR"); binDir != "" {
			stub = installSandboxStub(t, binDir, server.URL, mint("tenant-a"))
			waitSandboxStub(t, func() bool {
				nodes, err := a.RunnerDirectory.OnlineRunners(ctx, "tenant-a")
				if err != nil {
					t.Fatal(err)
				}
				for _, registered := range nodes {
					if registered.Name == stub.name {
						runnerID = registered.ID
						return true
					}
				}
				return false
			})
		}
		invocation := newInvocation()
		receiptFile := filepath.Join(dir, "receipt.json")
		cmd := exec.Command(os.Args[0], "-test.run=^TestSandboxJobsWorkerProcess$")
		cmd.Env = append(os.Environ(), "SANDBOX_JOB_TEST_STATE="+stateFile, "SANDBOX_JOB_TEST_SCHEMA="+schema, "SANDBOX_JOB_TEST_RUN="+runID, "SANDBOX_JOB_TEST_INVOCATION="+invocation, "SANDBOX_JOB_TEST_RUNNER="+runnerID, "SANDBOX_JOB_TEST_RECEIPT="+receiptFile)
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		var childOutput bytes.Buffer
		cmd.Stderr = &childOutput
		cmd.Stdout = &childOutput
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			input.Close()
			timer := time.AfterFunc(10*time.Second, func() { cmd.Process.Kill() })
			defer timer.Stop()
			if err := cmd.Wait(); err != nil {
				t.Fatalf("worker failed: %v\n%s", err, childOutput.String())
			}
		}()
		var receipt protocol.Receipt
		wait := func(fn func() bool) {
			t.Helper()
			until := time.Now().Add(15 * time.Second)
			for time.Now().Before(until) {
				if fn() {
					return
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Fatal("worker condition timed out")
		}
		wait(func() bool {
			raw, e := os.ReadFile(receiptFile)
			return e == nil && json.Unmarshal(raw, &receipt) == nil
		})
		const workerWorkdir = "reports/日报"
		var exposesWorkdir bool
		if err := p.DB.Raw("SELECT strpos(row_to_json(j)::text, ?) > 0 FROM sandbox_jobs j WHERE id = ?", workerWorkdir, receipt.ID).Scan(&exposesWorkdir).Error; err != nil || exposesWorkdir {
			t.Fatalf("workdir plaintext in stored job: %t, err=%v", exposesWorkdir, err)
		}
		if stub != nil {
			waitSandboxStub(t, func() bool {
				result, err := a.SandboxJobs.GetJob(ctx, receipt.ID)
				return err == nil && result.Status == protocol.Completed && result.ExitCode != nil && *result.ExitCode == 0 &&
					result.Stdout == "[AINP sandbox stub] no command executed\n" && result.Stderr == ""
			})
			waitSandboxStub(t, func() bool {
				var n int64
				err := p.DB.Raw("SELECT count(*) FROM ai_agent_run_events WHERE run_id=? AND type IN (?,?) AND payload->>'job_id'=?",
					runID, protocol.JobOutputEvent, protocol.JobTerminalEvent, receipt.ID).Scan(&n).Error
				return err == nil && n == 2
			})
			stub.verify(t, workerWorkdir, secretValue)
			return
		}
		poll := post(protocol.PollPath, secret, protocol.Poll{Heartbeat: hb})
		expect(poll, "")
		if !bytes.Contains(poll.Data, []byte(receipt.ID)) || bytes.Contains(poll.Data, []byte(workerWorkdir)) {
			t.Fatal("poll must advertise job ID without workdir")
		}
		claim := protocol.Claim{Heartbeat: hb, JobID: receipt.ID}
		claim.TenantID = "" // The response tenant is independent of the optional handshake assertion.
		response := post(protocol.ClaimPath, secret, claim)
		expect(response, "")
		var claimed protocol.ClaimedJob
		json.Unmarshal(response.Data, &claimed)
		if claimed.TenantID != "tenant-a" || claimed.UserID != "user-a" {
			t.Fatalf("unexpected claim owner: tenant=%q user=%q", claimed.TenantID, claimed.UserID)
		}
		if claimed.Workdir != workerWorkdir {
			t.Fatalf("worker workdir did not reach claim: %q", claimed.Workdir)
		}
		if claimed.Env["API_TOKEN"] != secretValue || claimed.Env["OTHER_SECRET"] != "" {
			t.Fatal("encrypted tenant env was not delivered")
		}
		lease := protocol.Lease{Claim: claim, LeaseID: claimed.LeaseID}
		// Split credentials across separate HTTP requests to verify durable redaction.
		expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: lease, Sequence: 1, Stream: "stdout", Data: "before " + secretValue[:10]}), "")
		expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: lease, Sequence: 2, Stream: "stdout", Data: secretValue[10:] + " after"}), "")
		expect(post(protocol.StreamPath, secret, protocol.Chunk{Lease: lease, Sequence: 3, Stream: "stderr", Data: secretValue}), "")
		expect(post(protocol.TerminalPath, secret, protocol.Terminal{Lease: lease, Sequence: 4, ExitCode: 7}), "")
		wait(func() bool {
			var n int64
			p.DB.Raw("SELECT count(*) FROM ai_agent_run_events WHERE run_id=? AND type='run.sandbox_terminal' AND payload->>'job_id'=?", runID, receipt.ID).Scan(&n)
			return n == 1
		})
		result, err := a.SandboxJobs.GetJob(ctx, receipt.ID)
		if err != nil || result.Status != protocol.Failed || result.Stdout != "before [REDACTED] after" || result.Stderr != "[REDACTED]" {
			t.Fatal("redacted result missing", err)
		}
		record := readRecord(t, receipt.ID)
		if record.StdoutFull != "before "+secretValue+" after" || record.StderrFull != secretValue || record.OutputLegacy {
			t.Fatal("management retention changed cross-frame environment output")
		}
		// Only the explicitly retained raw columns may contain the original value.
		var leaked int64
		if err := p.DB.Raw("SELECT count(*) FROM sandbox_jobs j WHERE (to_jsonb(j)-'command_full'-'stdout_full'-'stderr_full')::text LIKE ?", "%"+secretValue+"%").Scan(&leaked).Error; err != nil || leaked != 0 {
			t.Fatal("secret persisted outside retention columns")
		}
		for _, table := range []string{"sandbox_job_events", "audit_logs", "ai_agent_run_events"} {
			var n int64
			if err = p.DB.Raw(fmt.Sprintf("SELECT count(*) FROM %s t WHERE row_to_json(t)::text LIKE ?", table), "%"+secretValue+"%").Scan(&n).Error; err != nil || n != 0 {
				t.Fatalf("secret persisted in %s", table)
			}
		}
		// A repeated sweep cannot duplicate run events or terminal audit records.
		if err = a.SweepRunners(context.Background()); err != nil {
			t.Fatal(err)
		}
		var n int64
		p.DB.Raw("SELECT count(*) FROM audit_logs WHERE action_id='operations.runner_job_terminal' AND resource_id=?", receipt.ID).Scan(&n)
		if n != 1 {
			t.Fatal("terminal audit duplicated")
		}
		if strings.Contains(childOutput.String(), secretValue) {
			t.Fatal("secret leaked in worker logs")
		}
	})
	t.Run("disconnect_no_retry", func(t *testing.T) {
		row := submit(0)
		if err := p.DB.Exec("UPDATE sandbox_runners SET last_heartbeat_at=now()-interval '5 minutes' WHERE id=?", node.RunnerID).Error; err != nil {
			t.Fatal(err)
		}
		if err := a.SweepRunners(context.Background()); err != nil {
			t.Fatal(err)
		}
		got, err := a.SandboxJobs.GetJob(ctx, row.ID)
		if err != nil || got.FailureCategory != protocol.RunnerDisconnected || got.Status != protocol.Failed {
			t.Fatal("disconnect did not fail closed", err)
		}
	})
	t.Run("delete_guard_and_history", func(t *testing.T) {
		const base = "/api/v1/operations/runners/"
		const admin = "dev:tenant-a:user-a:*"
		var nodeIDs, jobIDs []string
		for _, jobStatus := range []string{protocol.Queued, protocol.Running} {
			credential := mint("tenant-a")
			r := post(protocol.DeclarePath, credential, protocol.Declare{Handshake: h, Name: "delete-" + jobStatus, Capacity: 1})
			expect(r, "")
			var ack protocol.Acknowledgement
			if err := json.Unmarshal(r.Data, &ack); err != nil {
				t.Fatal(err)
			}
			row, err := a.SandboxJobs.Create(ctx, protocol.Submit{RunnerID: ack.RunnerID, RunID: runID, InvocationID: newInvocation(), Command: "printf retained"})
			if err != nil {
				t.Fatal(err)
			}
			if jobStatus == protocol.Running {
				expect(post(protocol.ClaimPath, credential, protocol.Claim{Heartbeat: protocol.Heartbeat{Handshake: h, RunnerID: ack.RunnerID}, JobID: row.ID}), "")
			}
			body := map[string]string{"id": ack.RunnerID}
			expect(post(base+"force-offline", admin, body), "")
			expect(post(base+"delete", admin, body), "runner.delete_active_jobs")
			// Rejection must roll back credential revocation, including with a revoked node.
			var revoked bool
			if err := p.DB.Raw("SELECT t.revoked_at IS NOT NULL FROM sandbox_runner_tokens t JOIN sandbox_runners r ON r.token_id=t.id WHERE r.id=?", ack.RunnerID).Scan(&revoked).Error; err != nil || revoked {
				t.Fatalf("delete guard revoked credential: revoked=%v err=%v", revoked, err)
			}
			nodeIDs = append(nodeIDs, ack.RunnerID)
			jobIDs = append(jobIDs, row.ID)
		}
		t.Run("separate_worker_sweep", func(t *testing.T) {
			addr := os.Getenv("AINP_TEST_REDIS_ADDR")
			if addr == "" {
				t.Skip("Redis fixture required for independent worker")
			}
			enabled := true
			path := filepath.Join(t.TempDir(), "state.yaml")
			if err := state.Save(path, &state.State{Installed: true, Redis: state.Redis{Addr: addr}, Jobs: state.Jobs{Enabled: &enabled}}); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestSandboxRunnerWorkerProcess$")
			cmd.Env = append(os.Environ(), "RUNNER_TEST_STATE="+path, "RUNNER_TEST_SCHEMA="+schema)
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				input.Close()
				timer := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
				defer timer.Stop()
				if err := cmd.Wait(); err != nil {
					t.Errorf("worker shutdown: %v", err)
				}
			}()
			deadline := time.Now().Add(20 * time.Second)
			for {
				var pending int64
				if err := p.DB.Raw("SELECT count(*) FROM sandbox_jobs WHERE id IN ? AND status IN ('queued','running')", jobIDs).Scan(&pending).Error; err != nil {
					t.Fatal(err)
				}
				if pending == 0 {
					for i, nodeID := range nodeIDs {
						reply := post(base+"get", admin, map[string]string{"id": nodeID})
						expect(reply, "")
						var detail runners.NodeDetail
						if json.Unmarshal(reply.Data, &detail) != nil || detail.Stats.Total != 1 || detail.Stats.Failed != 1 || detail.Stats.Running+detail.Stats.Queued != 0 {
							t.Fatal("independent worker terminal status missing from refreshed runner stats")
						}
						jobs := post(base+"jobs/list", admin, map[string]any{"runner_id": nodeID, "status": protocol.Failed})
						expect(jobs, "")
						var history struct {
							Total int64                `json:"total"`
							Items []protocol.JobRecord `json:"items"`
						}
						if json.Unmarshal(jobs.Data, &history) != nil || history.Total != 1 || len(history.Items) != 1 ||
							history.Items[0].ID != jobIDs[i] || history.Items[0].Status != protocol.Failed {
							t.Fatal("independent worker terminal status missing from filtered history")
						}
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("independent worker did not sweep both jobs")
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
		// Also exercise the public sweep path when the subprocess fixture is absent.
		if err := a.SweepRunners(context.Background()); err != nil {
			t.Fatal(err)
		}
		for i, nodeID := range nodeIDs {
			job, err := a.SandboxJobs.GetJob(ctx, jobIDs[i])
			if err != nil || job.Status != protocol.Failed || job.FailureCategory != protocol.RunnerDisconnected {
				t.Fatalf("swept job=%+v err=%v", job, err)
			}
			expect(post(base+"delete", admin, map[string]string{"id": nodeID}), "")
			if reply := post(base+"get", admin, map[string]string{"id": nodeID}); reply.Code != errs.CodeNotFound {
				t.Fatal("deleted node still has a detail page")
			}
			r := post(base+"jobs/list", admin, map[string]any{"runner_id": nodeID, "page": 1, "page_size": 20})
			expect(r, "")
			var records struct {
				Items []protocol.JobRecord `json:"items"`
				Total int64                `json:"total"`
			}
			if err := json.Unmarshal(r.Data, &records); err != nil || records.Total != 1 || len(records.Items) != 1 || records.Items[0].ID != jobIDs[i] || records.Items[0].Status != protocol.Failed {
				t.Fatalf("job history lost after deletion: %s err=%v", r.Data, err)
			}
		}
	})

	var invalidAudit int64
	if err := p.DB.Raw("SELECT count(*) FROM audit_logs WHERE action_id='operations.runner_job_terminal' AND (result NOT IN ('success','failure') OR request_id='' OR agent_run_id IS NULL OR tool_invocation_id IS NULL)").Scan(&invalidAudit).Error; err != nil || invalidAudit != 0 {
		t.Fatalf("invalid job terminal audit metadata count=%d err=%v", invalidAudit, err)
	}

}

func TestSandboxJobsWorkerProcess(t *testing.T) {
	path := os.Getenv("SANDBOX_JOB_TEST_STATE")
	if path == "" {
		t.Skip("subprocess only")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+os.Getenv("SANDBOX_JOB_TEST_SCHEMA"), t.TempDir())
	cfg.StateFile = path
	cfg.Jobs.ShutdownTimeout = "1s"
	cfg.Outbox.ShutdownTimeout = "1s"
	disabled := false
	cfg.Database.AutoMigrate = &disabled
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, err := host.OpenWorker(ctx, cfg, job.WorkerProfile{Concurrency: 1, Queues: map[string]int{job.QueueAI: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	sandboxEnvDefinition(t, worker.Platform)
	actor := auth.WithContext(ctx, &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "user-a", AgentRunID: os.Getenv("SANDBOX_JOB_TEST_RUN"), SessionID: "test", AuthVersion: 1})
	receipt, err := worker.Platform.App.SandboxJobs.Create(actor, protocol.Submit{RunnerID: os.Getenv("SANDBOX_JOB_TEST_RUNNER"), RunID: os.Getenv("SANDBOX_JOB_TEST_RUN"), InvocationID: os.Getenv("SANDBOX_JOB_TEST_INVOCATION"), Command: "printf test", Workdir: "reports/日报"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(receipt)
	if err = os.WriteFile(os.Getenv("SANDBOX_JOB_TEST_RECEIPT"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	go func() { io.Copy(io.Discard, os.Stdin); cancel() }()
	if err = worker.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSandboxJobRecordWire(t *testing.T) {
	const value = "  hi\r\n\x00\t世界\n"
	row := runners.Job{
		Receipt:     protocol.Receipt{ID: "job", Stdout: "[REDACTED]"},
		CommandFull: []byte(value), StdoutFull: []byte(value), StderrFull: []byte(value),
		PayloadCipher: "private-payload", PendingCipher: "pending",
	}
	for _, runtime := range []any{row, row.Receipt} {
		body, err := json.Marshal(runtime)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(body, &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"command_full", "stdout_full", "stderr_full", "env", "payload_cipher", "pending_cipher"} {
			if _, exists := fields[key]; exists {
				t.Fatalf("runtime exposed %s", key)
			}
		}
	}
	record := protocol.JobRecord{Receipt: row.Receipt, CommandFull: value, StdoutFull: strings.Repeat(value, 10000), StderrFull: value, CommandAvailable: true}
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var got protocol.JobRecord
	if json.Unmarshal(body, &got) != nil || got.CommandFull != value || got.StdoutFull != record.StdoutFull || got.StderrFull != value || got.Stdout != "[REDACTED]" {
		t.Fatal("management JSON round-trip changed content")
	}
}
