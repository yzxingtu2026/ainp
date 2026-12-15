package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type inspectVideoSubmit struct {
	aimodelruntime.VideoRuntime
	check func(aimodelruntime.VideoGenerateRequest)
}

func (r inspectVideoSubmit) Submit(ctx context.Context, req aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	r.check(req)
	return r.VideoRuntime.Submit(ctx, req)
}

func TestWorkflowVideoGenerationModes(t *testing.T) {
	example, err := os.ReadFile("testdata/workflow/image-to-video-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	registry := new(workflow.Registry)
	if err := workflow.RegisterBuiltins(registry); err != nil {
		t.Fatal(err)
	}
	g, err := workflow.LoadGraph(example, registry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflowgraph.Compile(t.Context(), g, registry, new(iterationExecutor), new(workflowTestStore)); err != nil {
		t.Fatal(err)
	}
	clip, err := os.ReadFile("testdata/video-fixture.mp4")
	if err != nil {
		t.Fatal(err)
	}
	assets := generatedImageResolver{map[string][]byte{mediaID: videoTestFrame(t), mediaID2: batchPNG(t, 244)}}
	lookup := func(ctx context.Context, id string) (workflow.MediaRef, error) {
		asset, err := assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: id})
		if err != nil {
			return workflow.MediaRef{}, err
		}
		return workflow.MediaRef{AttachmentID: id, Revision: asset.Revision, MediaType: "image", MIME: asset.MIME}, nil
	}
	first, _ := lookup(t.Context(), mediaID)
	second, _ := lookup(t.Context(), mediaID2)
	images, err := workflow.ImageOutput([]workflow.GeneratedAttachment{{MediaRef: first}, {MediaRef: second}})
	if err != nil {
		t.Fatal(err)
	}
	upstream, _ := json.Marshal(images)
	item, _ := json.Marshal(second)
	rolePath := func(role, path string) any { return map[string]any{"role": role, "path": path} }
	for _, tc := range []struct {
		name, alias string
		rows        []any
		ids, roles  []string
	}{
		{"text", "ark", nil, nil, nil},
		{"upstream-first", "ark", []any{rolePath("first_frame", "$nodes/draw/media")}, []string{mediaID}, []string{"first_frame"}},
		{"first-last", "ark", []any{rolePath("first_frame", "$nodes/draw/images/0"), rolePath("last_frame", "$input/last")}, []string{mediaID, mediaID2}, []string{"first_frame", "last_frame"}},
		{"ordered-images", "ark", []any{rolePath("reference_image", "$nodes/draw/images")}, []string{mediaID, mediaID2}, []string{"reference_image", "reference_image"}},
		{"iteration", "ark", []any{rolePath("reference_image", "$item")}, []string{mediaID2}, []string{"reference_image"}},
		{"wan-text", "video-default", nil, nil, nil},
		{"wan-first", "video-default", []any{rolePath("first_frame", "$nodes/draw/media")}, []string{mediaID}, []string{"first_frame"}},
		{"wan-first-last", "video-default", []any{rolePath("first_frame", "$nodes/draw/images/0"), rolePath("last_frame", "$input/last")}, []string{mediaID, mediaID2}, []string{"first_frame", "last_frame"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, models, svc := generationFixture(t)
			svc.Assets = assets
			svc.Settings, _ = newVideoTestSettings(t)
			n := g.Nodes[2]
			prompt := "保持主体一致\n  ${$input/scene}"
			expectedPrompt := "保持主体一致\n  向右"
			var scope []*workflow.ItemScope
			if tc.name == "iteration" {
				prompt, expectedPrompt = "镜头\n  ${$index}", "镜头\n  3"
				scope = []*workflow.ItemScope{{Item: item, Index: 3}}
			}
			args := map[string]any{"prompt": prompt, "watermark": false}
			seconds, resolution, ratio := -1, "720p", "adaptive"
			if tc.alias == "ark" {
				args["generate_audio"] = false
			} else {
				seconds, resolution, ratio = 5, "720P", ""
				if len(tc.rows) == 0 {
					ratio = "16:9"
				}
			}
			if ratio != "" {
				args["ratio"] = ratio
			}
			args["resolution"] = resolution
			if len(tc.rows) > 0 {
				args["references"] = tc.rows
			}
			mapping := map[string]any{"duration": "$input/seconds", "model_alias": "$input/model"}
			if len(scope) > 0 {
				mapping = nil
				args["duration"], args["model_alias"] = seconds, tc.alias
			}
			n.Config = map[string]any{"arguments": args, "mapping": mapping, "waive_confirmation": true}
			if err := svc.Validate(ctx, n); err != nil {
				t.Fatal(err)
			}
			input, _ := json.Marshal(map[string]any{"last": second, "seconds": seconds, "model": tc.alias, "scene": "向右"})
			raw, err := workflow.Arguments(n, input, workflow.Outputs{"draw": string(upstream)}, scope...)
			if err != nil {
				t.Fatal(err)
			}
			raw, err = workflow.PinMediaArguments(ctx, raw, lookup)
			if err != nil {
				t.Fatal(err)
			}
			req, err := workflow.NewMediaRequest(n, raw)
			if err != nil {
				t.Fatal(err)
			}
			adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: clip, MediaType: "video/mp4"}}
			var stages []aimodelruntime.VideoStage
			req.ObserveVideo = func(_ context.Context, e aimodelruntime.VideoTaskEvent) error {
				stages = append(stages, e.Stage)
				return nil
			}
			svc.Video = inspectVideoSubmit{fakeVideoRuntime{adapter, models[tc.alias]}, func(r aimodelruntime.VideoGenerateRequest) {
				if r.ModelAlias != tc.alias || r.Prompt != expectedPrompt || r.Duration != seconds || r.Resolution != resolution || r.Ratio != ratio {
					t.Fatal("incorrect model, prompt or video dimensions")
				}
				if r.Watermark == nil || *r.Watermark || (r.GenerateAudio != nil) != (tc.alias == "ark") || r.GenerateAudio != nil && *r.GenerateAudio {
					t.Fatal("incorrect optional flags")
				}
				if len(r.References) != len(tc.ids) {
					t.Fatal("incorrect reference count")
				}
				for i, ref := range r.References {
					if string(ref.Role) != tc.roles[i] || ref.MediaType != "image/png" || !bytes.Equal(ref.Data, assets.images[tc.ids[i]]) {
						t.Fatal("wrong role or attachment version", i)
					}
				}
			}}
			out, err := svc.Generate(ctx, req)
			if err != nil || len(adapter.Submissions) != 1 || out.AttachmentID != aimodelruntime.VideoAttachmentID("node") || out.Revision == "" || !slices.Equal(stages, []aimodelruntime.VideoStage{"submitting", "submitted", "downloading", "saving"}) {
				t.Fatal(out.AttachmentID, stages, err)
			}
			snapshot, _ := json.Marshal(out)
			end, err := workflow.Arguments(g.Nodes[3], nil, workflow.Outputs{"clip": string(snapshot)})
			if err != nil || !bytes.Contains(end, []byte(out.AttachmentID)) {
				t.Fatal(string(end), err)
			}
		})
	}
}

func TestWorkflowVideoInvalidSourcesNeverSubmit(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	svc.Settings, _ = newVideoTestSettings(t)
	svc.Assets = generatedImageResolver{map[string][]byte{mediaID: testPNG, mediaID2: testPNG}}
	paid := 0
	svc.Video = inspectVideoSubmit{check: func(aimodelruntime.VideoGenerateRequest) { paid++; t.Fatal("unexpected Submit") }}
	ref := func(id, role string) workflow.MediaReference {
		return workflow.MediaReference{MediaRef: workflow.MediaRef{AttachmentID: id, Revision: fmt.Sprintf("%x", sha256.Sum256(testPNG)), MediaType: "image", MIME: "image/png"}, Role: aimodelruntime.VideoReferenceRole(role)}
	}
	first, last, r := ref(mediaID, "first_frame"), ref(mediaID2, "last_frame"), ref(mediaID, "reference_image")
	for _, tc := range []struct {
		alias      string
		refs       []workflow.MediaReference
		authorized bool
	}{
		{"ark", []workflow.MediaReference{last, first}, true},
		{"ark", []workflow.MediaReference{last}, true},
		{"ark", []workflow.MediaReference{r, r}, true},
		{"ark", []workflow.MediaReference{ref(mediaID, "wrong")}, true},
		{"ark", []workflow.MediaReference{ref("revoked", "first_frame")}, true},
		{"missing", nil, true},
		{"ark", nil, false},
		{"video-default", []workflow.MediaReference{first}, true},
		{"video-default", []workflow.MediaReference{r}, true},
	} {
		_, err := svc.Generate(ctx, workflow.MediaRequest{Kind: "video.generate", WaiveConfirmation: tc.authorized, Arguments: workflow.MediaArguments{Prompt: "fixture", ModelAlias: tc.alias, References: tc.refs}})
		if err == nil {
			t.Fatal("invalid video input accepted", tc.alias)
		}
	}
	models["ark"].Limits.MaxInputImages = 1
	_, err := svc.Generate(ctx, workflow.MediaRequest{Kind: "video.generate", WaiveConfirmation: true, Arguments: workflow.MediaArguments{Prompt: "fixture", ModelAlias: "ark", References: []workflow.MediaReference{r, ref(mediaID2, "reference_image")}}})
	if err == nil || paid != 0 {
		t.Fatal("deployment reference limit ignored")
	}
}

func TestWorkflowVideoWanTaskModes(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	model := models["video-default"]
	first := []any{map[string]any{"path": "$nodes/draw/media", "role": "first_frame"}}
	for _, tc := range []struct {
		model string
		refs  []any
		valid bool
	}{
		{"wan2.7-i2v", first, true}, {"wan2.7-i2v", nil, false},
		{"wan2.7-t2v", first, false}, {"wan2.7-t2v", nil, true},
	} {
		model.RemoteModelID = tc.model
		args := map[string]any{"model_alias": "video-default", "prompt": "clip"}
		if tc.refs != nil {
			args["references"] = tc.refs
		}
		err := svc.Validate(ctx, workflow.Node{Type: "video.generate", Config: map[string]any{"arguments": args}})
		if (err == nil) != tc.valid {
			t.Fatal(tc.model, tc.refs, err)
		}
	}
}
