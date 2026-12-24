package tests

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/state"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/system/access/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowSandboxJailAcrossProcesses(t *testing.T) {
	bin, redis := os.Getenv("AINP_TEST_SANDBOX_RUNNER_BIN_DIR"), os.Getenv("AINP_TEST_REDIS_ADDR")
	if bin == "" || redis == "" {
		t.Skip("requires sandbox runner binary and Redis")
	}
	enabled := true
	f := newSandboxExecFixture(t, func(c *config.Config) {
		c.Redis.Addr = redis
		c.Jobs.Enabled = &enabled
		c.Outbox.Enabled = &enabled
		c.SandboxRunner.LeaseTTL = 30 * time.Second
	})
	rootfs := os.Getenv("AINP_TEST_ROOTFS")
	if rootfs == "" {
		rootfs = filepath.Join(t.TempDir(), "rootfs")
		build := exec.Command("sh", "../../scripts/deployment/build-sandbox-rootfs.sh", rootfs)
		if err := build.Run(); err != nil {
			t.Fatalf("provision jail rootfs: %v", err)
		}
	}

	const pySource = `import json, os, urllib.request
from ainp_io import arguments, input
assert arguments is input and arguments == json.loads(os.environ["AINP_INPUT_JSON"])
assert arguments["mixed"] == "input:run-api-ok" and arguments["value"] == "run-api-ok"
base = os.environ["AINP_API_BASE_URL"]
headers = {"Authorization": "Bearer " + os.environ["AINP_TOKEN"], "Content-Type": "application/json"}
with urllib.request.urlopen(urllib.request.Request(base + "actions", headers=headers), timeout=8) as response:
    catalog = json.load(response)
    assert catalog["code"] == 0
    actions = {item["id"]: item["input_schema"] for item in catalog["data"]["items"]}
    assert "system.role_create" not in actions
for action_id in ("system.role_list", "workflow.list"):
    assert "page_size" in actions[action_id]["properties"]
    request = urllib.request.Request(base + "actions/" + action_id, b"{}", headers)
    with urllib.request.urlopen(request, timeout=8) as response:
        assert json.load(response)["code"] == 0
print(json.dumps({"value": json.loads(os.environ["AINP_INPUT_JSON"])["value"], "credential": os.environ["AINP_TOKEN"]}))`
	const jsSource = `const data = JSON.parse(process.env.AINP_INPUT_JSON);
const { arguments: args, input, emit } = require('ainp_io');
if (args !== input || args.fromPython !== data.fromPython || args.mixed !== 'py:' + args.fromPython) throw Error('script input');
emit({result:data.fromPython})`
	node := func(id, kind string, config map[string]any) map[string]any {
		return map[string]any{"id": id, "type": kind, "config": config, "position": map[string]int{"x": 0, "y": 0}}
	}
	script := func(id, lang, source, key, path string) map[string]any {
		config := map[string]any{"runner_name": "workflow-jail", "language": lang, "source": source, "mapping": map[string]string{key: path}, "timeout_seconds": 40}
		if id == "py" {
			config["labels"] = []string{"python", "node"}
			config["arguments"] = map[string]any{"mixed": "input:${$input/value}", "value": "overridden"}
			config["output_schema"] = map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}, "required": []string{"value"}}
		} else if id == "js" {
			config["arguments"] = map[string]any{"mixed": "py:${$nodes/py/value}"}
			config["output_schema"] = map[string]any{"type": "object", "properties": map[string]any{"result": map[string]any{"type": "string"}}, "required": []string{"result"}}
		}
		return node(id, "script", config)
	}
	graph := map[string]any{"schema_version": 1, "nodes": []any{node("start", "trigger.manual", map[string]any{}), script("py", "python", pySource, "value", "$input/value"), script("js", "node", jsSource, "fromPython", "$nodes/py/value")}, "edges": []map[string]string{{"source": "start", "target": "py"}, {"source": "py", "target": "js"}}, "sandbox": map[string]any{"nodes": []string{"py", "js"}, "actions": []string{"system.role_list"}}}
	// The authenticated manual trigger (user-a) is distinct from the owner.
	for _, row := range []any{
		&model.TenantAccount{ID: "admin-owner", TenantID: "tenant-a", Username: "workflow-admin", AuthVersion: 5},
		&model.Role{ID: "owner-role", TenantID: "tenant-a", Code: "admin", Name: "Admin", IsBuiltin: true},
		&model.AccountRole{ID: "admin-binding", TenantID: "tenant-a", AccountID: "admin-owner", RoleID: "owner-role"},
	} {
		if err := f.fresh().Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	const admin = "dev:tenant-a:admin-owner:*"
	r := f.post("/api/v1/workflows/create", admin, map[string]any{"code": "run-script", "name": "run-script", "enabled": true, "graph_json": graph})
	var w studio.Detail
	if r.Code != 0 || json.Unmarshal(r.Data, &w) != nil {
		t.Fatalf("create: %s", r.Key)
	}
	f.expect(f.post("/api/v1/workflows/publish", admin, map[string]any{"code": w.Code, "revision": w.Revision}), "")
	runner := exec.Command(filepath.Join(bin, "ainp-sandbox-runner"), "-backend", "jail", "-name", "workflow-jail", "--labels", " python,node,python ")
	runner.Env = []string{"PATH=" + os.Getenv("PATH"), "AINP_SANDBOX_API_BASE=" + f.server.URL, "AINP_SANDBOX_RUNNER_TOKEN=" + f.secret, "AINP_SANDBOX_ROOTFS_DIR=" + rootfs, "AINP_SANDBOX_STATE_DIR=" + filepath.Join(t.TempDir(), "runner")}
	runner.Stderr = os.Stderr
	if err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runner.Process.Kill(); runner.Wait() })
	waitSandboxStub(t, func() bool {
		nodes, err := f.platform.App.RunnerDirectory.OnlineRunners(f.ownerCtx, "tenant-a")
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range nodes {
			if n.Name == "workflow-jail" && strings.Join(n.Labels, ",") == "python,node" {
				return true
			}
		}
		return false
	})
	statePath := filepath.Join(t.TempDir(), "state.yaml")
	if err := state.Save(statePath, &state.State{Installed: true, Redis: state.Redis{Addr: redis}, Jobs: state.Jobs{Enabled: &enabled}}); err != nil {
		t.Fatal(err)
	}
	worker := exec.Command(os.Args[0], "-test.run=^TestWorkflowSandboxWorkerProcess$")
	worker.Env = append(os.Environ(), "WORKFLOW_SANDBOX_STATE="+statePath, "WORKFLOW_SANDBOX_SCHEMA="+f.schema, "WORKFLOW_SANDBOX_API="+f.server.URL)
	stdin, err := worker.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		timer := time.AfterFunc(10*time.Second, func() { worker.Process.Kill() })
		defer timer.Stop()
		if err := worker.Wait(); err != nil {
			t.Errorf("worker: %v", err)
		}
	})
	if r := f.post("/api/v1/workflows/run", "dev:tenant-a:limited:workflow.run", map[string]string{"code": w.Code}); r.Code != errs.CodeForbidden {
		t.Fatalf("manual trigger without script grant: %s", r.Key)
	}
	token := workflowOwnerToken(t, f)
	r = f.post("/api/v1/workflows/run", token, map[string]any{"code": w.Code, "input": map[string]any{"value": "run-api-ok"}})
	var started studio.WorkflowRun
	if r.Code != 0 || json.Unmarshal(r.Data, &started) != nil {
		t.Fatalf("start: %s", r.Key)
	}
	until := time.Now().Add(90 * time.Second)
	for time.Now().Before(until) {
		var run studio.WorkflowRun
		if err := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx).First(&run, "id=?", started.ID).Error; err != nil {
			t.Fatal(err)
		}
		if run.Status == studio.Failed {
			t.Fatalf("workflow failed: %s", run.Error)
		}
		if run.Status == studio.Succeeded {
			var output map[string]map[string]string
			if json.Unmarshal(run.OutputJSON, &output) != nil || output["js"]["result"] != "run-api-ok" {
				t.Fatalf("unexpected script output")
			}
			var count int64
			err := f.fresh().Raw("SELECT count(*) FROM sandbox_jobs j JOIN workflow_node_runs n ON n.tenant_id=j.tenant_id AND n.id=j.node_run_id AND n.run_id=j.workflow_run_id WHERE j.workflow_run_id=? AND n.node_id IN ('py','js') AND j.status='completed' AND j.exit_code=0 AND (n.node_id='js' OR n.output_json->>'credential'='[REDACTED]') AND j.run_id IS NULL AND j.forwarded_sequence=j.event_sequence", run.ID).Scan(&count).Error
			if err != nil {
				t.Fatal(err)
			}
			if count == 2 {
				var runnerID string
				if err := f.fresh().Raw("SELECT runner_id FROM sandbox_jobs WHERE workflow_run_id=? LIMIT 1", run.ID).Scan(&runnerID).Error; err != nil {
					t.Fatal(err)
				}
				jobs := f.post("/api/v1/operations/runners/jobs/list", "dev:tenant-a:user-a:operations.runner_job_list", map[string]any{"runner_id": runnerID, "page": 1, "page_size": 20})
				var records struct {
					Items []protocol.JobRecord `json:"items"`
				}
				if jobs.Code != 0 || json.Unmarshal(jobs.Data, &records) != nil || len(records.Items) != 2 {
					t.Fatal("missing workflow job records")
				}
				for _, record := range records.Items {
					wantSource, wantLanguage := pySource, "python"
					if record.NodeID == "js" {
						wantSource, wantLanguage = jsSource, "javascript"
					}
					if w.Name == "" || record.WorkflowName != w.Name || record.ScriptKind != "workflow_source" || !record.SourceAvailable || record.ScriptSource != wantSource || record.ScriptLanguage != wantLanguage || record.VersionID != run.VersionID || record.WorkflowRunID != run.ID || record.TriggerSource != "manual" || !record.CommandAvailable || !strings.Contains(record.CommandFull, "AINP_INPUT_JSON=") {
						t.Fatal("workflow source, command or trace mismatch")
					}
					if record.NodeID == "py" && (!strings.Contains(record.Stdout, "[REDACTED]") || strings.Contains(record.StdoutFull, "[REDACTED]") || len(record.StdoutFull) <= len(record.Stdout)) {
						t.Fatal("workflow raw and live output paths diverged")
					}
				}
				var audited int64
				if err := f.fresh().Raw("SELECT count(*) FROM audit_logs WHERE workflow_run_id=? AND resource_type='workflow_run' AND actor_id=? AND on_behalf_of='user-a' AND action_id IN ('operations.run_token_issued','operations.run_token_invalidated')", run.ID, run.ID).Scan(&audited).Error; err != nil || audited != 2 {
					t.Fatalf("wrong manual trigger on root token audits: %d %v", audited, err)
				}
				for _, tc := range []struct {
					code, source, summary string
					seconds               int
				}{
					{"script-schema", `print('{"total":"wrong"}')`, "output_schema", 20},
					{"script-exit", "raise SystemExit(7)", "执行失败", 20},
					{"script-timeout", "import time; time.sleep(60)", "超时", 2},
					{"script-unmatched", "print(1)", "missing", 20},
				} {
					step := script("failed", "python", tc.source, "value", "$input/value")
					step["config"].(map[string]any)["timeout_seconds"] = tc.seconds
					if tc.code == "script-schema" {
						step["config"].(map[string]any)["output_schema"] = map[string]any{"type": "object", "properties": map[string]any{"total": map[string]any{"type": "integer"}}, "required": []string{"total"}}
					}
					if tc.code == "script-unmatched" {
						step["config"].(map[string]any)["labels"] = []string{"python", "missing"}
					}
					graph["nodes"] = []any{node("start", "trigger.manual", map[string]any{}), step}
					graph["edges"] = []map[string]string{{"source": "start", "target": "failed"}}
					graph["sandbox"] = map[string]any{"nodes": []string{"failed"}, "actions": []string{}}
					f.expect(f.post("/api/v1/workflows/create", admin, map[string]any{"code": tc.code, "name": tc.code, "enabled": true, "graph_json": graph}), "")
					f.expect(f.post("/api/v1/workflows/publish", admin, map[string]any{"code": tc.code, "revision": 1}), "")
					result := f.post("/api/v1/workflows/run", token, map[string]any{"code": tc.code, "input": map[string]int{"value": 1}})
					f.expect(result, "")
					var failed studio.WorkflowRun
					if err := json.Unmarshal(result.Data, &failed); err != nil {
						t.Fatal(err)
					}
					waitSandboxStub(t, func() bool {
						var nodeRun studio.WorkflowNodeRun
						db := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx)
						return db.Where("run_id=? AND node_id=?", failed.ID, "failed").First(&nodeRun).Error == nil && nodeRun.Status == studio.Failed && strings.Contains(nodeRun.Error, tc.summary)
					})
					if tc.code == "script-unmatched" {
						var jobs int64
						if err := f.fresh().Raw("SELECT count(*) FROM sandbox_jobs WHERE workflow_run_id=?", failed.ID).Scan(&jobs).Error; err != nil || jobs != 0 {
							t.Fatalf("unmatched script enqueued jobs=%d err=%v", jobs, err)
						}
					}
				}
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("workflow or sandbox event delivery timed out")
}

func TestWorkflowSandboxWorkerProcess(t *testing.T) {
	statePath := os.Getenv("WORKFLOW_SANDBOX_STATE")
	if statePath == "" {
		t.Skip("worker subprocess only")
	}
	cfg := hostTestConfig(os.Getenv("AINP_TEST_DATABASE_DSN")+" search_path="+os.Getenv("WORKFLOW_SANDBOX_SCHEMA"), t.TempDir())
	cfg.StateFile = statePath
	cfg.MCP.BaseURL = os.Getenv("WORKFLOW_SANDBOX_API")
	enabled, disabled := true, false
	cfg.Outbox.Enabled = &enabled
	cfg.Outbox.PollInterval = "100ms"
	cfg.Database.AutoMigrate = &disabled
	cfg.Jobs.ShutdownTimeout = "1s"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w, err := host.OpenWorker(ctx, cfg, job.WorkerProfile{Concurrency: 2, Queues: map[string]int{job.QueueDefault: 1, job.QueueAI: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	go func() { io.Copy(io.Discard, os.Stdin); cancel() }()
	if err := w.Run(ctx); err != nil {
		t.Fatal(err)
	}
}
