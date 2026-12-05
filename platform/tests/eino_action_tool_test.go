package tests

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

type fakeEinoActionGateway struct {
	result   *aitool.Result
	called   int
	toolID   string
	args     string
	ready    bool
	resolved *aitool.Result
}

func (f *fakeEinoActionGateway) Invoke(_ context.Context, toolID, _ string, args json.RawMessage) (*aitool.Result, error) {
	f.called++
	f.toolID, f.args = toolID, string(args)
	return f.result, nil
}

func (f *fakeEinoActionGateway) ResolveConfirmation(_ context.Context, _ string) (*aitool.Result, bool, error) {
	return f.resolved, f.ready, nil
}

type fakeEinoCheckpoint struct{ values map[string][]byte }

func (f *fakeEinoCheckpoint) Get(_ context.Context, id string) ([]byte, bool, error) {
	b, ok := f.values[id]
	return b, ok, nil
}
func (f *fakeEinoCheckpoint) Set(_ context.Context, id string, b []byte) error {
	f.values[id] = append([]byte(nil), b...)
	return nil
}

func testEinoActionTool(g einoadapter.ActionToolGateway) *einoadapter.ActionTool {
	return &einoadapter.ActionTool{
		Definition: aitool.Definition{ID: "action:demo.hello", Source: aitool.SourceAction, Status: "enabled", DescriptionForLLM: "Read a greeting", InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`)},
		ModelName:  "demo_hello", Gateway: g,
	}
}

func TestEinoActionToolProjectsSchemaAndReadResult(t *testing.T) {
	gw := &fakeEinoActionGateway{result: &aitool.Result{CallID: "call-1", Status: aitool.ResultStatusCompleted, Summary: "greeting returned", Data: map[string]any{"message": "hello"}}}
	actionTool := testEinoActionTool(gw)
	info, err := actionTool.Info(context.Background())
	if err != nil || info.Name != "demo_hello" {
		t.Fatalf("Info = %v, %v", info, err)
	}
	inputSchema, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil || inputSchema.Type != "object" || len(inputSchema.Required) != 1 || inputSchema.Required[0] != "name" {
		t.Fatalf("Action schema was not projected: %#v, %v", inputSchema, err)
	}
	output, err := actionTool.InvokableRun(context.Background(), `{"name":"PoC"}`)
	if err != nil || !strings.Contains(output, `"message":"hello"`) || gw.called != 1 || gw.toolID != "action:demo.hello" || gw.args != `{"name":"PoC"}` {
		t.Fatalf("read-only Action invocation: output=%q err=%v calls=%d", output, err, gw.called)
	}
	if _, err := actionTool.InvokableRun(context.Background(), `[]`); err == nil || gw.called != 1 {
		t.Fatal("invalid arguments reached the gateway")
	}
}

func TestEinoActionToolInterruptsForGovernedConfirmation(t *testing.T) {
	gw := &fakeEinoActionGateway{result: &aitool.Result{CallID: "call-1", Status: aitool.ResultStatusConfirmationRequired, Data: einoadapter.ActionConfirmation{ID: "confirmation-1", ExpiresAt: time.Now().Add(10 * time.Minute)}}}
	store := &fakeEinoCheckpoint{values: map[string][]byte{}}
	trace, err := einoadapter.RunPoC(context.Background(), einoadapter.NewScriptedPoCModel(), testEinoActionTool(gw), store, "issue9", []einoadapter.PoCMessage{{Role: "user", Content: "Call demo_hello"}}, false)
	if err != nil || !trace.Interrupted || gw.called != 1 || len(store.values["issue9"]) == 0 {
		t.Fatalf("Eino confirmation interrupt: trace=%+v err=%v calls=%d checkpoint=%d", trace, err, gw.called, len(store.values["issue9"]))
	}
	gw.ready = true
	gw.resolved = &aitool.Result{CallID: "call-1", Status: aitool.ResultStatusCompleted, Summary: "approved Action completed"}
	resumed, err := einoadapter.ResumePoC(context.Background(), einoadapter.NewScriptedPoCModel(), testEinoActionTool(gw), store, "issue9")
	if err != nil || resumed.Interrupted || resumed.ToolEvents == 0 || resumed.AssistantEvents == 0 || gw.called != 1 {
		t.Fatalf("Eino confirmation resume: trace=%+v err=%v calls=%d", resumed, err, gw.called)
	}
}

func TestEinoActionToolRealProviderSmoke(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, base, model, key string
	}{
		{"openai_compatible", "openai_compatible", "AINP_TEST_LLM_BASE_URL", "AINP_TEST_LLM_MODEL", "AINP_TEST_LLM_API_KEY"},
		{"anthropic", "anthropic", "AINP_TEST_LLM_RESPONSES_BASE_URL", "AINP_TEST_LLM_RESPONSES_MODEL", "AINP_TEST_LLM_RESPONSES_API_KEY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, modelName, key := os.Getenv(tc.base), os.Getenv(tc.model), os.Getenv(tc.key)
			if base == "" || modelName == "" || key == "" {
				t.Skip("real LLM test environment is incomplete")
			}
			ctx := context.Background()
			model, err := einoadapter.NewPoCModel(ctx, einoadapter.PoCModelConfig{Protocol: tc.protocol, BaseURL: base, Model: modelName, APIKey: key})
			if err != nil {
				t.Fatal(err)
			}
			gw := &fakeEinoActionGateway{result: &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "greeting returned", Data: map[string]any{"message": "hello PoC"}}}
			trace, err := einoadapter.RunPoC(ctx, model, testEinoActionTool(gw), nil, "", []einoadapter.PoCMessage{{Role: "user", Content: "Call demo_hello for name PoC, then report its message."}}, false)
			if err != nil || gw.called == 0 || trace.ToolEvents == 0 {
				t.Fatalf("real LLM tool call: trace=%+v err=%v calls=%d", trace, err, gw.called)
			}
		})
	}
}
