package tests

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowScriptBindings(t *testing.T) {
	const batch = `{"operations":[
 {"op":"add_node","alias":"start","type":"trigger.manual"},
 {"op":"add_node","alias":"calc","type":"script","config":{"language":"python","source":"# ${$nodes/not_source/x}\nfrom ainp_io import arguments, emit\nemit({'total': arguments['a'] + arguments['b']})","arguments":{"b":"${$nodes/shadowed/x}","text":"${HOME} + ${$nodes/start/b}"},"mapping":{"b":"$input/b"},"output_schema":{"type":"object","properties":{"total":{"type":"integer","minimum":1}},"required":["total"],"additionalProperties":false}}},
 {"op":"set_binding","node":"calc","mode":"template","field":"a","source":{"root":"input","field":"a"}},
 {"op":"add_node","alias":"end","type":"end"},
 {"op":"set_output","node":"end","field":"sum","source":{"node":"calc","field":"total"}},
 {"op":"connect","path":["start","calc","end"]}
 ]}`
	edit, err := draftBatch(t, emptyDraft(), batch)
	if err != nil {
		t.Fatal(err)
	}
	g := edit.Graph
	r := newDraftRegistry(t)
	if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	script := g.Nodes[1]
	if !wf.TemplateReferencesNode(script, "start") || wf.TemplateReferencesNode(script, "not_source") || wf.TemplateReferencesNode(script, "shadowed") {
		t.Fatal("wrong script template dependencies")
	}
	if script.HasArgumentTemplate("${HOME}") || !script.HasArgumentTemplate("${$input/a}") {
		t.Fatal("script placeholder misclassified")
	}
	input := json.RawMessage(`{"a":12,"b":4}`)
	got, err := wf.Arguments(script, input, wf.Outputs{"start": string(input)})
	if err != nil || string(got) != `{"a":12,"b":4,"text":"${HOME} + 4"}` {
		t.Fatalf("resolved: %s %v", got, err)
	}
	spec, ok := r.ScopedPathSchema(g, "$nodes/calc/total", nil, nil)
	if !ok || spec["type"] != "integer" || r.ValidOutputPath(g, "$nodes/calc/unknown", nil) {
		t.Fatal("incorrect output path projection", spec)
	}
	raw, err := wf.ParseScriptOutput(script, "{\"total\":16}\n", "zh-CN")
	if err != nil {
		t.Fatal(err)
	}
	end, err := wf.Arguments(g.Nodes[2], input, wf.Outputs{"calc": string(raw)})
	if err != nil || string(end) != `{"sum":16}` {
		t.Fatalf("downstream: %s %v", end, err)
	}
	for _, stdout := range []string{"private-data", `{"total":"private-data"}`, `{}`, `{"total":0}`, `{"total":16,"extra":0}`, `null`, `[]`, `{"total":1}{}`} {
		if out, err := wf.ParseScriptOutput(script, stdout, "zh-CN"); err == nil || len(out) > 0 || !strings.Contains(err.Error(), "脚本") || strings.Contains(err.Error(), "private-data") {
			t.Fatalf("unexpected validation result for %s: %s %v", stdout, out, err)
		}
	}
	g.Nodes[2].Config["mapping"] = map[string]any{"bad": "$nodes/calc/unknown"}
	if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err == nil {
		t.Fatal("closed schema allowed unknown field")
	}
	delete(script.Config, "output_schema")
	if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err != nil {
		t.Fatal("free output should remain open", err)
	}
	script.Config["arguments"].(map[string]any)["a"] = "${$nodes/end/sum}"
	if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err == nil {
		t.Fatal("unreachable script template accepted")
	}
}

func TestWorkflowScriptOutputContract(t *testing.T) {
	r := newDraftRegistry(t)
	n := wf.Node{Type: "script", Config: map[string]any{"language": "node", "source": "console.log(1)"}}
	for stdout, want := range map[string]string{"hello\n": `"hello\n"`, "": "\"\"", "null": "null", "[1]": "[1]", "42": "42", `{"k":1}`: `{"k":1}`} {
		if got, err := wf.ParseScriptOutput(n, stdout, ""); err != nil || string(got) != want {
			t.Fatalf("legacy %q: %s %v", stdout, got, err)
		}
	}
	for _, schema := range []any{nil, "string", map[string]any{}, map[string]any{"type": "array"}, map[string]any{"type": "object", "required": "bad"}, map[string]any{"type": "object", "$ref": "file:///invalid"}} {
		n.Config["output_schema"] = schema
		if err := r.ValidateConfig("script", n.Config); err == nil {
			t.Fatalf("invalid schema accepted: %v", schema)
		}
		if out, err := wf.ParseScriptOutput(n, "{}", ""); err == nil || len(out) > 0 {
			t.Fatal("invalid schema fell back to open output")
		}
	}
}

func TestWorkflowScriptDiscovery(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	apply, err := (&aitool.ActionProvider{Actions: a.Actions}).Get(t.Context(), "action:workflow.apply")
	if err != nil || !strings.Contains(apply.DescriptionForLLM, "ainp_io") {
		t.Fatalf("missing script guidance: %v", err)
	}
	for _, lang := range []string{"zh-CN", "en"} {
		ctx := i18n.WithLang(workflowActor("tenant-a", "workflow.node_catalog", "workflow.script_execute"), lang)
		value, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", json.RawMessage(`{"kind":"node","ids":["script"]}`))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(value)
		var result studio.CatalogDescribeResult
		if err := json.Unmarshal(raw, &result); err != nil || len(result.Items) != 1 {
			t.Fatal(err, string(raw))
		}
		item := result.Items[0]
		if item.ExampleStatus != "validated" || !strings.Contains(string(item.InputSchema), `"output_schema"`) || !strings.Contains(string(item.OutputSchema), `"total"`) || len(item.ReferencePaths) != 2 || item.ReferencePaths[1] != "$nodes/<node_id>/total" {
			t.Fatal(string(raw))
		}
		doc, ok := a.PageHelp.Get("ai.workflows", lang)
		if !ok || doc.Locale != lang {
			t.Fatal("missing localized workflow help", lang)
		}
		for _, term := range []string{"from ainp_io import arguments", "require('ainp_io')", "input", "emit", "AINP_INPUT_JSON", "output_schema", "$nodes/", "$input/", "8 KiB"} {
			if !strings.Contains(doc.Content, term) || !strings.Contains(item.Purpose, term) {
				t.Errorf("%s missing %s in script help or catalog: %s", lang, term, item.Purpose)
			}
		}
	}
}
