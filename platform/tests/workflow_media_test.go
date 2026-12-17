package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

const mediaID = "10a2cc9d-e194-40ad-95e3-82d018d3e615"
const mediaID2 = "317462fb-440f-408b-a541-f97dd97d8281"

func fixtureImage(id string) workflow.MediaRef {
	return workflow.MediaRef{AttachmentID: id, Revision: strings.Repeat(id[:1], 64), MediaType: "image", MIME: "image/png"}
}

func TestWorkflowMediaGraphContract(t *testing.T) {
	r := &workflow.Registry{}
	if err := workflow.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("testdata/workflow/media-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := workflow.LoadGraph(raw, r)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]any{"photos": []workflow.MediaRef{fixtureImage(mediaID)}, "flag": false})
	if _, err := g.PrepareInput(input); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"photos":["legacy-id"]}`, `{"photos":{"media_type":"image"}}`, `{"photos":[{"attachment_id":"unknown","revision":"","media_type":"image"}]}`} {
		if _, err := g.PrepareInput(json.RawMessage(bad)); err == nil {
			t.Fatal("accepted invalid typed input")
		}
	}
	refs, err := g.FixedMedia()
	if err != nil || len(refs) != 1 || refs[0] != fixtureImage(mediaID) {
		t.Fatal(refs, err)
	}
	if _, err := workflowgraph.Compile(context.Background(), g, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	exported, _ := json.Marshal(g)
	if _, err = workflow.LoadGraph(exported, r); err != nil || bytes.Contains(exported, []byte("http")) {
		t.Fatal(err)
	}
	items := g.Nodes[1].Config["arguments"].(map[string]any)["references"].([]any)
	fixed := items[0].(map[string]any)
	for key, bad := range map[string]any{"media_type": "video", "mime": "audio/mpeg", "revision": "", "attachment_id": "https://example.invalid/a.png", "url": "private", "bytes": "data:image/png;base64,xx", "path": "$input"} {
		prev, ok := fixed[key]
		fixed[key] = bad
		if g.Validate(r) == nil {
			t.Errorf("accepted %s", key)
		}
		if ok {
			fixed[key] = prev
		} else {
			delete(fixed, key)
		}
	}
	for _, path := range []string{"$nodes/missing/media", "$nodes/draw/media", "$input/flag", "$input/photos/x", "$item", "$input/photos/0/missing"} {
		items[1] = map[string]any{"path": path}
		if _, err := workflowgraph.Compile(context.Background(), g, r, nil, nil); err == nil {
			t.Errorf("accepted %s", path)
		}
	}
	source := workflow.Node{ID: "clip", Type: "video.generate"}
	g.Nodes = append(g.Nodes, source)
	for _, path := range []string{"$nodes/clip/media", "$nodes/clip/attachment_id"} {
		items[1] = map[string]any{"path": path}
		if r.ValidateMediaPaths(g, g.Nodes[1], map[string]bool{"clip": true}, nil, nil) == nil {
			t.Fatalf("accepted video %s", path)
		}
	}
	scope := r.IterationScope(g, "$input/photos", nil)
	for _, path := range []string{"$item", "$item/attachment_id", "$item/bad", "$index", "$input/photos"} {
		items[1] = map[string]any{"path": path}
		err := r.ValidateMediaPaths(g, g.Nodes[1], nil, scope, nil)
		if (err == nil) != (path == "$item" || path == "$item/attachment_id") {
			t.Fatal(path, err)
		}
	}
}

func TestWorkflowMediaOrderedBindings(t *testing.T) {
	a, b := fixtureImage(mediaID), fixtureImage(mediaID2)
	data, _ := json.Marshal(map[string]any{"media": a, "images": []workflow.MediaRef{b, a}})
	parents := workflow.Outputs{"draw": string(data)}
	refs := []any{map[string]any{"path": "$nodes/draw/media/attachment_id"}, map[string]any{"path": "$nodes/draw/images"}, map[string]any{"path": "$nodes/draw/images/0"}}
	n := workflow.Node{Type: "image.generate", Config: map[string]any{"arguments": map[string]any{"references": refs, "watermark": false, "n": json.Number("2"), "adjacent": []any{false, json.Number("9007199254740993")}}}}
	raw, err := workflow.Arguments(n, nil, parents)
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(_ context.Context, id string) (workflow.MediaRef, error) { return fixtureImage(id), nil }
	pinned, err := workflow.PinMediaArguments(context.Background(), raw, lookup)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ References []workflow.MediaRef }
	if json.Unmarshal(pinned, &got) != nil || len(got.References) != 4 || !bytes.Contains(pinned, []byte(`"adjacent":[false,9007199254740993]`)) || !bytes.Contains(pinned, []byte(`"watermark":false`)) || !bytes.Contains(pinned, []byte(`"n":2`)) {
		t.Fatal(string(pinned))
	}
	for i, want := range []workflow.MediaRef{a, b, a, b} {
		if got.References[i] != want {
			t.Fatal(i, got)
		}
	}
	refs[0] = map[string]any{"path": "$nodes/draw/images/2"}
	if _, err = workflow.Arguments(n, nil, parents); err == nil {
		t.Fatal("out of bounds")
	}
	for _, path := range []string{"$item", "$item/attachment_id"} {
		n.Config["mapping"] = map[string]any{"references": path}
		item, _ := json.Marshal(a)
		raw, err = workflow.Arguments(n, nil, nil, &workflow.ItemScope{Item: item})
		if err != nil {
			t.Fatal(err)
		}
		pinned, err = workflow.PinMediaArguments(context.Background(), raw, lookup)
		if err != nil || !bytes.Contains(pinned, []byte(a.Revision)) {
			t.Fatal(string(pinned), err)
		}
	}
}

func TestWorkflowMediaAuthorizationAndRevisions(t *testing.T) {
	ctx := context.Background()
	owner := auth.MustFromContext(workflowActor("a"))
	trigger := *owner
	trigger.PrincipalID = "trigger"
	for _, test := range []string{"ok", "tenant", "owner", "trigger", "deleted", "video", "audio", "forged", "stale", "url", "extra", "null", "nested"} {
		t.Run(test, func(t *testing.T) {
			actor := trigger
			if test == "tenant" {
				actor.TenantID = "b"
			}
			var seen []string
			lookup := func(ctx context.Context, id string) (workflow.MediaRef, error) {
				user := auth.MustFromContext(ctx).PrincipalID
				seen = append(seen, user)
				if test == "deleted" || test == "owner" && user == owner.PrincipalID || test == "trigger" && user == actor.PrincipalID {
					return workflow.MediaRef{}, errors.New("denied")
				}
				ref := fixtureImage(id)
				if test == "video" || test == "audio" {
					ref.MediaType = test
					ref.MIME = test + "/mp4"
				}
				if test == "stale" {
					ref.Revision = strings.Repeat("0", 64)
				}
				return ref, nil
			}
			var item any = fixtureImage(mediaID)
			switch test {
			case "url":
				item = "https://invalid.example/media.png"
			case "extra":
				item = map[string]any{"attachment_id": mediaID, "url": "forbidden"}
			case "forged":
				item = map[string]any{"attachment_id": mediaID, "revision": fixtureImage(mediaID).Revision, "mime": "image/jpeg"}
			case "null":
				item = nil
			case "nested":
				item = []any{item}
			}
			raw, _ := json.Marshal(map[string]any{"references": []any{item}})
			pinned, err := workflow.PinMediaArguments(ctx, raw, func(ctx context.Context, id string) (workflow.MediaRef, error) {
				return workflow.AuthorizedMedia(ctx, lookup, owner, &actor, id)
			})
			if test == "ok" {
				if err != nil || strings.Join(seen, ",") != "tester,trigger" {
					t.Fatal(err, seen)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "references[0]") || pinned != nil {
				t.Fatal(err, string(pinned))
			}
		})
	}
}

func TestWorkflowMediaSnapshotAndModelBoundaries(t *testing.T) {
	for _, raw := range []string{`{"url":"https://invalid.example/?X-Amz-Signature=example"}`, `{"payload":["data:image/png;base64,example"]}`, `{"base64":"example"}`, `{"object_key":"example"}`} {
		if workflow.CheckMediaSnapshot(json.RawMessage(raw)) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	ctx, models, svc := generationFixture(t)
	models["image-b"].Limits.MaxInputImages = 1
	svc.Assets = generatedImageResolver{images: map[string][]byte{mediaID: workflowPNG(t)}}
	calls := 0
	svc.Image = imageRuntimeFunc(func(context.Context, aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		calls++
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{Data: bytes.Clone(workflowPNG(t)), MediaType: "image/png"}}}, nil
	})
	svc.LookupMedia = func(_ context.Context, id string) (workflow.MediaRef, error) { return fixtureImage(id), nil }
	svc.SaveImage = func(_ context.Context, id, _, _ string, _ []byte) (string, string, error) {
		return id, fixtureImage(id).Revision, nil
	}
	asset, _ := svc.Assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: mediaID})
	ref := fixtureImage(mediaID)
	ref.Revision = asset.Revision
	for _, refs := range [][]workflow.MediaRef{{ref, ref}, {fixtureImage(mediaID)}, {ref}} {
		raw, _ := json.Marshal(map[string]any{"prompt": "test", "model_alias": "image-b", "references": refs})
		out, err := generateMedia(ctx, svc, "image.generate", raw)
		if len(refs) == 1 && refs[0] == ref {
			if err != nil || out.Media == nil || *out.Media != out.Images[0] || out.Media.Revision == "" {
				t.Fatal(out, err)
			}
		} else if err == nil || calls != 0 {
			t.Fatal("paid request for stale/over-limit media", err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestWorkflowMediaVersionLinkLifecycle(t *testing.T) {
	f := workflowModelFixture(t)
	_ = workflowOwnerToken(t, f)
	a := f.platform.App
	_, _, media := generationFixture(t)
	a.WorkflowMedia = media
	const admin = "dev:tenant-a:user-a:*"
	id, rev, err := a.CreateGeneratedImage(f.ownerCtx, uuid.NewString(), "test.png", "image/png", workflowPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	graph := func(fixed bool) any {
		args := map[string]any{"prompt": "test", "model_alias": "image-b"}
		if fixed {
			args["references"] = []any{workflow.MediaRef{AttachmentID: id, Revision: rev, MediaType: "image"}}
		}
		return workflowModelGraph("image.generate", map[string]any{"waive_confirmation": true, "arguments": args})
	}
	post := func(verb string, revision int, g any) {
		body := map[string]any{"code": "media-life"}
		if revision == 0 {
			body["name"] = "Media"
		} else {
			body["revision"] = revision
		}
		if g != nil {
			body["graph_json"] = g
		}
		f.expect(f.post("/api/v1/workflows/"+verb, admin, body), "")
	}
	check := func(want int64) {
		var got int64
		if err := f.fresh().Table("attachment_links").Where("attachment_id=? AND resource_type=?", id, "workflow.version").Count(&got).Error; err != nil || got != want {
			t.Fatalf("want %d links, got %d: %v", want, got, err)
		}
	}
	post("create", 0, graph(true))
	check(1)
	// Preview and a failing final op must leave this persisted attachment link
	// intact, including when an earlier operation in the batch would remove it.
	edit := map[string]any{"op": "remove_binding", "node": "generate", "mode": "media", "field": "0"}
	apply := func(dry bool, ops ...map[string]any) runnerReply {
		return f.post("/api/v1/workflows/apply", admin, map[string]any{"code": "media-life", "revision": 1, "dry_run": dry, "operations": ops})
	}
	f.expect(apply(true, edit), "")
	check(1)
	f.expect(apply(false, edit, map[string]any{"op": "remove_node", "node": "missing"}), "workflow.copilot.edit_invalid")
	check(1)
	f.expect(apply(false, edit), "")
	check(0)
	post("update", 2, graph(true))
	post("publish", 3, nil)
	check(1)
	post("update", 4, graph(true))
	check(2)
	post("update", 5, graph(false))
	check(1)
	post("delete", 6, nil)
	check(0)
}

func workflowPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
