package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/idempotency"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowApplyFieldProvenance(t *testing.T) {
	for _, tc := range []struct{ name, operations, want string }{
		{"unknown_binding", `[
            {"op":"add_node","type":"trigger.manual","alias":"start","config":{"input_schema":{"type":"object","properties":{"topic":{"type":"string","title":"主题"}}}}},
            {"op":"add_node","type":"agent","alias":"writer","config":{"mode":"custom","arguments":{"message":"write"}}},
            {"op":"set_binding","node":"writer","field":"prompt","source":{"root":"input","field":"topic"}},
            {"op":"update_node","node":"writer","patch":{"set":{"/arguments/model_alias":"chat"}}},
            {"op":"connect","from":"start","to":"writer"}]`, "operations[2]"},
		{"source_and_unrelated_edit", `[
            {"op":"add_node","type":"trigger.manual","alias":"start","config":{"input_schema":{"type":"object","properties":{"topic":{"type":"string","title":"主题"}}}}},
            {"op":"add_node","type":"agent","alias":"writer","config":{"mode":"custom","arguments":{"message":"write"}}},
            {"op":"set_binding","node":"writer","field":"message","source":{"node":"start","field":"missing"}},
            {"op":"update_node","node":"writer","patch":{"set":{"/arguments/model_alias":"chat"}}},
            {"op":"connect","from":"start","to":"writer"}]`, "operations[2]"},
		{"nested_scope", `[
            {"op":"add_node","type":"iteration","alias":"loop","config":{"input":"$input/items","output":{}}},
            {"op":"add_node","scope":["loop"],"type":"agent","alias":"writer","config":{"mode":"custom","arguments":{"message":"write"}}},
            {"op":"set_binding","scope":["loop"],"node":"writer","field":"prompt","source":{"root":"item"}},
            {"op":"add_node","scope":["loop"],"type":"iteration.continue","alias":"next"},
            {"op":"connect","scope":["loop"],"from":"writer","to":"next"}]`, "operations[2]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := draftBatch(t, emptyDraft(), `{"operations":`+tc.operations+`}`)
			ae, ok := errs.AsAppError(err)
			if !ok || ae.Details == nil || !strings.HasPrefix(ae.Details.Field, tc.want+".") {
				t.Fatalf("wrong provenance: %+v", err)
			}
		})
	}
}

func TestWorkflowAgentRejectionGuidance(t *testing.T) {
	for _, keyword := range []string{"description", "maximum", "minimum"} {
		n := agentNode(t, `{"mode":"custom","output_mode":"structured","output_schema":{"type":"object","properties":{"x":{"type":"string","`+keyword+`":1}},"required":["x"],"additionalProperties":false}}`)
		_, err := wf.ReadAgent(n)
		if err == nil || !strings.Contains(err.Error(), keyword) || !strings.Contains(err.Error(), "type、title、items") {
			t.Fatalf("missing keyword guidance: %v", err)
		}
	}
	for _, mode := range []string{"", "reference", "custom"} {
		n := agentNode(t, fmt.Sprintf(`{"mode":%q,"agent_code":"writer","agent_version":1,"mapping":{"model_alias":"$input/model"}}`, mode))
		if mode == "custom" {
			delete(n.Config, "agent_code")
			delete(n.Config, "agent_version")
		}
		_, err := wf.ReadAgent(n)
		if mode == "custom" {
			if err != nil {
				t.Fatal(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), `mode="`+mode+`"`) || !strings.Contains(err.Error(), "仅 mode=custom") {
			t.Fatalf("missing mode guidance: %v", err)
		}
	}
}

func TestWorkflowCatalogSubschema(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	ctx := workflowActor("tenant-a", "workflow.node_catalog")
	const path = "/input_schema/properties/arguments/properties/references/items"
	for _, kind := range []string{"image.generate", "video.generate", "agent"} {
		request := fmt.Sprintf(`{"kind":"node","ids":[%q],"schema_path":%q}`, kind, path)
		result, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", json.RawMessage(request))
		if err != nil {
			t.Fatal(err)
		}
		safe, truncation := aitool.SanitizeData(result, 16<<10)
		if truncation != nil {
			t.Fatalf("drilled schema truncated: %+v", truncation)
		}
		raw, _ := json.Marshal(safe)
		for _, field := range []string{"attachment_id", "revision", "path"} {
			if !strings.Contains(string(raw), `"`+field+`"`) {
				t.Fatalf("%s missing %s: %s", kind, field, raw)
			}
		}
		rendered, err := aitool.RenderValue(safe)
		if err != nil || !strings.Contains(rendered, "attachment_id") || !strings.Contains(rendered, "revision") {
			t.Fatalf("model projection lost schema: %s %v", rendered, err)
		}
		// A shallower result can be drilled again using the original pointer.
		if _, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", json.RawMessage(fmt.Sprintf(`{"kind":"node","ids":[%q],"schema_path":%q}`, kind, path+"/properties/path"))); err != nil {
			t.Fatal("nested drill", err)
		}
	}
	for _, path := range []string{"input_schema", "/minimal_config", "/input_schema/missing", "/input_schema/~2", "/input_schema/../body"} {
		if _, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", json.RawMessage(fmt.Sprintf(`{"kind":"node","ids":["agent"],"schema_path":%q}`, path))); err == nil {
			t.Fatal("invalid schema path accepted", path)
		}
	}
	if _, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", json.RawMessage(`{"kind":"node","ids":["agent","image.generate"],"schema_path":"/input_schema"}`)); err == nil {
		t.Fatal("ambiguous resource")
	}
	if _, err := a.Actions.Invoke(workflowActor("tenant-a"), "workflow.catalog_describe", json.RawMessage(`{"kind":"node","ids":["agent"],"schema_path":"/input_schema"}`)); err == nil {
		t.Fatal("drill bypassed authorization")
	}
}

func TestWorkflowAgentModelParameterDiagnostics(t *testing.T) {
	ctx := knowledgeContext("tenant-a", "owner", aimodelruntime.AliasPermission)
	models := workflowChatFixture{"chat": workflowChatModel(aimodel.ProtocolOpenAI)}
	service := conversation.NewAgentRuntimeService(nil, nil, nil, nil, conversation.NewContextCompactionService(nil, nil, models), nil, nil, nil)
	for _, tc := range []struct {
		fragment, parameter string
		category            aimodelruntime.ErrorCategory
	}{
		{`"reasoning_effort":"high"`, "reasoning_effort", aimodelruntime.ErrorCapabilityNotSupported},
		{`"max_output_tokens":999999999`, "max_output_tokens", aimodelruntime.ErrorInvalidRequest},
		{`"top_p":2`, "top_p", aimodelruntime.ErrorInvalidRequest},
	} {
		config, err := wf.ReadAgent(agentNode(t, `{"mode":"custom","arguments":{"model_alias":"chat","message":"write"},`+tc.fragment+`}`))
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.ValidateWorkflowAgent(ctx, config)
		var failure *aimodelruntime.MediaFailure
		if !errors.As(err, &failure) || failure.Category != tc.category || failure.Parameter != tc.parameter || failure.Model != "chat" {
			t.Fatalf("lost chat diagnostics: %+v", err)
		}
	}
}

type unsafeAdmissionMedia struct{ wf.MediaRuntime }

func (unsafeAdmissionMedia) Validate(context.Context, wf.Node) error {
	return errors.New("provider payload credential=DO_NOT_EXPOSE https://private.invalid?token=secret")
}

// Uses the real Action/Service/version persistence path. No paid calls occur.
func TestWorkflowApplyAdmissionParityStorage(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	db := openConversationDocumentTestDB(t)
	if err := db.AutoMigrate(&studio.Workflow{}, &studio.WorkflowVersion{}, &studio.WorkflowTrigger{}); err != nil {
		t.Fatal(err)
	}
	if err := idempotency.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, db, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	_, models, media := generationFixture(t)
	a.WorkflowMedia = media
	call := func(ctx context.Context, id string, req any) (any, error) {
		t.Helper()
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return a.Actions.Invoke(ctx, "workflow."+id, raw)
	}
	serial := 0
	for _, tc := range []struct{ name, config, code, field string }{
		{"default_capability", `{"waive_confirmation":true,"arguments":{"prompt":"draw","aspect_ratio":"16:9"}}`, "model_capability", "aspect_ratio"},
		{"explicit_capability", `{"waive_confirmation":true,"arguments":{"model_alias":"image-a","prompt":"draw","watermark":false}}`, "model_capability", "watermark"},
		{"parameter", `{"waive_confirmation":true,"arguments":{"model_alias":"image-a","prompt":"draw","n":0}}`, "model_parameters", "n"},
		{"paid_authorization", `{"waive_confirmation":false,"arguments":{"prompt":"draw"}}`, "policy", "waive_confirmation"},
		{"valid_default", `{"waive_confirmation":true,"arguments":{"prompt":"draw"}}`, "", ""},
		{"valid_explicit", `{"waive_confirmation":true,"arguments":{"model_alias":"image-b","prompt":"draw","size":"1024x1024"}}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := workflowActor("tenant-a", "*")
			code := "parity_" + tc.name
			if _, err := call(ctx, "create", map[string]any{"code": code, "name": code}); err != nil {
				t.Fatal(err)
			}
			var config map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tc.config), &config); err != nil {
				t.Fatal(err)
			}
			ops := []studio.DraftOperation{
				{Op: "add_node", Type: "trigger.manual", Alias: "start"},
				{Op: "add_node", Type: "image.generate", Alias: "draw", Config: config},
				{Op: "add_node", Type: "end", Alias: "finish"},
				{Op: "connect", Path: []string{"start", "draw", "finish"}},
			}
			req := studio.ApplyRequest{RevisionRequest: studio.RevisionRequest{CodeRequest: studio.CodeRequest{Code: code}, Revision: 1}, Operations: ops, DryRun: true}
			before, err := call(ctx, "get", req.CodeRequest)
			if err != nil {
				t.Fatal(err)
			}
			preview, previewErr := call(ctx, "apply", req)
			after, err := call(ctx, "get", req.CodeRequest)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("preview changed draft", err)
			}
			req.DryRun = false
			serial++
			auth.MustFromContext(ctx).IdempotencyKey = fmt.Sprintf("parity-%d", serial)
			saved, saveErr := call(ctx, "apply", req)
			if (previewErr == nil) != (saveErr == nil) {
				t.Fatalf("preview=%v save=%v", previewErr, saveErr)
			}
			if tc.code != "" {
				for _, err := range []error{previewErr, saveErr} {
					ae, ok := errs.AsAppError(err)
					if !ok || ae.Details == nil || ae.Details.Reason != tc.code+" draw" || !strings.HasPrefix(ae.Details.Field, "operations[1].") || !strings.HasSuffix(ae.Details.Field, tc.field) {
						t.Fatalf("wrong admission classification: %+v", err)
					}
					if strings.HasPrefix(tc.code, "model_") && (!strings.Contains(ae.Message, "image-a") || !strings.Contains(ae.Message, tc.field)) {
						t.Fatal("missing model or parameter", ae.Message)
					}
					if tc.code == "policy" && !strings.Contains(ae.Message, "config.waive_confirmation=true") {
						t.Fatal("missing authorization guidance", ae.Message)
					}
				}
				if previewErr.Error() != saveErr.Error() {
					t.Fatalf("different diagnostics: %v / %v", previewErr, saveErr)
				}
			} else {
				if saveErr != nil {
					t.Fatal(saveErr)
				}
				p, s := preview.(studio.ApplyResult), saved.(studio.ApplyResult)
				if p.Revision != 1 || s.Revision != 2 || !p.Preflight.Valid || !s.Preflight.Valid || len(p.Preflight.Deferred) != 1 || p.Preflight.Deferred[0].Code != "model" {
					t.Fatalf("preview=%+v save=%+v", p, s)
				}
				s.Preflight.Revision = p.Preflight.Revision
				if !reflect.DeepEqual(p.Preflight, s.Preflight) {
					t.Fatal("admission reports differ")
				}
			}
		})
	}
	ctx := workflowActor("tenant-a", "*")
	fieldBatch := json.RawMessage(`{"code":"parity_valid_default","revision":2,"dry_run":true,"operations":[{"op":"update_node","node":"draw","patch":{"set":{"/arguments/aspect_ratio":"16:9"}}},{"op":"set_input","node":"draw","field":"prompt","value":"new prompt"},{"op":"disconnect","from":"draw","to":"finish"},{"op":"connect","from":"draw","to":"finish"}]}`)
	var editRequest studio.ApplyRequest
	if err := json.Unmarshal(fieldBatch, &editRequest); err != nil {
		t.Fatal(err)
	}
	for _, preview := range []bool{true, false} {
		editRequest.DryRun = preview
		auth.MustFromContext(ctx).IdempotencyKey = fmt.Sprintf("field-batch-%v", preview)
		_, err := call(ctx, "apply", editRequest)
		ae, ok := errs.AsAppError(err)
		if !ok || ae.Details == nil || ae.Details.Field != "operations[0].config.arguments.aspect_ratio" {
			t.Fatalf("parameter blamed unrelated edit or edge: %v", err)
		}
	}

	// The default alias remains fixed, while its model capabilities change.
	// Both modes must re-resolve current state and reject/accept together.
	models["image-a"] = models["router"]
	models["router"].Limits.ImageParameters["aspect_ratio"] = aimodel.ImageParameter{Type: "enum", Values: []string{"1:1", "16:9"}}
	ctx = workflowActor("tenant-a", "*")
	req := map[string]any{"code": "parity_default_capability", "revision": 1, "operations": []any{map[string]any{"op": "add_node", "type": "image.generate", "alias": "draw", "config": map[string]any{"waive_confirmation": true, "arguments": map[string]any{"prompt": "draw", "aspect_ratio": "16:9"}}}}, "dry_run": true}
	out, err := call(ctx, "apply", req)
	if err != nil || !out.(studio.ApplyResult).Preflight.Valid {
		t.Fatal("changed capability preview", err)
	}
	req["dry_run"] = false
	auth.MustFromContext(ctx).IdempotencyKey = "changed-capability"
	if _, err := call(ctx, "apply", req); err != nil {
		t.Fatal("changed capability commit", err)
	}
	a.WorkflowMedia = unsafeAdmissionMedia{}
	report, err := call(ctx, "validate", studio.ValidateRequest{RevisionRequest: studio.RevisionRequest{CodeRequest: studio.CodeRequest{Code: "parity_valid_default"}, Revision: 2}, Mode: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	r := report.(studio.ValidationResult)
	raw, _ := json.Marshal(r)
	if r.Valid || len(r.Errors) != 1 || r.Errors[0].Code != "model_configuration" || strings.Contains(string(raw), "DO_NOT_EXPOSE") || strings.Contains(string(raw), "private.invalid") {
		t.Fatalf("unsafe diagnostic: %s", raw)
	}
	// The known MediaFailure stays discoverable through all location wrappers.
	a.WorkflowMedia = media
	models["router"].Limits.ImageParameters["aspect_ratio"] = aimodel.ImageParameter{Type: "enum", Values: []string{"1:1"}}
	report, err = call(ctx, "validate", studio.ValidateRequest{RevisionRequest: studio.RevisionRequest{CodeRequest: studio.CodeRequest{Code: "parity_default_capability"}, Revision: 2}, Mode: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	r = report.(studio.ValidationResult)
	if r.Valid || r.Errors[0].Code != "model_parameters" || !strings.Contains(r.Errors[0].Message, "aspect_ratio") {
		t.Fatalf("lost failure chain: %+v", r)
	}
	if err := settings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	a.SettingValues = setting.NewProvider(a.Settings, workflowPolicyStore{tenants: map[string]*setting.StoredValue{"tenant-a": {Values: map[string]any{"allow_write": false, "allow_destructive": false}}}})
	if err := a.Actions.Register(action.Action{ID: "diagnostic.write", Meta: action.Metadata{Name: "诊断写入", Capability: "workflow", Surface: auth.RealmTenant, Permission: "diagnostic.write", AI: &action.AIMeta{Risk: "medium", SideEffect: "write", ExclusionReason: "Test-only admission action"}}, Handler: func(context.Context, json.RawMessage) (any, error) {
		t.Fatal("preflight executed action")
		return nil, nil
	}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ code, graph, permission, want, fragment string }{
		{"policy_setting", `{"schema_version":1,"nodes":[{"id":"write","type":"action","config":{"action_id":"diagnostic.write"}}],"edges":[]}`, "*", "policy", "workflow.execution_policy"},
		{"alias_permission", `{"schema_version":1,"nodes":[{"id":"draw","type":"image.generate","config":{"waive_confirmation":true,"arguments":{"model_alias":"router","prompt":"draw"}}}],"edges":[]}`, "workflow.get", "permission", "ai.alias_list"},
		{"policy_permission", `{"schema_version":1,"sandbox":{"nodes":["start"],"actions":[]},"nodes":[{"id":"start","type":"trigger.manual","config":{}}],"edges":[]}`, "workflow.get", "permission", "workflow.script_execute"},
	} {
		var graph wf.Graph
		if err := json.Unmarshal([]byte(tc.graph), &graph); err != nil {
			t.Fatal(err)
		}
		for i := range graph.Nodes {
			x, y := float64(i*320), float64(0)
			graph.Nodes[i].Position = &wf.Position{X: &x, Y: &y}
		}
		auth.MustFromContext(ctx).IdempotencyKey = "create-" + tc.code
		if _, err := call(ctx, "create", studio.CreateRequest{CodeRequest: studio.CodeRequest{Code: tc.code}, Name: tc.code, Graph: &graph}); err != nil {
			t.Fatal(err)
		}
		value, err := call(workflowActor("tenant-a", tc.permission), "validate", studio.ValidateRequest{RevisionRequest: studio.RevisionRequest{CodeRequest: studio.CodeRequest{Code: tc.code}, Revision: 1}, Mode: "draft"})
		if err != nil {
			t.Fatal(err)
		}
		report := value.(studio.ValidationResult)
		if report.Valid || len(report.Errors) != 1 || report.Errors[0].Code != tc.want || !strings.Contains(report.Errors[0].Message+report.Errors[0].Suggestion, tc.fragment) {
			t.Fatalf("policy guidance: %+v", report)
		}
	}
}
