package tests

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

//go:embed testdata/workflow/agent-storyboard.json
var directorGraph []byte

//go:embed testdata/workflow/agent-scenes.json
var directorScenes string

func storyboardAgent(t *testing.T) (wf.Graph, *wf.Registry) {
	t.Helper()
	r := wf.NewRuntimeRegistry()
	if err := wf.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	g, err := wf.LoadGraph(directorGraph, r)
	if err != nil {
		t.Fatal(err)
	}
	return g, r
}

func TestWorkflowAgentOutputContract(t *testing.T) {
	g, r := storyboardAgent(t)
	cfg, err := wf.ReadAgent(g.Nodes[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, path string }{
		{"not json", "structured"},
		{directorScenes + "{}", "structured"},
		{strings.Replace(directorScenes, `"duration": 5`, `"duration": "5"`, 1), "scenes[1].duration"},
		{strings.Replace(directorScenes, `"duration": 5,`, "", 1), "scenes[1].duration"},
		{strings.Replace(directorScenes, `"duration": 5`, `"duration": null`, 1), "scenes[1].duration"},
		{strings.Replace(directorScenes, `"duration": 5`, `"duration": 5,"duration": 5`, 1), "scenes[1].duration"},
		{strings.Replace(directorScenes, `"duration": 5`, `"duration": 5,"extra": 5`, 1), "scenes[1]"},
		{strings.Replace(directorScenes, `"audio": false`, `"audio": 0`, 1), "scenes[1].audio"},
	} {
		if out, err := cfg.ParseOutput(tc.input); err == nil || out != nil || !strings.Contains(err.Error(), tc.path) {
			t.Errorf("%s: %v", tc.path, err)
		}
	}
	for _, path := range []string{"", "/scenes", "/scenes/2", "/scenes/0/duration"} {
		if !r.ValidOutputPath(g, "$nodes/director/structured"+path, nil) {
			t.Fatal(path)
		}
	}
	for _, path := range []string{"/foo", "/scenes/duration", "/scenes/-1", "/scenes/0/gone", "/scenes/0/duration/other"} {
		if r.ValidOutputPath(g, "$nodes/director/structured"+path, nil) {
			t.Fatal(path)
		}
	}
	legacy := wf.AgentConfig{}
	if out, err := legacy.ParseOutput("[1]"); err != nil || string(out) != "[1]" {
		t.Fatal(out, err)
	}
	if out, err := legacy.ParseOutput("hello"); err != nil || out != nil {
		t.Fatal(out, err)
	}
	text := wf.AgentConfig{OutputMode: wf.AgentText}
	if out, err := text.ParseOutput("{}"); err != nil || out != nil {
		t.Fatal(out, err)
	}
	for _, bad := range []string{
		`{"mode":"custom","output_mode":"structured"}`,
		`{"mode":"custom","output_mode":"text","output_schema":{}}`,
		`{"mode":"custom","output_mode":"other"}`,
		`{"mode":"custom","output_mode":"structured","output_schema":{"type":"object","properties":{"x":{"type":"string","const":"example"}},"required":["x"],"additionalProperties":false}}`,
	} {
		if err := r.ValidateConfig("agent", agentNode(t, bad).Config); err == nil {
			t.Fatal(bad)
		}
	}
}

type directorExecutor struct {
	iterationExecutor
	text         string
	draws, clips int
}

func (e *directorExecutor) ExecuteNode(ctx context.Context, n wf.Node, in wf.Outputs) (json.RawMessage, error) {
	switch n.ID {
	case "director":
		cfg, err := wf.ReadAgent(n)
		if err != nil {
			return nil, err
		}
		result, err := cfg.ParseOutput(e.text)
		if err != nil {
			return nil, err
		}
		return json.Marshal(wf.AgentOutput{Text: e.text, Structured: result, AgentRunID: "fixture"})
	case "draw", "clip":
		scope := wf.CurrentItem(ctx)
		raw, err := wf.Arguments(n, nil, in, scope)
		if err != nil {
			return nil, err
		}
		var args wf.MediaArguments
		if err = json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		if n.ID == "draw" {
			if args.Prompt != []string{"晨光中的咖啡杯", "杯口升起热气", "杯身纹理特写"}[scope.Index] {
				return nil, fmt.Errorf("image order")
			}
			e.draws++
			return json.RawMessage(`{"media":{"attachment_id":"fixture"}}`), nil
		}
		if args.Prompt != []string{"镜头推进", "缓慢环绕", "平稳拉远"}[scope.Index] || args.Duration == nil || *args.Duration != scope.Index+4 || args.GenerateAudio == nil || *args.GenerateAudio != (scope.Index != 1) {
			return nil, fmt.Errorf("wrong video input %s", raw)
		}
		e.clips++
		return json.Marshal(map[string]int{"duration": *args.Duration})
	}
	return e.iterationExecutor.ExecuteNode(ctx, n, in)
}

func TestWorkflowAgentStoryboard(t *testing.T) {
	for _, reference := range []bool{false, true} {
		g, r := storyboardAgent(t)
		if reference {
			cfg := g.Nodes[1].Config
			cfg["mode"], cfg["agent_code"], cfg["agent_version"] = wf.AgentReference, "director", 1
			delete(cfg["arguments"].(map[string]any), "model_alias")
		}
		for _, tc := range []struct {
			text, want string
			count      int
		}{
			{directorScenes, `{"durations":[4,5,6]}`, 3},
			{`{"title":"empty","total_duration":0,"scenes":[]}`, `{"durations":[]}`, 0},
			{strings.Replace(directorScenes, `"duration": 5`, `"duration": "5"`, 1), "", 0},
		} {
			e := &directorExecutor{text: tc.text}
			e.input = json.RawMessage("{}")
			p, err := workflowgraph.Compile(t.Context(), g, r, e, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := p.Run(t.Context(), "")
			if (err != nil) != (tc.want == "") || string(out["end"]) != tc.want || e.summary.Executed != tc.count || e.draws != tc.count || e.clips != tc.count {
				t.Fatalf("unexpected rounds %d/%d: %s %v", e.draws, e.clips, out["end"], err)
			}
		}
	}
	for _, bad := range []string{"$item/gone", "$nodes/director/structured/title", "$input/name"} {
		g, r := storyboardAgent(t)
		body := g.Nodes[2].Config["graph"].(map[string]any)["nodes"].([]any)
		cfg := body[0].(map[string]any)["config"].(map[string]any)
		for _, key := range []string{"mapping", "arguments"} {
			delete(cfg, "mapping")
			value := bad
			if key == "arguments" {
				value = "prefix ${" + bad + "}"
			}
			cfg[key] = map[string]any{"prompt": value}
			if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err == nil {
				t.Fatal("stale binding accepted", bad)
			}
		}
	}
	g, r := storyboardAgent(t)
	g.Nodes[1].Config["output_mode"] = "text"
	delete(g.Nodes[1].Config, "output_schema")
	if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err == nil {
		t.Fatal("stale iteration accepted")
	}
}

func TestWorkflowAgentOutputProtocol(t *testing.T) {
	g, _ := storyboardAgent(t)
	cfg, err := wf.ReadAgent(g.Nodes[1])
	if err != nil {
		t.Fatal(err)
	}
	req := wf.AgentRequest{Config: cfg, Message: "task"}
	modelReq := req.ModelRequest("system", "chat", cfg.ChatOptions, 4096, "run")
	for _, strategy := range []aimodel.StructuredOutputStrategy{"", aimodel.StructuredOutputOpenAIJSONSchema, aimodel.StructuredOutputResponseOnlyFunction} {
		t.Run("strategy-"+string(strategy), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Text struct {
						Format struct {
							Type   string
							Schema map[string]any
						}
					}
					Tools []any
					Input []struct{ Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				if len(body.Input) != 2 || !strings.Contains(body.Input[0].Content, "scenes") || strings.Contains(body.Input[0].Content, "咖啡杯") {
					t.Error("format instruction")
				}
				if (body.Text.Format.Type == "json_schema" && body.Text.Format.Schema["type"] == "object") != (strategy == aimodel.StructuredOutputOpenAIJSONSchema) {
					t.Error("native format mismatch")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if strategy == aimodel.StructuredOutputResponseOnlyFunction {
					if len(body.Tools) != 1 {
						t.Error("missing response-only function")
					}
					fmt.Fprint(w, "data: "+`{"type":"response.output_item.done","item":{"type":"function_call","call_id":"id","name":"workflow_result","arguments":"{}"}}`+"\n\n")
				} else {
					if len(body.Tools) != 0 {
						t.Error("unexpected tools")
					}
					fmt.Fprint(w, "data: "+`{"type":"response.output_text.delta","delta":"{}"}`+"\n\n")
				}
				fmt.Fprint(w, "data: "+`{"type":"response.completed","response":{"status":"completed"}}`+"\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			m := workflowChatModel(aimodel.ProtocolOpenAI)
			if strategy != "" {
				m.Capabilities.Features = append(m.Capabilities.Features, aimodel.FeatureStructuredOutput)
				m.Capabilities.StructuredOutputStrategies = []aimodel.StructuredOutputStrategy{strategy}
			}
			m.BaseURL = server.URL
			base, err := (einomodel.Factory{}).New(t.Context(), einoadapter.ChatModelConfig{ModelAlias: "chat", Model: m})
			if err != nil {
				t.Fatal(err)
			}
			turn, err := einoadapter.RunAgentTurn(t.Context(), base.(einoadapter.RuntimeModel), modelReq, nil, einoadapter.MiddlewareConfig{ContextWindowTokens: 16000}, einoadapter.TurnCallbacks{
				AfterModel: func(context.Context, aimodelruntime.GenerateResponse) error { return nil },
				ExecuteTool: func(context.Context, aimodelruntime.OutputItem) error {
					return fmt.Errorf("response function reached Tool Runtime")
				},
			})
			if err != nil || len(turn.Response.Output) != 1 || turn.Response.Output[0].Text != "{}" {
				t.Fatal("expected text", turn.Response, err)
			}
			if _, err := cfg.ParseOutput(turn.Response.Output[0].Text); err == nil {
				t.Fatal("native response bypassed local validation")
			}
		})
	}
}
