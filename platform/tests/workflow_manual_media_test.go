package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func loadManualSchema(t *testing.T, schema string) (workflow.Graph, error) {
	t.Helper()
	r := &workflow.Registry{}
	if err := workflow.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	raw := `{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","position":{"x":0,"y":0},"config":{"input_schema":` + schema + `}}],"edges":[]}`
	return workflow.LoadGraph([]byte(raw), r)
}

func schemaMap(t *testing.T, schema string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(schema), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func kindRef(id, kind, mime string) workflow.MediaRef {
	return workflow.MediaRef{AttachmentID: id, Revision: strings.Repeat(id[:1], 64), MediaType: kind, MIME: mime}
}

const storyboardSchema = `{"type":"object","properties":{
	"product":{"type":"object","title":"商品图","x-ainp-media":"image"},
	"shots":{"type":"array","title":"分镜","minItems":1,"maxItems":8,"items":{"type":"object","title":"分镜","properties":{
		"scene":{"type":"string","title":"画面"},
		"camera":{"type":"string","title":"运镜"},
		"duration":{"type":"number","title":"时长"},
		"photo":{"type":"object","title":"图片","x-ainp-media":"image"}
	},"required":["scene","duration"]}}
},"required":["product","shots"]}`

func TestWorkflowManualMediaSchema(t *testing.T) {
	valid := []string{
		`{"type":"object","properties":{"photo":{"type":"object","title":"商品图","x-ainp-media":"image"}}}`,
		`{"type":"object","properties":{"clip":{"type":"object","title":"参考视频","x-ainp-media":"video"}}}`,
		`{"type":"object","properties":{"voice":{"type":"object","title":"配音","x-ainp-media":"audio"}}}`,
		`{"type":"object","properties":{"doc":{"type":"object","title":"说明书","x-ainp-media":"file"}}}`,
		`{"type":"object","properties":{"photos":{"type":"array","title":"参考图","x-ainp-media":"image","minItems":1,"maxItems":3,"x-ainp-max-bytes":1048576}}}`,
		`{"type":"object","properties":{"files":{"type":"array","title":"附件","x-ainp-media":"file","maxItems":5}}}`,
		storyboardSchema,
	}
	for _, schema := range valid {
		if _, err := loadManualSchema(t, schema); err != nil {
			t.Fatalf("accepted schema rejected %s: %v", schema, err)
		}
	}
	invalid := []string{
		`{"type":"object","properties":{"photo":{"type":"object","title":"图","x-ainp-media":"image","default":{}}}}`,
		`{"type":"object","properties":{"photo":{"type":"string","title":"图","x-ainp-media":"image"}}}`,
		`{"type":"object","properties":{"photo":{"type":"object","title":"图","x-ainp-media":"model"}}}`,
		`{"type":"object","properties":{"photos":{"type":"array","title":"图","x-ainp-media":"image","minItems":3,"maxItems":1}}}`,
		`{"type":"object","properties":{"photos":{"type":"array","title":"图","x-ainp-media":"image","maxItems":999}}}`,
		`{"type":"object","properties":{"name":{"type":"string","title":"名","x-ainp-max-bytes":10}}}`,
		`{"type":"object","properties":{"photo":{"type":"object","title":"图","x-ainp-media":"image","maxItems":3}}}`,
		`{"type":"object","properties":{"name":{"type":"string","title":"名","items":{"type":"string","title":"元素"}}}}`,
		`{"type":"object","properties":{"shots":{"type":"array","title":"分镜","items":{"type":"object","title":"分镜","properties":{"scene":{"type":"string","title":"画面"}},"required":["missing"]}}}}`,
		`{"type":"object","properties":{"photo":{"type":"object","title":"图","x-ainp-media":"image","x-ainp-max-bytes":0}}}`,
	}
	for _, schema := range invalid {
		if _, err := loadManualSchema(t, schema); err == nil {
			t.Fatalf("invalid schema accepted: %s", schema)
		}
	}
}

func TestWorkflowManualMediaPrepareInput(t *testing.T) {
	g, err := loadManualSchema(t, `{"type":"object","properties":{
		"photo":{"type":"object","title":"商品图","x-ainp-media":"image"},
		"clip":{"type":"object","title":"视频","x-ainp-media":"video"},
		"voice":{"type":"object","title":"配音","x-ainp-media":"audio"},
		"doc":{"type":"object","title":"文件","x-ainp-media":"file"},
		"photos":{"type":"array","title":"参考图","x-ainp-media":"image","minItems":1,"maxItems":3}
	},"required":["photo"]}`)
	if err != nil {
		t.Fatal(err)
	}
	ok := map[string]any{
		"photo":  kindRef(mediaID, "image", "image/png"),
		"clip":   kindRef(mediaID, "video", "video/mp4"),
		"voice":  kindRef(mediaID, "audio", "audio/mpeg"),
		"doc":    kindRef(mediaID, "file", "application/pdf"),
		"photos": []workflow.MediaRef{kindRef(mediaID, "image", "image/png"), kindRef(mediaID2, "image", "image/png")},
	}
	raw, _ := json.Marshal(ok)
	if _, err := g.PrepareInput(raw); err != nil {
		t.Fatal(err)
	}
	bad := []string{
		`{}`, // missing required photo
		`{"photo":{"attachment_id":"` + mediaID + `","revision":"` + strings.Repeat("1", 64) + `","media_type":"video"}}`,                    // kind mismatch
		`{"photo":{"attachment_id":"` + mediaID + `","revision":"` + strings.Repeat("1", 64) + `","media_type":"image","mime":"video/mp4"}}`, // forged mime
		`{"photo":{"attachment_id":"` + mediaID + `","revision":"` + strings.Repeat("1", 64) + `","media_type":"image","url":"x"}}`,          // extra field
		`{"photo":` + mustJSON(kindRef(mediaID, "image", "image/png")) + `,"photos":[]}`,                                                     // below minItems
		`{"photo":` + mustJSON(kindRef(mediaID, "image", "image/png")) + `,"photos":[` + mustJSON(kindRef(mediaID, "image", "image/png")) + `,` + mustJSON(kindRef(mediaID, "image", "image/png")) + `,` + mustJSON(kindRef(mediaID, "image", "image/png")) + `,` + mustJSON(kindRef(mediaID, "image", "image/png")) + `]}`, // above maxItems
	}
	for _, input := range bad {
		if _, err := g.PrepareInput(json.RawMessage(input)); err == nil {
			t.Fatalf("accepted invalid input: %s", input)
		}
	}
}

func TestWorkflowManualMediaStoryboardInput(t *testing.T) {
	g, err := loadManualSchema(t, storyboardSchema)
	if err != nil {
		t.Fatal(err)
	}
	shot := func(scene string, duration json.Number) map[string]any {
		return map[string]any{"scene": scene, "camera": "推近", "duration": duration, "photo": kindRef(mediaID, "image", "image/png")}
	}
	input := map[string]any{
		"product": kindRef(mediaID2, "image", "image/png"),
		"shots":   []any{shot("开场", json.Number("3")), shot("中段", json.Number("4.5")), shot("收尾", json.Number("2"))},
	}
	raw, _ := json.Marshal(input)
	prepared, err := g.PrepareInput(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prepared), `"duration":4.5`) {
		t.Fatalf("number type lost: %s", prepared)
	}
	for _, bad := range []string{
		`{"product":` + mustJSON(kindRef(mediaID2, "image", "image/png")) + `,"shots":[{"camera":"推近","duration":3}]}`,  // missing required scene
		`{"product":` + mustJSON(kindRef(mediaID2, "image", "image/png")) + `,"shots":[{"scene":"开场","duration":"3"}]}`, // duration not number
		`{"product":` + mustJSON(kindRef(mediaID2, "image", "image/png")) + `,"shots":[]}`,                              // below minItems
	} {
		if _, err := g.PrepareInput(json.RawMessage(bad)); err == nil {
			t.Fatalf("accepted invalid storyboard: %s", bad)
		}
	}
}

func TestWorkflowManualMediaAuthorization(t *testing.T) {
	g, err := loadManualSchema(t, `{"type":"object","properties":{"photo":{"type":"object","title":"商品图","x-ainp-media":"image","x-ainp-max-bytes":1000}},"required":["photo"]}`)
	if err != nil {
		t.Fatal(err)
	}
	actor := &auth.Context{Authenticated: true, Realm: auth.RealmTenant, TenantID: "tenant-a", PrincipalID: "trigger"}
	ctx := auth.WithContext(context.Background(), actor)
	ref := kindRef(mediaID, "image", "image/png")
	input, _ := json.Marshal(map[string]any{"photo": ref})
	for _, test := range []string{"ok", "denied", "stale", "kind", "mime", "size", "tenant"} {
		t.Run(test, func(t *testing.T) {
			lookup := func(ctx context.Context, id string) (workflow.MediaInfo, error) {
				if auth.MustFromContext(ctx).PrincipalID != "trigger" {
					return workflow.MediaInfo{}, errors.New("unexpected principal")
				}
				if test == "denied" || test == "tenant" {
					return workflow.MediaInfo{}, errors.New("denied")
				}
				info := workflow.MediaInfo{MediaRef: ref, Size: 500}
				switch test {
				case "stale":
					info.Revision = strings.Repeat("0", 64)
				case "kind":
					info.MediaType = "video"
				case "mime":
					info.MIME = "image/jpeg"
				case "size":
					info.Size = 2000
				}
				return info, nil
			}
			_, err := g.PrepareInputWithMedia(ctx, input, lookup)
			if test == "ok" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatalf("accepted %s", test)
			}
		})
	}
	if _, err := g.PrepareInputWithMedia(ctx, input, nil); err == nil {
		t.Fatal("accepted media input without attachment service")
	}
}

func TestWorkflowManualMediaProjectionAndIteration(t *testing.T) {
	r := &workflow.Registry{}
	if err := workflow.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	start := workflow.Node{ID: "start", Type: "trigger.manual", Config: map[string]any{"input_schema": schemaMap(t, storyboardSchema)}}
	g := workflow.Graph{Nodes: []workflow.Node{start}}
	out, err := r.OutputSchema(start, nil)
	if err != nil {
		t.Fatal(err)
	}
	props := out["properties"].(map[string]any)
	product := props["product"].(map[string]any)
	if product["x-ainp-media"] != "image" || product["properties"].(map[string]any)["attachment_id"] == nil {
		t.Fatalf("product not expanded: %v", product)
	}
	shots := props["shots"].(map[string]any)
	item := shots["items"].(map[string]any)
	itemProps := item["properties"].(map[string]any)
	if itemProps["photo"].(map[string]any)["x-ainp-media"] != "image" || itemProps["duration"].(map[string]any)["type"] != "number" {
		t.Fatalf("storyboard items not projected: %v", itemProps)
	}
	scope := r.IterationScope(g, "$input/shots", nil)
	if scope == nil || scope.Schema == nil {
		t.Fatal("missing iteration scope")
	}
	draw := workflow.Node{ID: "draw", Type: "image.generate", Config: map[string]any{"arguments": map[string]any{"references": []any{map[string]any{"path": "$item/photo"}}}}}
	if err := r.ValidateMediaPaths(g, draw, nil, scope, nil); err != nil {
		t.Fatalf("storyboard photo rejected: %v", err)
	}
	for _, path := range []string{"$item", "$item/duration", "$item/scene", "$item/photo", "$item/photo/attachment_id"} {
		draw.Config["arguments"].(map[string]any)["references"] = []any{map[string]any{"path": path}}
		err := r.ValidateMediaPaths(g, draw, nil, scope, nil)
		wantOK := path == "$item/scene" || path == "$item/photo" || path == "$item/photo/attachment_id"
		if (err == nil) != wantOK {
			t.Fatalf("path %s: want ok=%v, err=%v", path, wantOK, err)
		}
	}
	// The current shot photo flows into each round via $item/photo (loop scope).
	draw.Config["arguments"].(map[string]any)["references"] = []any{map[string]any{"path": "$item/photo"}}
	shot := map[string]any{"scene": "开场", "duration": json.Number("3"), "photo": kindRef(mediaID, "image", "image/png")}
	scope.Item, _ = json.Marshal(shot)
	scope.Index = 0
	args, err := workflow.Arguments(draw, nil, nil, scope)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		References []workflow.MediaRef `json:"references"`
	}
	if err := json.Unmarshal(args, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.References) != 1 || got.References[0] != kindRef(mediaID, "image", "image/png") {
		t.Fatalf("iteration binding wrong: %v", got.References)
	}
	// The shared product image stays independently consumable in the main graph.
	input, _ := json.Marshal(map[string]any{"product": kindRef(mediaID2, "image", "image/png")})
	prodValue, err := workflow.Resolve("$input/product", input, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(prodValue)
	var prod workflow.MediaRef
	if json.Unmarshal(raw, &prod) != nil || prod != kindRef(mediaID2, "image", "image/png") {
		t.Fatalf("product binding wrong: %v", prodValue)
	}
}

func mustJSON(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestWorkflowManualMediaRunStart(t *testing.T) {
	a, _, _ := newWorkflowWorkerFixture(t)
	ctx := workflowActor("tenant-a", "*")
	actor := auth.MustFromContext(ctx)
	actor.PrincipalID = "creator"
	actor.AuthVersion = 1
	ref := kindRef(mediaID, "image", "image/png")
	a.WorkflowInputAttachments = func(ctx context.Context, id string) (workflow.MediaInfo, error) {
		if auth.MustFromContext(ctx).TenantID != "tenant-a" || id != mediaID {
			return workflow.MediaInfo{}, errors.New("denied")
		}
		return workflow.MediaInfo{MediaRef: ref, Size: 100}, nil
	}
	invoke := func(verb, body string) any {
		t.Helper()
		v, err := a.Actions.Invoke(ctx, "workflow."+verb, json.RawMessage(body))
		if err != nil {
			t.Fatal(verb, err)
		}
		return v
	}
	graph := `{"schema_version":1,"nodes":[{"id":"start","type":"trigger.manual","position":{"x":0,"y":0},"config":{"input_schema":{"type":"object","properties":{"photo":{"type":"object","title":"商品图","x-ainp-media":"image"}},"required":["photo"]}}},{"id":"end","type":"end","position":{"x":1,"y":0},"config":{"mapping":{"photo":"$input/photo"}}}],"edges":[{"source":"start","target":"end"}]}`
	invoke("create", fmt.Sprintf(`{"code":"mediain","name":"媒体","enabled":true,"graph_json":%s}`, graph))
	invoke("publish", `{"code":"mediain","revision":1}`)
	if _, err := a.Actions.Invoke(ctx, "workflow.run", json.RawMessage(`{"code":"mediain","input":{}}`)); err == nil {
		t.Fatal("accepted missing required media input")
	}
	stale := ref
	stale.Revision = strings.Repeat("0", 64)
	if _, err := a.Actions.Invoke(ctx, "workflow.run", json.RawMessage(fmt.Sprintf(`{"code":"mediain","input":{"photo":%s}}`, mustJSON(stale)))); err == nil {
		t.Fatal("accepted stale revision at run start")
	}
	run := invoke("run", fmt.Sprintf(`{"code":"mediain","input":{"photo":%s}}`, mustJSON(ref))).(studio.WorkflowRun)
	if !strings.Contains(string(run.InputJSON), mediaID) {
		t.Fatalf("media input not fixed: %s", run.InputJSON)
	}
}

func TestWorkflowStoryboardSample(t *testing.T) {
	r := &workflow.Registry{}
	if err := workflow.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("testdata/workflow/storyboard-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := workflow.LoadGraph(raw, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflowgraph.Compile(context.Background(), g, r, nil, nil); err != nil {
		t.Fatalf("storyboard sample does not compile: %v", err)
	}
	schema, err := g.ManualInputSchema()
	if err != nil || !schema.HasMedia() {
		t.Fatal(schema, err)
	}
	input, _ := json.Marshal(map[string]any{
		"product": kindRef(mediaID2, "image", "image/png"),
		"shots": []any{
			map[string]any{"scene": "开场", "camera": "推近", "duration": json.Number("3"), "photo": kindRef(mediaID, "image", "image/png")},
			map[string]any{"scene": "中段", "camera": "平移", "duration": json.Number("4.5"), "photo": kindRef(mediaID, "image", "image/png")},
			map[string]any{"scene": "收尾", "camera": "拉远", "duration": json.Number("2"), "photo": kindRef(mediaID, "image", "image/png")},
		},
	})
	prepared, err := g.PrepareInput(input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prepared), `"duration":4.5`) {
		t.Fatalf("number type lost: %s", prepared)
	}
	scope := r.IterationScope(g, "$input/shots", nil)
	if scope == nil || scope.Schema == nil || scope.Schema["properties"].(map[string]any)["photo"] == nil {
		t.Fatalf("storyboard item scope missing: %v", scope)
	}
	exported, _ := json.Marshal(g)
	if _, err := workflow.LoadGraph(exported, r); err != nil || bytes.Contains(exported, []byte("http")) {
		t.Fatal(err)
	}
}
