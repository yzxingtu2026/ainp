package tests

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/workflowmedia"
	"github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

// Hashes of the published schemas from main at 350a2566.
func TestWorkflowVisualSchemaCompatibility(t *testing.T) {
	want := map[string]string{"image.generate": "1a5974ad061971129d95dfbe77eec6a5f11890c2f3e8491a4306f04a0fd7bec2", "video.generate": "c7d2d8e8bab8adabbdb1e4f2517c1e58e59722e7b073372b4c0c45a9b345276f"}
	for _, n := range newDraftRegistry(t).List() {
		if hash, ok := want[n.ID]; ok {
			if fmt.Sprintf("%x", sha256.Sum256(n.ConfigSchema)) != "de09c65b0858ef00c8d7962ac8a4964769de185b99f81d8a79e71f20798af511" || fmt.Sprintf("%x", sha256.Sum256(n.OutputSchema)) != hash {
				t.Fatal("changed schema", n.ID)
			}
			delete(want, n.ID)
		}
	}
	if len(want) > 0 {
		t.Fatal("missing kinds", want)
	}
}

type workflowAudioProvider struct {
	speech []rt.SpeechGenerateRequest
	audio  []rt.AudioGenerateRequest
}

func (p *workflowAudioProvider) GenerateSpeech(_ context.Context, r rt.SpeechGenerateRequest) (*rt.SpeechGenerateResponse, error) {
	p.speech = append(p.speech, r)
	return &rt.SpeechGenerateResponse{GeneratedAudio: rt.GeneratedAudio{Data: []byte(wavFixture), MediaType: "audio/wav", ProviderRequestID: "private"}}, nil
}
func (p *workflowAudioProvider) GenerateAudio(_ context.Context, r rt.AudioGenerateRequest) (*rt.AudioGenerateResponse, error) {
	p.audio = append(p.audio, r)
	return &rt.AudioGenerateResponse{GeneratedAudio: rt.GeneratedAudio{Data: []byte(wavFixture), MediaType: "audio/wav", DurationMS: 5100}}, nil
}

func workflowAudioFixture(t *testing.T) (context.Context, *workflowmedia.Service, *workflowAudioProvider) {
	t.Helper()
	ctx, models, svc := generationFixture(t)
	registry := protocolRegistry(t)
	for alias, protocol := range map[string]string{"speech": "bailian_tts", "qwen-speech": "bailian_qwen_audio_tts", "ark-speech": "ark_audio", "audio": "ark_audio"} {
		pt, ok := registry.Get(protocol)
		if !ok {
			t.Fatal(protocol)
		}
		kind := aimodel.ModelTypeSpeech
		if alias == "audio" {
			kind = aimodel.ModelTypeAudio
		}
		models[alias] = &aimodel.ResolvedModel{ModelType: kind, Protocol: protocol, Capabilities: pt.Capabilities, DeploymentID: alias}
	}
	p := new(workflowAudioProvider)
	svc.Audio, svc.Speech = p, p
	return ctx, svc, p
}

func TestWorkflowAudioCatalog(t *testing.T) {
	_, svc, _ := workflowAudioFixture(t)
	ctx := workflowActor("tenant-a", "workflow.node_catalog", workflowmedia.AliasPermission)
	a := app.New(nil, nil, nil, nil)
	if err := workflow.Register(a); err != nil {
		t.Fatal(err)
	}
	a.WorkflowMedia = svc
	models, err := svc.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"speech", "audio"} {
		k, ok := wf.MediaKindForModel(aimodel.ModelType(id))
		if !ok {
			t.Fatal(id)
		}
		i := slices.IndexFunc(models, func(m rt.GenerationModel) bool { return m.Alias == id })
		if i < 0 || models[i].Parameters["voice"].Type != "string" || slices.Contains(models[i].Parameters["output_format"].Enum, "pcm") {
			t.Fatal("workflow model mismatch", id)
		}
		for _, kind := range []string{"node", "model"} {
			name := id
			if kind == "node" {
				name = k.NodeType
			}
			for _, path := range []string{"", "/input_schema/properties/arguments/properties/voice"} {
				req, _ := json.Marshal(studio.CatalogDescribeRequest{Kind: kind, IDs: []string{name}, SchemaPath: path})
				value, err := a.Actions.Invoke(ctx, "workflow.catalog_describe", req)
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(value)
				if path == "" && (!strings.Contains(string(raw), `"example_status":"validated"`) || !strings.Contains(string(raw), `"x-ainp-media":"audio"`)) {
					t.Fatal(string(raw))
				}
				if path != "" {
					safe, truncated := aitool.SanitizeData(value, 16<<10)
					rendered, err := aitool.RenderValue(safe)
					if err != nil || truncated != nil || !strings.Contains(rendered, rt.ArkVoiceList) || !strings.Contains(rendered, rt.BailianVoiceList) {
						t.Fatal("tool projection", rendered, err)
					}
				}
				for _, key := range []string{rt.ArkVoiceList, rt.BailianVoiceList, "x-ainp-doc-link"} {
					if !strings.Contains(string(raw), key) {
						t.Fatal(key, string(raw))
					}
				}
			}
		}
	}
}

func TestWorkflowAudioAdmission(t *testing.T) {
	_, svc, _ := workflowAudioFixture(t)
	ctx := workflowActor("tenant-a", "workflow.node_catalog", workflowmedia.AliasPermission)
	registry := newDraftRegistry(t)
	for _, typ := range []string{"speech.synthesize", "audio.generate"} {
		k, _ := wf.MediaKindForNode(typ)
		n := wf.Node{Type: typ, Config: map[string]any{"waive_confirmation": true}}
		args := map[string]any{"model_alias": string(k.ID), k.InputField: strings.Repeat("风", k.MaxCharacters)}
		n.Config["arguments"] = args
		if err := registry.ValidateConfig(typ, n.Config); err != nil {
			t.Fatal(err)
		}
		if err := svc.Validate(ctx, n); err != nil {
			t.Fatal(err)
		}
		args[k.InputField] = args[k.InputField].(string) + "风"
		raw, _ := json.Marshal(args)
		if _, err := wf.NewMediaRequest(n, raw); err == nil || svc.Validate(ctx, n) == nil || registry.ValidateConfig(typ, n.Config) == nil {
			t.Fatal("over limit", typ)
		}
		args[k.InputField] = "风"
		n.Config["mapping"] = map[string]any{"references": "$input/files"}
		if registry.ValidateConfig(typ, n.Config) == nil || svc.Validate(ctx, n) == nil {
			t.Fatal("attachment binding allowed")
		}
		delete(n.Config, "mapping")
		args["model_alias"] = "image-a"
		if svc.Validate(ctx, n) == nil {
			t.Fatal("wrong model accepted")
		}
		args["model_alias"] = string(k.ID)
		if svc.Validate(workflowActor("tenant-a"), n) == nil {
			t.Fatal("alias without permission")
		}
		n.Config["waive_confirmation"] = false
		if _, err := wf.NewMediaRequest(n, json.RawMessage(`{}`)); err == nil {
			t.Fatal("unpaid")
		}
	}
	for _, raw := range []string{`{"prompt":"data:audio/wav;base64,AAAA"}`, `{"voice":"https://example.org/?token=test"}`, `{"text":"T2dnUwAAAAAAAAAAAAAAAAAAAAAAAA"}`} {
		if wf.CheckMediaSnapshot([]byte(raw)) == nil {
			t.Fatal("unsafe snapshot")
		}
	}
	for _, bad := range []string{`{"model_alias":"ark-speech","text":"hi"}`, `{"model_alias":"speech","text":"hi","sample_rate":1}`, `{"model_alias":"audio","prompt":"wind","output_format":"pcm"}`, `{"model_alias":"audio","prompt":"wind","sample_rate":44100,"output_format":"ogg_opus"}`, `{"model_alias":"audio","prompt":"wind","voice":"https://example.org/sound"}`} {
		var args map[string]any
		if err := json.Unmarshal([]byte(bad), &args); err != nil {
			t.Fatal(err)
		}
		typ := "speech.synthesize"
		if args["model_alias"] == "audio" {
			typ = "audio.generate"
		}
		if svc.Validate(ctx, wf.Node{Type: typ, Config: map[string]any{"arguments": args}}) == nil {
			t.Fatal(bad)
		}
	}
}

func TestWorkflowAudioDispatch(t *testing.T) {
	ctx, svc, provider := workflowAudioFixture(t)
	registry := newDraftRegistry(t)
	for _, tc := range []struct{ typ, args string }{
		{"speech.synthesize", `{"model_alias":"qwen-speech","text":"你好","voice":"Cherry","language":"Chinese","instruction":"请用温柔语气。"}`},
		{"audio.generate", `{"model_alias":"audio","prompt":"雨声","voice":"speaker://voice_1","sample_rate":44100,"output_format":"wav","instruction":"请保持轻柔风格。"}`},
	} {
		var info wf.MediaInfo
		svc.SaveAudio = func(_ context.Context, id, name, mime string, data []byte) (string, string, error) {
			if name != "audio.wav" || string(data) != wavFixture || mime != "audio/wav" {
				t.Fatal("wrong attachment")
			}
			info = wf.MediaInfo{MediaRef: wf.MediaRef{AttachmentID: id, MediaType: "audio", Revision: strings.Repeat("a", 64), MIME: mime}, Size: int64(len(data))}
			return id, info.Revision, nil
		}
		n := wf.Node{Type: tc.typ, Config: map[string]any{"waive_confirmation": true}}
		req, err := wf.NewMediaRequest(n, []byte(tc.args))
		if err != nil {
			t.Fatal(err)
		}
		out, err := svc.Generate(ctx, req)
		raw, _ := json.Marshal(out)
		if err != nil || out.AttachmentID == "" || out.MediaRef != info.MediaRef || out.FileSize != info.Size || registry.ValidateOutput(tc.typ, raw) != nil || strings.Contains(string(raw), "private") {
			t.Fatal(string(raw), err)
		}
		if tc.typ == "audio.generate" && out.DurationMS != 5100 {
			t.Fatal(out)
		}
		for _, field := range []string{"width", "height", "fps", "cover", "images", "count", "duration", "url"} {
			if registry.ValidateOutput(tc.typ, []byte(fmt.Sprintf(`{"attachment_id":"x",%q:1}`, field))) == nil {
				t.Fatal("unexpected output", field)
			}
		}
		req.Resume = true
		svc.LookupAudio = nil
		if _, err := svc.Generate(ctx, req); err == nil {
			t.Fatal("unknown result")
		}
		svc.LookupAudio = func(_ context.Context, id string) (wf.MediaInfo, error) {
			if id != info.AttachmentID {
				return wf.MediaInfo{}, errors.New("wrong id")
			}
			return info, nil
		}
		if recovered, err := svc.Generate(ctx, req); err != nil || recovered.MediaRef != info.MediaRef {
			t.Fatal(err)
		}
	}
	if len(provider.audio) != 1 || len(provider.speech) != 1 {
		t.Fatal("repeated paid generation")
	}
	a, s := provider.audio[0], provider.speech[0]
	if a.Target == nil || s.Target == nil || s.Text != "你好" || s.Voice != "Cherry" || s.Language != "Chinese" || a.Voice != "speaker://voice_1" || a.SampleRate != 44100 || a.Prompt != "雨声" || s.Instruction != "请用温柔语气。" || a.Instruction != "请保持轻柔风格。" {
		t.Fatal("lost arguments")
	}
}

func TestWorkflowAudioIteration(t *testing.T) {
	r := newDraftRegistry(t)
	g, err := wf.LoadGraph([]byte(`{"schema_version":1,"nodes":[
 {"id":"start","type":"trigger.manual","position":{"x":0,"y":0},"config":{}},
 {"id":"loop","type":"iteration","position":{"x":1,"y":0},"config":{"input":"$input/items","output":{"sounds":"$nodes/music/attachment_id"},"graph":{"nodes":[
 {"id":"music","type":"audio.generate","position":{"x":0,"y":0},"config":{"waive_confirmation":true,"mapping":{"prompt":"$item"}}}],"edges":[]}}},
 {"id":"end","type":"end","position":{"x":2,"y":0},"config":{"mapping":{"sounds":"$nodes/loop/sounds"}}}
 ],"edges":[{"source":"start","target":"loop"},{"source":"loop","target":"end"}]}`), r)
	if err != nil {
		t.Fatal(err)
	}
	if !g.UsesMedia() {
		t.Fatal("iteration bypassed snapshots")
	}
	if _, err := workflowgraph.Compile(t.Context(), g, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	edit, err := draftBatch(t, emptyDraft(), `{"operations":[{"op":"add_node","alias":"start","type":"trigger.manual"},{"op":"add_node","alias":"read","type":"speech.synthesize","config":{"waive_confirmation":true}},{"op":"set_binding","node":"read","field":"text","mode":"template","source":{"root":"input","field":"name"}},{"op":"add_node","alias":"finish","type":"end"},{"op":"connect","path":["start","read","finish"]},{"op":"set_output","node":"finish","field":"sound","source":{"node":"read","field":"attachment_id"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflowgraph.Compile(t.Context(), edit.Graph, r, nil, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := wf.Arguments(edit.Graph.Nodes[1], []byte(`{"name":"hello"}`), nil)
	if err != nil || string(raw) != `{"text":"hello"}` {
		t.Fatal(string(raw), err)
	}
}

func TestWorkflowAudioSpeakerWire(t *testing.T) {
	calls := 0
	adapter := rt.NewArkAudioAdapter(imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"url":"speaker://test_1"`) || !strings.Contains(string(body), `"role":"reference_audio"`) {
			t.Fatal("missing speaker")
		}
		return nil, errors.New("fixture stops after request")
	}))
	for _, voice := range []string{"https://example.org", "speaker://", "speaker://test_1"} {
		_, err := adapter.Generate(t.Context(), rt.AudioAdapterRequest{Request: rt.AudioGenerateRequest{Voice: voice, Prompt: "唱歌"}, Model: &aimodel.ResolvedModel{BaseURL: "https://example.org/api/v3", RemoteModelID: "remote", Credential: "fixture"}})
		if err == nil {
			t.Fatal("expected stopped request")
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestWorkflowAudioIntegration(t *testing.T) {
	for _, typ := range []string{"speech.synthesize", "audio.generate"} {
		t.Run(typ, func(t *testing.T) {
			f := workflowModelFixture(t)
			token := workflowOwnerToken(t, f)
			if err := f.fresh().Create(&model.RolePermission{ID: uuid.NewString(), RoleID: "run-role", Permission: workflowmedia.AliasPermission}).Error; err != nil {
				t.Fatal(err)
			}
			a := f.platform.App
			_, svc, _ := workflowAudioFixture(t)
			svc.SaveAudio, svc.LookupAudio = a.CreateGeneratedAudio, a.WorkflowInputAttachments
			a.WorkflowMedia = svc
			k, _ := wf.MediaKindForNode(typ)
			config := map[string]any{"waive_confirmation": true, "arguments": map[string]any{"model_alias": string(k.ID)}, "mapping": map[string]any{k.InputField: "$input/request"}}
			const path = "/api/v1/workflows/"
			const admin = "dev:tenant-a:user-a:*"
			for _, paid := range []bool{false, true} {
				config["waive_confirmation"] = paid
				code := fmt.Sprintf("audio-%v", paid)
				f.expect(f.post(path+"create", admin, map[string]any{"code": code, "name": code, "graph_json": workflowModelGraph(typ, config)}), "")
				for _, mode := range []string{"draft", "run", "publish"} {
					reply := f.post(path+"validate", admin, map[string]any{"code": code, "revision": 1, "mode": mode})
					f.expect(reply, "")
					var report studio.ValidationResult
					if err := json.Unmarshal(reply.Data, &report); err != nil || report.Valid != paid || len(report.Deferred) != 1 || report.Deferred[0].Code != "model" {
						t.Fatal(mode, report, err)
					}
					if !paid && (len(report.Errors) != 1 || report.Errors[0].Code != "policy" || report.Errors[0].Field != "config.waive_confirmation") {
						t.Fatal(report)
					}
				}
			}
			_, node, err := executeModelWorkflow(t, f, token, typ, config, "海浪")
			if err != nil || node.Status != studio.Succeeded {
				t.Fatal(node.Status, node.Error, err)
			}
			var result wf.MediaOutput
			if json.Unmarshal(node.OutputJSON, &result) != nil || result.MediaType != "audio" || result.Revision == "" {
				t.Fatal("missing attachment")
			}
			if _, err := a.WorkflowDownload(f.ownerCtx, result.AttachmentID, result.Revision); err != nil {
				t.Fatal(err)
			}
			if _, err := a.WorkflowDownload(f.ownerCtx, result.AttachmentID, strings.Repeat("0", 64)); err == nil {
				t.Fatal("stale revision")
			}
		})
	}
}
