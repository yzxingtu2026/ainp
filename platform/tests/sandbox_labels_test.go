package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/sandboxexec"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

type labelDirectory struct {
	protocol.Dispatcher
	online  []protocol.OnlineRunner
	submits []protocol.Submit
}

func (d *labelDirectory) OnlineRunners(_ context.Context, tenant string) ([]protocol.OnlineRunner, error) {
	if tenant != "tenant-a" {
		return nil, nil
	}
	return d.online, nil
}

func (d *labelDirectory) Create(_ context.Context, req protocol.Submit) (protocol.Receipt, error) {
	d.submits = append(d.submits, req)
	return protocol.Receipt{ID: "job"}, nil
}

func TestSandboxRunnerLabelSelection(t *testing.T) {
	nodes := []protocol.OnlineRunner{
		{ID: "c", Name: "gpu", Labels: []string{"cuda", "web"}},
		{ID: "a", Name: "plain"},
		{ID: "b", Name: "gpu", Labels: []string{"cuda"}},
	}
	for _, tc := range []struct {
		name string
		want []string
		id   string
	}{
		{"", nil, "a"}, {"gpu", nil, "b"}, {"", []string{"cuda", "cuda"}, "b"},
		{"gpu", []string{"web", "cuda"}, "c"}, {"plain", []string{"cuda"}, ""},
		{"GPU", nil, ""}, {"", []string{"CUDA"}, ""}, {"", []string{"cuda", "missing"}, ""},
	} {
		if id := protocol.SelectRunner(nodes, tc.name, tc.want); id != tc.id {
			t.Fatalf("name=%q labels=%v got %q, want %q", tc.name, tc.want, id, tc.id)
		}
	}
	if nodes[0].ID != "c" {
		t.Fatal("mutated directory order")
	}
}

func TestSandboxExecLabels(t *testing.T) {
	d := &labelDirectory{online: []protocol.OnlineRunner{
		{ID: "b", Name: "private", Labels: []string{"web", "cuda12.4.1", "web"}},
		{ID: "a"},
	}}
	slot := sandboxexec.New(d, d, 0, 0)
	ctx := auth.WithContext(context.Background(), &auth.Context{Authenticated: true, TenantID: "tenant-a", PrincipalID: "owner", ClientSurface: auth.TenantConsoleSurface, AgentRunID: "run", ToolInvocationID: "inv"})
	ctx = aitool.WithScopeID(ctx, "scope")
	scope := aitool.RuntimeScope{TenantID: "tenant-a", PrincipalID: "owner", AgentRunID: "run"}
	def := slot.Definition()
	projected, ok, err := slot.Project(ctx, scope, def)
	if err != nil || !ok || !strings.Contains(projected.DescriptionForLLM, `["cuda12.4.1","web"]`) || strings.Contains(projected.DescriptionForLLM, "private") || strings.Contains(def.DescriptionForLLM, "cuda12.4.1") {
		t.Fatalf("bad dynamic projection: %s %v", projected.DescriptionForLLM, err)
	}
	for _, tc := range []struct{ args, id, category string }{
		{`{"command":"pwd","labels":["cuda12.4.1"]}`, "b", ""},
		{`{"command":"pwd"}`, "a", ""},
		{`{"command":"pwd","labels":[]}`, "a", ""},
		{`{"command":"pwd","labels":["web","missing"]}`, "", "runner_unavailable"},
		{`{"command":"pwd","labels":["` + strings.Repeat("字", 65) + `"]}`, "", "invalid_request"},
	} {
		before := len(d.submits)
		result, err := slot.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(tc.args))
		if err != nil || result.ErrorCategory != tc.category {
			t.Fatalf("%s: %+v %v", tc.args, result, err)
		}
		if tc.id == "" {
			if result.Status != aitool.ResultStatusFailed || len(d.submits) != before || tc.category == "runner_unavailable" && !strings.Contains(result.Summary, "[web missing]") {
				t.Fatalf("unexpected dispatch or missing guidance: %+v", result)
			}
		} else if len(d.submits) != before+1 || d.submits[before].RunnerID != tc.id || d.submits[before].InvocationID != "inv" {
			t.Fatalf("wrong submission: %+v", d.submits)
		}
	}
	d.online = nil
	if _, visible, err := slot.Project(ctx, scope, def); err != nil || visible {
		t.Fatal("offline projection")
	}
}

func TestSandboxLabelSchemasAndCatalog(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	a.RunnerDirectory = &labelDirectory{online: []protocol.OnlineRunner{{ID: "private", Name: "gpu", Capacity: 9, Labels: []string{"cuda"}}, {Name: "plain"}}}
	query := func(tenant, lang string) studio.Catalog {
		t.Helper()
		ctx := i18n.WithLang(workflowActor(tenant, "workflow.node_catalog"), lang)
		v, err := a.Actions.Invoke(ctx, "workflow.node_catalog", nil)
		if err != nil {
			t.Fatal(err)
		}
		return v.(studio.Catalog)
	}
	for lang, title := range map[string]string{"zh-CN": "运行器标签", "en": "Runner labels"} {
		c := query("tenant-a", lang)
		options, err := json.Marshal(c.Runners)
		if err != nil || string(options) != `[{"name":"gpu","labels":["cuda"]},{"name":"plain","labels":[]}]` {
			t.Fatalf("unexpected directory projection: %s %v", options, err)
		}
		found := false
		for _, node := range c.NodeTypes {
			if node.ID == "script" {
				found = strings.Contains(string(node.ConfigSchema), `"title":"`+title+`"`) && !strings.Contains(string(node.ConfigSchema), "x-ainp-title-key")
			}
		}
		if !found {
			t.Fatalf("missing localized script labels: %s", lang)
		}
	}
	if len(query("tenant-b", "en").Runners) != 0 {
		t.Fatal("cross-tenant runner options")
	}
	schema := sandboxexec.New(nil, nil, 0, 0).Definition().InputSchema
	for _, tc := range []struct {
		labels []any
		valid  bool
	}{
		{[]any{}, true}, {[]any{strings.Repeat("字", 64)}, true}, {[]any{strings.Repeat("字", 65)}, false},
		{[]any{""}, false}, {[]any{123}, false}, {stringsToLabelValues(32), true}, {stringsToLabelValues(33), false},
	} {
		args, _ := json.Marshal(map[string]any{"command": "pwd", "labels": tc.labels})
		toolErr := aitool.ValidateArguments(schema, args)
		nodeErr := a.WorkflowNodes.ValidateConfig("script", map[string]any{"language": "python", "source": "print(1)", "runner_name": "gpu", "labels": tc.labels})
		if (toolErr == nil) != tc.valid || (nodeErr == nil) != tc.valid {
			t.Fatalf("labels=%v tool=%v node=%v", tc.labels, toolErr, nodeErr)
		}
	}
}

func stringsToLabelValues(n int) []any {
	v := make([]any, n)
	for i := range v {
		v[i] = "a"
	}
	return v
}

func TestSandboxExecLabelDispatchPostgres(t *testing.T) {
	f := newSandboxExecFixture(t)
	const admin = "dev:tenant-a:user-a:*"
	const base = "/api/v1/operations/runners/tokens/"
	create := f.post(base+"create", admin, map[string]string{"name": "gpu"})
	f.expect(create, "")
	var credential struct {
		ID    string
		Token string
	}
	if json.Unmarshal(create.Data, &credential) != nil || credential.ID == "" {
		t.Fatal("missing credential id")
	}
	issue := f.post(base+"issue", admin, map[string]string{"id": credential.ID})
	f.expect(issue, "")
	if json.Unmarshal(issue.Data, &credential) != nil || credential.Token == "" {
		t.Fatal("missing runner credential")
	}
	declare := f.post(protocol.DeclarePath, credential.Token, protocol.Declare{Handshake: f.hb.Handshake, Name: "gpu", Capacity: 1, Labels: []string{"cuda12.4.1"}})
	f.expect(declare, "")
	var ack protocol.Acknowledgement
	if json.Unmarshal(declare.Data, &ack) != nil || ack.RunnerID == "" || ack.RunnerID == f.node.RunnerID {
		t.Fatal("missing second runner")
	}
	run, _ := f.startExecRun(t, aitool.PermissionAuto, "call-exec-label", `{"command":"pwd","labels":["cuda12.4.1"]}`)
	var runners []string
	if err := f.fresh().Raw("SELECT runner_id FROM sandbox_jobs WHERE run_id=?", run.ID).Scan(&runners).Error; err != nil || len(runners) != 1 || runners[0] != ack.RunnerID {
		t.Fatalf("expected exactly one dispatch to gpu, got %v: %v", runners, err)
	}
}
