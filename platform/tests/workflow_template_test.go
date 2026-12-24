package tests

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowTemplateArguments(t *testing.T) {
	input := json.RawMessage(`{"n":9007199254740993,"ok":true,"empty":null,"obj":{"path":"${$input/n}"}}`)
	for _, kind := range []string{"action", "connector.call", "agent", "script", "image.generate", "video.generate", "ai.web_search", "ai.web_read"} {
		t.Run(kind, func(t *testing.T) {
			args := map[string]any{
				"mixed":      "单号${$input/n}/${$input/ok}:${$input/empty}",
				"nested":     []any{"${$input/n}", "${$input/empty}", map[string]any{"v": "${$input/obj}"}},
				"overridden": "${$input/missing}",
			}
			n := wf.Node{Type: kind, Config: map[string]any{"arguments": args, "mapping": map[string]any{"overridden": "$input/ok"}}}
			got, err := wf.Arguments(n, input, nil)
			const want = `{"mixed":"单号9007199254740993/true:","nested":[9007199254740993,null,{"v":{"path":"${$input/n}"}}],"overridden":true}`
			if err != nil || string(got) != want || args["nested"].([]any)[0] != "${$input/n}" {
				t.Fatal(string(got), err, args)
			}
			for _, text := range []string{"x${$input/obj}", "x${$input/missing}"} {
				args["mixed"] = text
				if _, err := wf.Arguments(n, input, nil); err == nil {
					t.Fatal("expected an error for", text)
				}
			}
		})
	}
	n := wf.Node{Type: "script", Config: map[string]any{"source": "echo ${HOME}", "arguments": map[string]any{"value": "${HOME}"}}}
	if got, err := wf.Arguments(n, nil, nil); err != nil || string(got) != `{"value":"${HOME}"}` {
		t.Fatal(string(got), err)
	}
}

func TestWorkflowTemplateScopeAndNull(t *testing.T) {
	n := wf.Node{Type: "action", Config: map[string]any{"arguments": map[string]any{
		"description": "由工作流批量更新-测试${$item/id}-${$index}",
	}}}
	scope := &wf.ItemScope{Item: json.RawMessage(`{"id":42}`), Index: 3}
	if got, err := wf.Arguments(n, nil, nil, scope); err != nil || string(got) != `{"description":"由工作流批量更新-测试42-3"}` {
		t.Fatal(string(got), err)
	}
	n.Config["arguments"] = map[string]any{"v": "x${$nodes/optional/value}"}
	if got, err := wf.Arguments(n, nil, nil, scope); err != nil || string(got) != `{"v":"x"}` {
		t.Fatal(string(got), err)
	}
	if _, err := wf.Arguments(n, nil, wf.Outputs{"optional": "{}"}, scope); err == nil {
		t.Fatal("missing fields on an executed node must not be treated as skipped")
	}
	run := wf.NewRunOutputs(accountBranchGraph())
	run.Record("accounts", `{"total":3}`)
	b := run.Bindings("end", "zh-CN")
	n.Config["arguments"] = map[string]any{"x": "${$nodes/accounts/total}:${$nodes/detail/id}", "y": "${$nodes/detail/id}"}
	got, err := b.Arguments(n, nil, nil)
	if err != nil || string(got) != `{"x":"3:","y":null}` || !slices.Equal(b.SkippedSources(), []string{"$nodes/detail/id"}) {
		t.Fatal(string(got), err, b.SkippedSources())
	}
	for _, body := range []string{"x${$input/n}", "x${$nodes/detail/id}"} {
		if _, err := b.HTTPConfig(map[string]any{"body": body}, json.RawMessage(`{"n":null}`), nil); err == nil {
			t.Fatal("HTTP must reject null in partial interpolation", body)
		}
	}
	c, err := b.HTTPConfig(map[string]any{"body": "${$input/n}", "credential_name": "${$input/n}"}, json.RawMessage(`{"n":null}`), nil)
	if err != nil || c.Body != nil || c.CredentialName != "${$input/n}" {
		t.Fatal(c, err)
	}
}

func TestWorkflowTemplateBranch(t *testing.T) {
	input := json.RawMessage(`{"flag":true,"label":"数量3","n":3,"obj":{"path":"$input/n"}}`)
	for _, config := range []map[string]any{
		{"condition": "${$input/flag}"},
		{"condition": "$input/flag"},
		{"rules": []any{
			map[string]any{"left": "$input/label", "operator": "eq", "right": "数量${$input/n}"},
			map[string]any{"left": "$input/obj", "operator": "eq", "right": "${$input/obj}"},
			map[string]any{"left": "$input/n", "operator": "eq", "right": map[string]any{"path": "$input/n"}},
		}},
	} {
		n := wf.Node{ID: "gate", Type: "branch", Config: config}
		if got, err := wf.EvaluateBranch(n, input, nil, "zh-CN"); err != nil || !got.Result {
			t.Fatal(got, err)
		}
	}
}

func TestWorkflowTemplateCompile(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	registry := new(wf.Registry)
	if err := wf.RegisterBuiltins(registry); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		idx    int
		config map[string]any
		field  string
	}{
		{1, map[string]any{"arguments": map[string]any{"text": []any{"前缀${$nodes/detail/id}"}}}, "arguments.text[0]"},
		{1, map[string]any{"arguments": map[string]any{"text": "${$item/id}"}}, "arguments.text"},
		{2, map[string]any{"rules": []any{map[string]any{"left": "$input/a", "operator": "eq", "right": "${$index}"}}}, "rules[0].right"},
		{2, map[string]any{"condition": "${$nodes/detail/flag}"}, "condition"},
		{2, map[string]any{"condition": "${$nodes/accounts/ok}"}, ""},
	} {
		graph := accountBranchGraph()
		if tc.idx == 1 {
			tc.config["action_id"] = "demo.echo"
		}
		graph.Nodes[tc.idx].Config = tc.config
		_, err := workflowgraph.Compile(context.Background(), graph, registry, nil, nil)
		if (err == nil) != (tc.field == "") || err != nil && (!strings.Contains(err.Error(), tc.field) || !strings.Contains(err.Error(), "字段")) {
			t.Fatalf("%s: %v", tc.field, err)
		}
	}
	script := accountBranchGraph()
	script.Nodes[1].Type = "script"
	script.Nodes[1].Config = map[string]any{"source": "echo ${HOME}", "language": "node"}
	script.Sandbox = &wf.SandboxGrant{Nodes: []string{"accounts"}}
	if _, err := workflowgraph.Compile(context.Background(), script, registry, nil, nil); err != nil {
		t.Fatalf("script source interpreted as a template: %v", err)
	}
	for _, path := range []string{"$nodes/start/value", "$item/id", "$nodes/detail/id"} {
		http := accountBranchGraph()
		http.Nodes, http.Edges = http.Nodes[:2], http.Edges[:1]
		http.Nodes[1].Type = "http"
		http.Nodes[1].Config = map[string]any{"url": "https://example.org", "method": "GET", "query": map[string]any{"v": "x${" + path + "}"}}
		_, err := workflowgraph.Compile(context.Background(), http, registry, nil, nil)
		if (err == nil) != (path == "$nodes/start/value") || err != nil && !strings.Contains(err.Error(), path) {
			t.Fatalf("http %s: %v", path, err)
		}
	}
	g, r := iterationGraph(t)
	config := g.Nodes[2].Config["graph"].(map[string]any)["nodes"].([]any)[0].(map[string]any)["config"].(map[string]any)
	for _, path := range []string{"$item/id", "$index", "$input/name", "$nodes/accounts/total"} {
		config["arguments"] = map[string]any{"text": "x${" + path + "}"}
		_, err := workflowgraph.Compile(context.Background(), g, r, nil, nil)
		if (err == nil) != (path == "$item/id" || path == "$index") {
			t.Fatalf("body %s: %v", path, err)
		}
	}
}

func TestWorkflowTemplateDebugWorkers(t *testing.T) {
	invoke := accountWorker(t)
	const code = "debug-template"
	graph := accountBranchGraph()
	graph.Nodes = graph.Nodes[:2]
	graph.Edges = graph.Edges[:1]
	graph.Nodes[1].Config = map[string]any{
		"action_id": "system.account_list",
		"arguments": map[string]any{"keyword": "${$input/first}${$nodes/start/last}"},
	}
	invoke("create", map[string]any{"code": code, "name": code, "graph_json": graph})
	for _, verb := range []string{"draft_run", "node_debug"} {
		req := map[string]any{"code": code, "revision": 1, "input": map[string]string{"first": "al", "last": "ice"}}
		if verb == "node_debug" {
			req["node_id"] = "accounts"
			req["upstream"] = map[string]any{"start": map[string]string{"last": "ice"}}
			req["input"] = map[string]string{"first": "al", "last": "unused"}
		}
		run := invoke(verb, req).(studio.WorkflowRun)
		for deadline := time.Now().Add(25 * time.Second); run.FinishedAt == nil && time.Now().Before(deadline); {
			time.Sleep(100 * time.Millisecond)
			run = invoke("run_get", studio.RunRequest{RunID: run.ID}).(studio.WorkflowRun)
		}
		rows := invoke("node_run_list", map[string]any{"run_id": run.ID}).(pagination.Result[studio.WorkflowNodeRun]).Items
		index := slices.IndexFunc(rows, func(row studio.WorkflowNodeRun) bool { return row.NodeID == "accounts" })
		var args struct{ Keyword string }
		if run.Status != studio.Succeeded || index < 0 || json.Unmarshal(rows[index].InputJSON, &args) != nil || args.Keyword != "alice" {
			t.Fatalf("%s: %+v, %+v", verb, run, rows)
		}
	}
}

func TestWorkflowTemplateMultilinePrompt(t *testing.T) {
	r := new(wf.Registry)
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"image.generate", "video.generate"} {
		var found bool
		for _, n := range r.List() {
			if n.ID != id {
				continue
			}
			found = true
			var schema struct {
				Properties struct {
					Arguments struct {
						Properties struct {
							Prompt struct {
								MaxLength int  `json:"maxLength"`
								Multiline bool `json:"x-ainp-multiline"`
							} `json:"prompt"`
						} `json:"properties"`
					} `json:"arguments"`
				} `json:"properties"`
			}
			if err := json.Unmarshal(n.ConfigSchema, &schema); err != nil {
				t.Fatal(err)
			}
			prompt := schema.Properties.Arguments.Properties.Prompt
			if !prompt.Multiline || prompt.MaxLength != 16000 {
				t.Fatalf("%s prompt schema: %+v", id, prompt)
			}
		}
		if !found {
			t.Fatal(id, "not registered")
		}
	}
	prompt := "第一段：你好，世界。\n\n  第二段缩进 ${$item/id}\n第三段 ${$index} 结束"
	n := wf.Node{Type: "video.generate", Config: map[string]any{"arguments": map[string]any{"prompt": prompt}}}
	scope := &wf.ItemScope{Item: json.RawMessage(`{"id":42}`), Index: 3}
	got, err := wf.Arguments(n, nil, nil, scope)
	if err != nil {
		t.Fatal(err)
	}
	var args struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(got, &args); err != nil {
		t.Fatal(err)
	}
	if args.Prompt != "第一段：你好，世界。\n\n  第二段缩进 42\n第三段 3 结束" {
		t.Fatalf("paragraphs lost: %q", args.Prompt)
	}
	n.Config["arguments"] = map[string]any{"prompt": "固定文本\n\n第二段"}
	if got, err := wf.Arguments(n, nil, nil); err != nil || string(got) != `{"prompt":"固定文本\n\n第二段"}` {
		t.Fatal(string(got), err)
	}
	n.Config["arguments"] = map[string]any{"prompt": "${$item/id}"}
	if got, err := wf.Arguments(n, nil, nil, scope); err != nil || string(got) != `{"prompt":42}` {
		t.Fatal(string(got), err)
	}
}

func TestActionSchemaMultilineMarker(t *testing.T) {
	type dto struct {
		Prompt string `json:"prompt" validate:"omitempty,max=16000" x-ainp-multiline:"true"`
		Plain  string `json:"plain" validate:"omitempty"`
	}
	var schema struct {
		Properties map[string]struct {
			MaxLength int  `json:"maxLength"`
			Multiline bool `json:"x-ainp-multiline"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(action.SchemaFor[dto](), &schema); err != nil {
		t.Fatal(err)
	}
	if !schema.Properties["prompt"].Multiline || schema.Properties["prompt"].MaxLength != 16000 || schema.Properties["plain"].Multiline {
		t.Fatalf("%+v", schema.Properties)
	}
}
