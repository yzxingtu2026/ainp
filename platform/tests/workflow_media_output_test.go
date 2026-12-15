package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/audit"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowMediaMeasuredImages(t *testing.T) {
	ctx, _, svc := generationFixture(t)
	stored := map[string][]byte{}
	svc.SaveImage = func(_ context.Context, id, _, _ string, data []byte) (string, string, error) {
		stored[id] = bytes.Clone(data)
		return id, fmt.Sprintf("%x", sha256.Sum256(data)), nil
	}
	svc.Image = imageRuntimeFunc(func(_ context.Context, r aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		var res aimodelruntime.ImageGenerateResponse
		for i := range r.N {
			var buf bytes.Buffer
			if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, i+2, i+3))); err != nil {
				t.Fatal(err)
			}
			res.Images = append(res.Images, aimodelruntime.GeneratedImage{Data: buf.Bytes(), MediaType: "image/png"})
		}
		return &res, nil
	})
	for _, n := range []int{1, 2} {
		out, err := svc.Generate(ctx, "image.generate", json.RawMessage(fmt.Sprintf(`{"prompt":"fixture","n":%d,"size":"1024x1024"}`, n)))
		if err != nil || out.Count != n || len(out.Images) != n || out.Media == nil || out.GeneratedAttachment != out.Images[0] || *out.Media != out.Images[0] {
			t.Fatal("incorrect image count or first item", err)
		}
		for i, item := range out.Images {
			data := stored[item.AttachmentID]
			if item.Width != i+2 || item.Height != i+3 || item.FileSize != int64(len(data)) || item.MIMEType != "image/png" || item.Revision != fmt.Sprintf("%x", sha256.Sum256(data)) {
				t.Fatal("measurements do not match saved bytes", i)
			}
		}
		raw, _ := json.Marshal(out)
		g, registry := iterationGraph(t)
		g.Nodes[1].Type = "image.generate"
		g.Nodes[1].Config = map[string]any{"waive_confirmation": true, "arguments": map[string]any{"prompt": "fixture"}}
		g.Nodes[2].Config["input"] = "$nodes/accounts/images"
		detail := g.Nodes[2].Config["graph"].(map[string]any)["nodes"].([]any)[0].(map[string]any)
		detail["config"].(map[string]any)["mapping"] = map[string]any{"id": "$item/attachment_id"}
		if err = registry.ValidateOutput("image.generate", raw); err != nil {
			t.Fatal(err)
		}
		if !registry.ValidOutputPath(g, "$nodes/accounts/images/0/width", nil) || registry.ValidOutputPath(g, "$nodes/accounts/duration", nil) || registry.ValidOutputPath(g, "$nodes/accounts/images/0/url", nil) {
			t.Fatal("unexpected image variable paths")
		}
		store := new(workflowTestStore)
		program, err := workflowgraph.Compile(ctx, g, registry, &iterationExecutor{input: raw}, store)
		if err != nil {
			t.Fatal(err)
		}
		results, err := program.Run(ctx, "image-loop")
		if err != nil {
			t.Fatal(err)
		}
		end, err := g.RunOutput(results)
		var mapped struct{ IDs []string }
		if err != nil || json.Unmarshal(end, &mapped) != nil || len(mapped.IDs) != n {
			t.Fatal("end mapping failed", err)
		}
		for i, id := range mapped.IDs {
			if id != out.Images[i].AttachmentID {
				t.Fatal("iteration order changed")
			}
		}
		parents := workflow.Outputs{"draw": string(raw)}
		mapping := map[string]any{"references": "$nodes/draw/images"}
		args, err := workflow.Arguments(workflow.Node{Type: "image.generate", Config: map[string]any{"mapping": mapping}}, nil, parents)
		if err != nil {
			t.Fatal(err)
		}
		pinned, err := workflow.PinMediaArguments(ctx, args, func(_ context.Context, id string) (workflow.MediaRef, error) {
			return workflow.MediaRef{AttachmentID: id, MediaType: "image", MIME: "image/png", Revision: fmt.Sprintf("%x", sha256.Sum256(stored[id]))}, nil
		})
		if err != nil || bytes.Contains(pinned, []byte("width")) || bytes.Contains(pinned, []byte("url")) {
			t.Fatal("pinning an enriched image failed", err)
		}
	}
}

func TestWorkflowMediaVideoAndLegacy(t *testing.T) {
	ctx, models, svc := generationFixture(t)
	svc.Settings, _ = newVideoTestSettings(t)
	data, err := os.ReadFile("testdata/video-fixture.mp4")
	if err != nil {
		t.Fatal(err)
	}
	adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: data, MediaType: "video/mp4"}}
	svc.Video = fakeVideoRuntime{adapter: adapter, model: models["ark"]}
	var saved *aimodelruntime.ContentPart
	svc.SaveVideo = func(_ context.Context, id, _, mime string, data []byte) (string, string, error) {
		revision := fmt.Sprintf("%x", sha256.Sum256(data))
		saved = &aimodelruntime.ContentPart{VideoAttachmentID: id, AttachmentRevision: revision, Video: &aimodelruntime.VideoMetadata{ThumbReady: true, Width: 32, Height: 24, DurationMS: 1250, SizeBytes: int64(len(data)), MediaType: mime}}
		return id, revision, nil
	}
	svc.LookupVideo = func(context.Context, string) (*aimodelruntime.ContentPart, error) { return saved, nil }
	out, err := svc.Generate(ctx, "video.generate", json.RawMessage(`{"prompt":"fixture","model_alias":"ark","duration":5,"generate_audio":true}`))
	if err != nil || out.Duration == nil || *out.Duration != 1.25 || out.FPS == nil || *out.FPS <= 0 || out.HasAudio == nil || *out.HasAudio || out.Cover == nil || out.Cover.ID != out.AttachmentID || out.Cover.Variant != "thumb" || out.Width != 32 || out.Height != 24 || out.MIMEType != "video/mp4" || out.FileSize != int64(len(data)) {
		t.Fatal("video should use stored metadata and source tracks", err)
	}
	g, registry := iterationGraph(t)
	g.Nodes[1].Type = "video.generate"
	if !registry.ValidOutputPath(g, "$nodes/accounts/fps", nil) || registry.ValidOutputPath(g, "$nodes/accounts/images", nil) {
		t.Fatal("invalid video paths")
	}
	raw, _ := json.Marshal(out)
	if err = registry.ValidateOutput("video.generate", raw); err != nil {
		t.Fatal(err)
	}
	missing, _ := workflow.VideoOutput(out.GeneratedAttachment, workflow.VideoProperties{})
	raw, _ = json.Marshal(missing)
	for _, key := range []string{"duration", "fps", "has_audio"} {
		if !bytes.Contains(raw, []byte(`"`+key+`":null`)) {
			t.Fatal("missing measurement", key)
		}
	}
	for _, kind := range []string{"image.generate", "video.generate"} {
		legacy := json.RawMessage(`{"attachment_id":"` + mediaID + `"}`)
		if err := registry.ValidateOutput(kind, legacy); err != nil {
			t.Fatal(err)
		}
		mapped, err := workflow.Arguments(workflow.Node{Type: "end", Config: map[string]any{"mapping": map[string]any{"asset": "$nodes/old/attachment_id"}}}, nil, workflow.Outputs{"old": string(legacy)})
		if err != nil || !bytes.Contains(mapped, []byte(mediaID)) {
			t.Fatal("legacy ID no longer resolves")
		}
	}
}

func TestWorkflowMediaOriginalTransferIntegration(t *testing.T) {
	f := newSandboxExecFixture(t)
	data := workflowPNG(t)
	id, revision, err := f.platform.App.CreateGeneratedImage(f.ownerCtx, mediaID, "fixture.png", "image/png", data)
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/workflows/media_resolve"
	const owner = "dev:tenant-a:user-a:*"
	body := map[string]string{"attachment_id": id, "revision": revision}
	reply := f.post(path, owner, body)
	f.expect(reply, "")
	var delivery workflow.MediaDelivery
	if json.Unmarshal(reply.Data, &delivery) != nil || delivery.OriginalURL != nil || delivery.URLExpiresAt == "" || delivery.Revision != revision {
		t.Fatal("incorrect delivery")
	}
	res, err := http.Get(f.server.URL + delivery.URL)
	if err != nil {
		t.Fatal("original transfer failed")
	}
	defer res.Body.Close()
	got, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 || !bytes.Equal(got, data) {
		t.Fatal("download did not return original bytes")
	}
	for _, other := range []string{"dev:tenant-b:user-a:*", "dev:tenant-a:user-b:*"} {
		if f.post(path, other, body).Code == 0 {
			t.Fatal("unauthorized download")
		}
	}
	body["revision"] = strings.Repeat("0", 64)
	if f.post(path, owner, body).Code == 0 {
		t.Fatal("stale revision accepted")
	}
}

func TestWorkflowMediaPersistenceIntegration(t *testing.T) {
	f := workflowModelFixture(t)
	token := workflowOwnerToken(t, f)
	a := f.platform.App
	_, _, media := generationFixture(t)
	media.SaveImage, media.LookupMedia = a.CreateGeneratedImage, a.WorkflowAttachments
	media.Image = imageRuntimeFunc(func(context.Context, aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
		return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{MediaType: "image/png", Data: workflowPNG(t)}}}, nil
	})
	a.WorkflowMedia = sourceFixture{MediaRuntime: media, allowed: true, expiry: time.Now().Add(time.Minute)}
	run, row, err := executeModelWorkflow(t, f, token, "image.generate", map[string]any{"waive_confirmation": true, "mapping": map[string]string{"prompt": "$input/request"}}, "fixture")
	if err != nil || row.Status != studio.Succeeded {
		t.Fatal("media worker did not finish", err)
	}
	var output workflow.MediaOutput
	if json.Unmarshal(row.OutputJSON, &output) != nil || output.Revision == "" {
		t.Fatal("expected durable media")
	}
	const admin = "dev:tenant-a:user-a:*"
	reply := f.post("/api/v1/workflows/media_resolve", admin, map[string]string{"attachment_id": output.AttachmentID, "revision": output.Revision})
	f.expect(reply, "")
	if !bytes.Contains(reply.Data, []byte(mediaMarker)) {
		t.Fatal("expected signed source in authorized response")
	}
	history := f.post("/api/v1/workflows/run_get", admin, studio.RunRequest{RunID: run.ID})
	f.expect(history, "")
	var persisted studio.WorkflowRun
	var checkpoint struct{ Checkpoint []byte }
	db := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx)
	if err = db.Model(&studio.WorkflowRun{}).Select("checkpoint").Where("id=?", run.ID).Take(&checkpoint).Error; err != nil {
		t.Fatal(err)
	}
	var nodes []studio.WorkflowNodeRun
	var records []audit.Record
	if err = db.First(&persisted, "id=?", run.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Where("run_id=?", run.ID).Find(&nodes).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Where("action_id=?", "workflow.media_resolve").Find(&records).Error; err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal([]any{persisted, nodes, records, history.Data})
	if err != nil || len(nodes) == 0 || bytes.Contains(raw, []byte(mediaMarker)) || bytes.Contains(raw, []byte("?token=")) || bytes.Contains(checkpoint.Checkpoint, []byte(mediaMarker)) {
		t.Fatal("delivery leaked into storage, history or audit", err)
	}
}
