package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowCopilotDiscoveryContracts(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	ctx := workflowActor("tenant-a", "workflow.node_catalog", "workflow.get")
	searchAction, ok := a.Actions.Get("workflow.catalog_search")
	if !ok || searchAction.Meta.WorkflowCandidate() || searchAction.Meta.AI.SideEffect != "read" {
		t.Fatal("catalog search is not a read-only Action tool")
	}
	found, err := a.Actions.Invoke(ctx, "workflow.catalog_search", json.RawMessage(`{"query":"","kinds":["node"],"limit":2}`))
	if err != nil {
		t.Fatal(err)
	}
	var result studio.CatalogSearchResult
	foundJSON, _ := json.Marshal(found)
	if err := json.Unmarshal(foundJSON, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 || result.NextCursor == "" {
		t.Fatalf("pagination contract: %+v", result)
	}
	next, err := a.Actions.Invoke(ctx, "workflow.catalog_search", json.RawMessage(`{"query":"","kinds":["node"],"limit":2,"cursor":"`+result.NextCursor+`"}`))
	var nextResult studio.CatalogSearchResult
	nextJSON, _ := json.Marshal(next)
	if err == nil {
		err = json.Unmarshal(nextJSON, &nextResult)
	}
	if err != nil || len(nextResult.Items) == 0 {
		t.Fatalf("next page: %+v %v", next, err)
	}
	stale := `{"query":"","kinds":["node"],"cursor":"` + result.NextCursor + `"}`
	if _, err = a.Actions.Invoke(workflowActor("tenant-b", "workflow.node_catalog"), "workflow.catalog_search", json.RawMessage(stale)); err == nil {
		t.Fatal("cursor crossed tenant boundary")
	}
	described, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", json.RawMessage(`{"kind":"node","ids":["video.generate"]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(described)
	if strings.Contains(string(raw), `"example_status":"unknown"`) {
		t.Fatalf("built-in video config example should validate: %s", raw)
	}
	if strings.Contains(string(raw), "https://") || strings.Contains(string(raw), "token") {
		t.Fatalf("unsafe config metadata leaked: %s", raw)
	}
	inspect, ok := a.Actions.Get("workflow.inspect")
	if !ok || inspect.Meta.PermissionCode(inspect.ID) != "workflow.get" {
		t.Fatal("inspection must reuse workflow.get permission")
	}
	if inspect.Meta.AI.InputSchema == nil || searchAction.Meta.AI.InputSchema == nil {
		t.Fatal("tool input DTO schema missing")
	}
}

func TestWorkflowCopilotModelVisibility(t *testing.T) {
	_, _, media := generationFixture(t)
	ctx := workflowActor("tenant-a", "workflow.node_catalog", workflowmedia.AliasPermission)
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	a.WorkflowMedia = media
	args := json.RawMessage(`{"kind":"model","ids":["video-default"]}`)
	result, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", args)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	for _, field := range []string{`"duration"`, `"maximum":15`, `"first_frame"`, `"validated"`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("missing projected model constraint %s", field)
		}
	}
	for _, hidden := range []context.Context{workflowActor("tenant-a", "workflow.node_catalog"), workflowActor("tenant-b", "workflow.node_catalog", workflowmedia.AliasPermission)} {
		value, err := a.Actions.Invoke(hidden, "workflow.catalog_search", json.RawMessage(`{"query":"视频","kinds":["model"]}`))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(value)
		if string(raw) != `{"items":[]}` {
			t.Fatalf("unexpected directory %s", raw)
		}
		_, guessed := a.Actions.Invoke(hidden, "workflow.catalog_describe", args)
		_, absent := a.Actions.Invoke(hidden, "workflow.catalog_describe", json.RawMessage(`{"kind":"model","ids":["missing"]}`))
		if guessed == nil || absent == nil || guessed.Error() != absent.Error() {
			t.Fatal("direct lookup exposed model existence")
		}
	}
}
