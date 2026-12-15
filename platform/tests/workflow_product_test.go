package tests

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	mp4 "github.com/abema/go-mp4"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
)

func productFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/workflow/product/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func productHash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

type productShot struct {
	Scene    string              `json:"scene"`
	Camera   string              `json:"camera"`
	Duration int                 `json:"duration"`
	Model    string              `json:"video_model"`
	Photos   []workflow.MediaRef `json:"photos"`
}

type productInput struct {
	Shots []productShot `json:"shots"`
}

func productStory(t *testing.T, product, detail workflow.MediaRef) productInput {
	t.Helper()
	var in productInput
	if err := json.Unmarshal(productFile(t, "shots.json"), &in); err != nil || len(in.Shots) != 3 {
		t.Fatal("invalid shots", err)
	}
	for i := range in.Shots {
		in.Shots[i].Photos = []workflow.MediaRef{product}
	}
	in.Shots[1].Photos = append(in.Shots[1].Photos, detail)
	return in
}

// Both test topologies use the same byte-checking provider. No network fallback.
type productProvider struct {
	fakeVideoRuntime
	story                      productInput
	imagePrompts, videoPrompts [3]string
	frames, clips              [3][]byte
	draws                      int
	failDownload               bool
}

func productService(t *testing.T) (context.Context, *workflowmedia.Service, *productProvider) {
	t.Helper()
	ctx, models, svc := generationFixture(t)
	ref := func(id, name string) workflow.MediaRef {
		return workflow.MediaRef{AttachmentID: id, MIME: "image/png", MediaType: "image", Revision: productHash(productFile(t, name))}
	}
	p := &productProvider{
		fakeVideoRuntime: fakeVideoRuntime{new(aimodelruntime.FakeVideoAdapter), models["ark"]},
		story:            productStory(t, ref(mediaID, "product.png"), ref(mediaID2, "detail.png")),
	}
	for i, shot := range p.story.Shots {
		p.imagePrompts[i] = "保持参考图中杯身和日出图案一致。\n" + shot.Scene
		p.videoPrompts[i] = shot.Scene + "\n运镜：" + shot.Camera
		p.frames[i] = productFile(t, fmt.Sprintf("frame-%d.png", i+1))
		p.clips[i] = productFile(t, fmt.Sprintf("clip-%d.mp4", i+1))
	}
	svc.Settings, _ = newVideoTestSettings(t)
	svc.Image, svc.Video = imageRuntimeFunc(p.draw), p
	return ctx, svc, p
}

func (p *productProvider) draw(_ context.Context, r aimodelruntime.ImageGenerateRequest) (*aimodelruntime.ImageGenerateResponse, error) {
	i := p.draws
	p.draws++
	if i >= 3 || len(p.adapter.Submissions) != i {
		return nil, errors.New("unexpected image call")
	}
	shot := p.story.Shots[i]
	if r.ModelAlias != "image-b" || r.Prompt != p.imagePrompts[i] || r.N != 1 || r.Watermark == nil || *r.Watermark || len(r.References) != len(shot.Photos) {
		return nil, errors.New("unexpected image parameters")
	}
	for j, ref := range r.References {
		if productHash(ref.Data) != shot.Photos[j].Revision {
			return nil, errors.New("incorrect image or order")
		}
	}
	return &aimodelruntime.ImageGenerateResponse{Images: []aimodelruntime.GeneratedImage{{MediaType: "image/png", Data: bytes.Clone(p.frames[i])}}}, nil
}

func (p *productProvider) Submit(ctx context.Context, r aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	i := len(p.adapter.Submissions)
	if i >= 3 || p.draws != i+1 {
		return aimodelruntime.VideoTaskHandle{}, errors.New("unexpected submit")
	}
	shot := p.story.Shots[i]
	if r.ModelAlias != shot.Model || r.Prompt != p.videoPrompts[i] || r.Duration != shot.Duration ||
		r.GenerateAudio == nil || *r.GenerateAudio || r.Watermark == nil || *r.Watermark ||
		len(r.References) != 1 || r.References[0].Role != "first_frame" || !bytes.Equal(r.References[0].Data, p.frames[i]) {
		return aimodelruntime.VideoTaskHandle{}, errors.New("incorrect video or first frame")
	}
	ac := auth.MustFromContext(ctx)
	p.adapter.TaskID = "fake-" + ac.WorkflowNodeRunID
	p.adapter.Response = &aimodelruntime.VideoGenerateResponse{MediaType: "video/mp4", Data: p.clips[i]}
	if p.failDownload && i == 1 {
		p.adapter.FetchFail = errors.New(markedMediaURL)
	}
	h, err := p.fakeVideoRuntime.Submit(ctx, r)
	h.InvocationID = aimodelruntime.VideoInvocationID(ac.TenantID, ac.WorkflowNodeRunID)
	return h, err
}

func (p *productProvider) checkCalls(t *testing.T, want int) {
	t.Helper()
	a := p.adapter
	if p.draws != want || len(a.Submissions) != want || a.PollCalls != want || a.FetchCalls != want {
		t.Fatalf("draw/submit/poll/fetch = %d/%d/%d/%d, want %d each", p.draws, len(a.Submissions), a.PollCalls, a.FetchCalls, want)
	}
}

type productResult struct {
	Frames, Clips []workflow.GeneratedAttachment
	Durations     []int
}

func (p *productProvider) checkResult(t *testing.T, raw json.RawMessage) productResult {
	t.Helper()
	var out productResult
	if json.Unmarshal(raw, &out) != nil || len(out.Frames) != 3 || len(out.Clips) != 3 || !slices.Equal(out.Durations, []int{4, 5, 6}) || workflow.CheckMediaSnapshot(raw) != nil {
		t.Fatal("invalid ordered output")
	}
	for i, c := range out.Clips {
		f := out.Frames[i]
		if c.MIMEType != "video/mp4" || c.Revision != productHash(p.clips[i]) || f.MIMEType != "image/png" || f.Revision != productHash(p.frames[i]) || c.AttachmentID == "" || f.AttachmentID == "" {
			t.Fatalf("wrong result at %d", i)
		}
	}
	return out
}

type productExecutor struct {
	iterationExecutor
	svc    *workflowmedia.Service
	stages []aimodelruntime.VideoStage
}

func (e *productExecutor) ExecuteNode(ctx context.Context, n workflow.Node, parents workflow.Outputs) (json.RawMessage, error) {
	if !workflow.IsMediaNode(n) {
		return e.iterationExecutor.ExecuteNode(ctx, n, parents)
	}
	scope := workflow.CurrentItem(ctx)
	ac := *auth.MustFromContext(ctx)
	ac.WorkflowNodeRunID = fmt.Sprintf("%s-%d", n.ID, scope.Index)
	ctx = auth.WithContext(ctx, &ac)
	if err := e.svc.Validate(ctx, n); err != nil {
		return nil, err
	}
	raw, err := workflow.Arguments(n, nil, parents, scope)
	if err != nil {
		return nil, err
	}
	raw, err = workflow.PinMediaArguments(ctx, raw, e.svc.LookupMedia)
	if err != nil {
		return nil, err
	}
	req, err := workflow.NewMediaRequest(n, raw)
	if err != nil {
		return nil, err
	}
	req.ObserveVideo = func(_ context.Context, event aimodelruntime.VideoTaskEvent) error {
		e.stages = append(e.stages, event.Stage)
		return nil
	}
	out, err := e.svc.Generate(ctx, req)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

func productStorage(t *testing.T, svc *workflowmedia.Service) (map[string][]byte, map[string]*aimodelruntime.ContentPart) {
	t.Helper()
	images := map[string][]byte{mediaID: productFile(t, "product.png"), mediaID2: productFile(t, "detail.png")}
	svc.Assets = generatedImageResolver{images}
	svc.LookupMedia = func(_ context.Context, id string) (workflow.MediaRef, error) {
		data, ok := images[id]
		if !ok {
			return workflow.MediaRef{}, errors.New("not available")
		}
		return workflow.MediaRef{AttachmentID: id, Revision: productHash(data), MediaType: "image", MIME: "image/png"}, nil
	}
	svc.SaveImage = func(_ context.Context, id, _, _ string, data []byte) (string, string, error) {
		images[id] = bytes.Clone(data)
		return id, productHash(data), nil
	}
	videos := map[string]*aimodelruntime.ContentPart{}
	svc.LookupVideo = func(_ context.Context, id string) (*aimodelruntime.ContentPart, error) { return videos[id], nil }
	svc.SaveVideo = func(_ context.Context, id, _, mime string, data []byte) (string, string, error) {
		boxes, err := mp4.ExtractBoxesWithPayload(bytes.NewReader(data), nil, []mp4.BoxPath{{mp4.BoxTypeMoov(), mp4.BoxTypeMvhd()}})
		if err != nil || len(boxes) != 1 {
			return "", "", errors.New("missing video header")
		}
		h := boxes[0].Payload.(*mp4.Mvhd)
		if h.Timescale == 0 {
			return "", "", errors.New("invalid video timescale")
		}
		meta := &aimodelruntime.VideoMetadata{MediaType: mime, SizeBytes: int64(len(data)), DurationMS: int64(h.GetDuration() * 1000 / uint64(h.Timescale))}
		videos[id] = &aimodelruntime.ContentPart{VideoAttachmentID: id, AttachmentRevision: productHash(data), Video: meta}
		return id, productHash(data), nil
	}
	return images, videos
}

func TestWorkflowProductStory(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	r := new(workflow.Registry)
	if err := workflow.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	raw := productFile(t, "graph.json")
	g, err := workflow.LoadGraph(raw, r)
	if err != nil {
		t.Fatal(err)
	}
	exported, err := json.Marshal(g)
	if err != nil || workflow.CheckMediaSnapshot(exported) != nil || bytes.Contains(exported, []byte("attachment_id")) {
		t.Fatal("unsafe graph export")
	}
	g, err = workflow.LoadGraph(exported, r)
	if err != nil {
		t.Fatal(err)
	}
	// A shared image must travel with the current item. Direct access to
	// the outer input or trigger is invalid even when the value is identical.
	for _, path := range []string{"$input/shots/0/photos", "$nodes/start/shots/0/photos"} {
		invalid := bytes.Replace(raw, []byte("$item/photos"), []byte(path), 1)
		if bad, err := workflow.LoadGraph(invalid, r); err == nil {
			if _, err := workflowgraph.Compile(t.Context(), bad, r, nil, nil); err == nil {
				t.Fatal("accepted out-of-scope media path", path)
			}
		}
	}
	for _, tc := range []string{"missing-photo", "stale", "bad-duration", "download", "success"} {
		t.Run(tc, func(t *testing.T) {
			ctx, svc, p := productService(t)
			ctx = i18n.WithLang(ctx, "en")
			images, videos := productStorage(t, svc)
			input := mustJSON(p.story)
			switch tc {
			case "missing-photo":
				input = string(productFile(t, "shots.json"))
			case "stale":
				images[mediaID2] = images[mediaID]
			case "bad-duration":
				input = strings.Replace(input, `"duration":6`, `"duration":"6"`, 1)
			case "download":
				p.failDownload = true
			}
			prepared, err := g.PrepareInputWithMedia(ctx, []byte(input), func(ctx context.Context, id string) (workflow.MediaInfo, error) {
				ref, err := svc.LookupMedia(ctx, id)
				return workflow.MediaInfo{MediaRef: ref, Size: int64(len(images[id]))}, err
			})
			if tc != "success" && tc != "download" {
				if err == nil {
					t.Fatal("invalid input accepted")
				}
				p.checkCalls(t, 0)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			exec := &productExecutor{iterationExecutor: iterationExecutor{input: prepared}, svc: svc}
			program, err := workflowgraph.Compile(ctx, g, r, exec, nil)
			if err != nil {
				t.Fatal(err)
			}
			outputs, err := program.Run(ctx, "")
			if tc == "download" {
				if err == nil || !strings.Contains(err.Error(), "index 1") || strings.Contains(err.Error(), mediaMarker) || len(videos) != 1 {
					t.Fatal("missing safe failure at shot 2")
				}
				p.checkCalls(t, 2)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			p.checkCalls(t, 3)
			want := []aimodelruntime.VideoStage{"submitting", "submitted", "downloading", "saving"}
			if !slices.Equal(exec.stages, slices.Repeat(want, 3)) || exec.summary.Completed != 3 {
				t.Fatal("incomplete stage sequence")
			}
			result, err := g.RunOutput(outputs)
			if err != nil {
				t.Fatal(err)
			}
			out := p.checkResult(t, result)
			var expected bytes.Buffer
			if err := json.Compact(&expected, productFile(t, "result.json")); err != nil || !bytes.Equal(expected.Bytes(), result) {
				t.Fatal("example result no longer matches workflow output", err)
			}
			for i, c := range out.Clips {
				if c.AttachmentID != aimodelruntime.VideoAttachmentID(fmt.Sprintf("clip-%d", i)) {
					t.Fatal("task/attachment mismatch")
				}
				t.Logf("index=%d task=clip-%d frame=%s clip=%s seconds=%d", i, i, out.Frames[i].Revision, c.Revision, out.Durations[i])
			}
		})
	}
}
