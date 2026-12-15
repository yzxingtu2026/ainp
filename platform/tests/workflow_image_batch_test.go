package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/imagegeneration"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func batchPNG(t *testing.T, n int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, n+2, n+3))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWorkflowImageRequestMapping(t *testing.T) {
	ctx, _, svc := generationFixture(t)
	assets := generatedImageResolver{images: map[string][]byte{mediaID: batchPNG(t, 1), mediaID2: batchPNG(t, 2)}}
	svc.Assets = assets
	lookup := func(ctx context.Context, id string) (workflow.MediaRef, error) {
		img, err := assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: id})
		if err != nil {
			return workflow.MediaRef{}, err
		}
		return workflow.MediaRef{AttachmentID: id, Revision: img.Revision, MediaType: "image", MIME: img.MIME}, nil
	}
	var calls []aimodelruntime.ImageGenerateRequest
	svc.Image = imageRuntimeFunc(func(_ context.Context, r aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		for i := range r.References {
			r.References[i].Data = bytes.Clone(r.References[i].Data)
		}
		calls = append(calls, r)
		res := new(aimodelruntime.ImageGenerateResponse)
		for i := range r.N {
			res.Images = append(res.Images, aimodelruntime.GeneratedImage{Data: batchPNG(t, i), MediaType: "image/png"})
		}
		return res, nil
	})
	run := func(args, mapping map[string]any, scope *workflow.ItemScope) workflow.MediaOutput {
		t.Helper()
		n := workflow.Node{Type: "image.generate", Config: map[string]any{"waive_confirmation": true, "arguments": args, "mapping": mapping}}
		if err := svc.Validate(ctx, n); err != nil {
			t.Fatal(err)
		}
		raw, err := workflow.Arguments(n, json.RawMessage(`{"n":4,"model":"image-b","wm":false,"w":1024,"format":"png","photo":"`+mediaID+`"}`), nil, scope)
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
		out, err := svc.Generate(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	legacy := run(map[string]any{"prompt": "旧图"}, nil, nil)
	wantID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(imagegeneration.TaskType+":"+auth.MustFromContext(ctx).WorkflowNodeRunID)).String()
	if legacy.AttachmentID != wantID || calls[0].N != 1 || calls[0].ModelAlias != "image-a" || calls[0].Watermark != nil {
		t.Fatal("legacy default or identity changed")
	}
	run(map[string]any{"prompt": "产品\n\n  正面", "size": "${$input/w}x1024", "output_format": "${$input/format}", "background": "transparent"}, map[string]any{"n": "$input/n"}, nil)
	if r := calls[1]; r.Prompt != "产品\n\n  正面" || r.N != 4 || r.Size != "1024x1024" || r.OutputFormat != "png" || r.Background != "transparent" || r.Target == nil || len(r.References) != 0 {
		t.Fatal("text parameters lost")
	}
	run(map[string]any{"prompt": "单图", "references": []any{map[string]any{"path": "$input/photo"}}}, map[string]any{"model_alias": "$input/model", "watermark": "$input/wm"}, nil)
	run(map[string]any{"prompt": "分镜 ${$index}\n  ${$item/scene}", "model_alias": "image-b", "references": []any{map[string]any{"path": "$item/photos"}}, "size": "1024x1024", "output_format": "jpeg", "background": "opaque"}, map[string]any{"watermark": "$item/wm", "model_alias": "$item/model"}, &workflow.ItemScope{Index: 2, Item: json.RawMessage(fmt.Sprintf(`{"scene":"侧面","photos":[%q,%q],"wm":false,"model":"image-b"}`, mediaID2, mediaID))})
	if r := calls[2]; len(r.References) != 1 || !bytes.Equal(r.References[0].Data, assets.images[mediaID]) || r.Watermark == nil || *r.Watermark {
		t.Fatal("single reference or explicit false lost")
	}
	if r := calls[3]; r.ModelAlias != "image-b" || r.Prompt != "分镜 2\n  侧面" || r.N != 1 || r.Watermark == nil || *r.Watermark || r.Size != "1024x1024" || r.OutputFormat != "jpeg" || r.Background != "opaque" || len(r.References) != 2 || !bytes.Equal(r.References[0].Data, assets.images[mediaID2]) || !bytes.Equal(r.References[1].Data, assets.images[mediaID]) {
		t.Fatal("iteration references or model parameters changed")
	}
	run(map[string]any{"prompt": "比例", "model_alias": "router", "size": "2K", "aspect_ratio": "1:1"}, nil, nil)
	if calls[4].AspectRatio != "1:1" || calls[4].Size != "2K" {
		t.Fatal("router fields lost")
	}
}

func TestWorkflowImageBatchRecovery(t *testing.T) {
	for _, tc := range []struct {
		name           string
		returned, fail int
		badMIME        bool
	}{
		{"complete", 4, 0, false}, {"short", 2, 0, false}, {"empty", 0, 0, false}, {"save-third", 4, 3, false}, {"bad-mime", 4, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _, svc := generationFixture(t)
			stored := map[string][]byte{}
			svc.Assets = generatedImageResolver{images: stored}
			calls, saves, checkpoint := 0, 0, 0
			svc.Image = imageRuntimeFunc(func(_ context.Context, r aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
				calls++
				res := new(aimodelruntime.ImageGenerateResponse)
				for i := range tc.returned {
					mime := "image/png"
					if tc.badMIME && i == 2 {
						mime = "image/jpeg"
					}
					res.Images = append(res.Images, aimodelruntime.GeneratedImage{MediaType: mime, Data: batchPNG(t, i)})
				}
				return res, nil
			})
			svc.SaveImage = func(_ context.Context, id, _, _ string, data []byte) (string, string, error) {
				saves++
				if checkpoint != tc.returned {
					t.Fatal("missing return count before storage")
				}
				if tc.fail == saves {
					return "", "", errors.New("private storage error")
				}
				stored[id] = bytes.Clone(data)
				return id, fmt.Sprintf("%x", sha256.Sum256(data)), nil
			}
			n := 4
			req := workflow.MediaRequest{Kind: "image.generate", WaiveConfirmation: true, Arguments: workflow.MediaArguments{Prompt: "batch", N: &n}, RecordCount: func(count int) error { checkpoint = count; return nil }}
			out, err := svc.Generate(ctx, req)
			partial := tc.fail != 0 || tc.badMIME
			if (err != nil) != (partial || tc.returned == 0) || out.Count != len(stored) || out.ReturnedCount != tc.returned || calls != 1 {
				t.Fatalf("first result: %+v, %v", out, err)
			}
			if partial && (len(stored) != 3 || !strings.Contains(err.Error(), "3") || strings.Contains(err.Error(), "private") || out.Images[2].Width != 5) {
				t.Fatal("failure was hidden or a later image discarded", err)
			}
			if tc.returned > 0 && (out.RequestedCount != 4 || out.AttachmentID != out.Images[0].AttachmentID) {
				t.Fatal("missing count or first result")
			}
			if tc.returned == 0 && !strings.Contains(err.Error(), "未返回") {
				t.Fatal(err)
			}
			req.Resume = true
			req.ReturnedCount = checkpoint
			recovered, err := svc.Generate(ctx, req)
			if (err != nil) != (partial || tc.returned == 0) || calls != 1 || !reflect.DeepEqual(out, recovered) {
				t.Fatalf("unsafe recovery: %+v %v, calls=%d", recovered, err, calls)
			}
			if tc.name == "short" {
				req.ReturnedCount = 0
				if _, err = svc.Generate(ctx, req); err == nil || calls != 1 {
					t.Fatal("accepted a partial batch without a checkpoint")
				}
			}
		})
	}
}

func TestWorkflowImageInvalidInputsNeverGenerate(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	svc.Image = imageRuntimeFunc(func(context.Context, aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		t.Fatal("unexpected paid call")
		return nil, nil
	})
	node := workflow.Node{Type: "image.generate"}
	if _, err := workflow.NewMediaRequest(node, json.RawMessage(`{"prompt":"test"}`)); err == nil {
		t.Fatal("missing paid authorization")
	}
	if _, err := svc.Generate(ctx, workflow.MediaRequest{Kind: node.Type, Arguments: workflow.MediaArguments{Prompt: "test"}}); err == nil {
		t.Fatal("waiver bypass")
	}
	svc.Assets = generatedImageResolver{images: map[string][]byte{mediaID: []byte("invalid")}}
	for _, raw := range []string{`{"prompt":"ok","n":"4"}`, `{"prompt":"ok","n":null}`, `{"prompt":"ok","model_alias":""}`, `{"prompt":"ok","model_alias":"image-b","watermark":"false"}`, `{"prompt":"ok","references":[]}`, fmt.Sprintf(`{"prompt":"ok","model_alias":"image-b","references":[{"attachment_id":%q,"revision":"%x","media_type":"image"}]}`, mediaID, sha256.Sum256([]byte("invalid")))} {
		if _, err := generateMedia(ctx, svc, node.Type, json.RawMessage(raw)); err == nil {
			t.Fatal("invalid input admitted")
		}
	}
	delete(models, "image-a")
	if _, err := generateMedia(ctx, svc, node.Type, json.RawMessage(`{"prompt":"ok"}`)); err == nil {
		t.Fatal("revoked default accepted")
	}
}

func TestWorkflowImageAdapterShortfallPolicy(t *testing.T) {
	body := `{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(workflowPNG(t)) + `","media_type":"image/png"}]}`
	client := imageHTTPClient(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	router := openRouterImageInput()
	router.Model.Limits.ImageParameters["n"] = imageParam("range", 1, 4)
	for _, tc := range []struct {
		adapter aimodelruntime.ImageAdapter
		input   aimodelruntime.ImageAdapterRequest
	}{
		{aimodelruntime.NewOpenAICompatibleImageAdapter(client), imageAdapterInput("https://example.org")},
		{aimodelruntime.NewOpenRouterImageAdapter(client), router},
	} {
		tc.input.Request.N = 4
		if _, err := tc.adapter.Generate(context.Background(), tc.input); err == nil {
			t.Fatal("assistant policy changed")
		}
		tc.input.Request.AllowFewer = true
		res, err := tc.adapter.Generate(context.Background(), tc.input)
		if err != nil || len(res.Images) != 1 {
			t.Fatal("short response discarded", err)
		}
	}
}

// Exercise the same worker and attachment service for both kinds of draft execution.
func TestWorkflowImageDraftAndDebugIntegration(t *testing.T) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	if err := f.fresh().Create(&model.RolePermission{ID: uuid.NewString(), RoleID: "run-role", Permission: "workflow.update"}).Error; err != nil {
		t.Fatal(err)
	}
	a := f.platform.App
	_, _, svc := generationFixture(t)
	svc.Assets, svc.SaveImage, svc.LookupMedia = a.AIAssetResolver, a.CreateGeneratedImage, a.WorkflowAttachments
	calls := 0
	svc.Image = imageRuntimeFunc(func(_ context.Context, r aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		calls++
		if r.N != 4 || r.Prompt != "商品\n  正面" || r.ModelAlias != "image-a" || r.Background != "opaque" {
			return nil, errors.New("unexpected request")
		}
		res := new(aimodelruntime.ImageGenerateResponse)
		for i := range r.N {
			res.Images = append(res.Images, aimodelruntime.GeneratedImage{Data: batchPNG(t, i), MediaType: "image/png"})
		}
		return res, nil
	})
	a.WorkflowMedia = svc
	cfg := map[string]any{"waive_confirmation": true, "arguments": map[string]any{"prompt": "商品\n  ${$input/scene}", "n": 4, "background": "opaque"}}
	const path = "/api/v1/workflows/"
	const code = "image-debug"
	f.expect(f.post(path+"create", "dev:tenant-a:user-a:*", map[string]any{"code": code, "name": code, "graph_json": workflowModelGraph("image.generate", cfg)}), "")
	handler, ok := a.Jobs.Registry.Handler(studio.RunJobType)
	if !ok {
		t.Fatal("missing workflow handler")
	}
	for _, verb := range []string{"draft_run", "node_debug"} {
		body := map[string]any{"code": code, "revision": 1, "input": map[string]any{"scene": "正面"}}
		if verb == "node_debug" {
			body["node_id"] = "generate"
		}
		reply := f.post(path+verb, token, body)
		f.expect(reply, "")
		var run studio.WorkflowRun
		if err := json.Unmarshal(reply.Data, &run); err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(studio.RunRequest{RunID: run.ID})
		if err := handler.Handle(f.ownerCtx, job.Envelope{ID: uuid.NewString(), TenantID: "tenant-a", ActorID: "user-a", Attempt: 1}, payload, nil); err != nil {
			t.Fatal(verb, err)
		}
		var row studio.WorkflowNodeRun
		if err := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx).Where("run_id=? AND node_id=?", run.ID, "generate").First(&row).Error; err != nil {
			t.Fatal(err)
		}
		var out workflow.MediaOutput
		if row.Status != studio.Succeeded || json.Unmarshal(row.OutputJSON, &out) != nil || out.Count != 4 || len(out.Images) != 4 || out.ReturnedCount != 4 {
			t.Fatal(verb, row.Status, row.Error)
		}
		for i, item := range out.Images {
			asset, err := svc.Assets.Resolve(f.ownerCtx, aimodelruntime.AssetResolveRequest{AttachmentID: item.AttachmentID, Purpose: "image_reference"})
			if err != nil || asset == nil || asset.Revision != item.Revision || !bytes.Equal(asset.Data, batchPNG(t, i)) || item.AttachmentID != imagegeneration.AttachmentID(row.ID, i) {
				t.Fatal(verb, i, err)
			}
		}
	}
	if calls != 2 {
		t.Fatal("wrong paid call count", calls)
	}
}
