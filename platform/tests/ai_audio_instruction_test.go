package tests

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/audiogeneration"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/speechsynthesis"
)

func TestAudioInstructionWire(t *testing.T) {
	for _, route := range []string{"qwen", "legacy-prefix", "legacy", "ark-speech", "ark-audio"} {
		for _, instruction := range []string{"", "请用上海话，语气温柔。\n保持较慢语速。", strings.Repeat("音", rt.MaxAudioInstructionCharacters)} {
			t.Run(route+"/"+map[bool]string{true: "omitted", false: "present"}[instruction == ""], func(t *testing.T) {
				posts := 0
				client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodGet {
						resp := discoveryResponse(200, wavFixture)
						resp.Header.Set("Content-Type", "audio/wav")
						return resp, nil
					}
					posts++
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					_, topSingular := payload["instruction"]
					var got any
					var present bool
					if strings.HasPrefix(route, "ark-") {
						got, present = payload["instructions"]
						if _, exists := payload["input"]; exists {
							t.Fatal("unexpected input wrapper")
						}
						if r.URL.Path != "/api/v3/contents/generations" {
							t.Fatal("wrong Ark endpoint")
						}
					} else {
						input := payload["input"].(map[string]any)
						got, present = input["instruction"]
						if input["text"] != "你好" {
							t.Fatal("instruction changed spoken content")
						}
						if _, exists := payload["instructions"]; exists {
							t.Fatal("Ark field in Bailian request")
						}
						if route != "legacy" && r.URL.Path != "/api/v1/services/audio/tts/SpeechSynthesizer" {
							t.Fatal("wrong Qwen endpoint")
						}
					}
					want := instruction != "" && route != "legacy"
					if topSingular || present != want || want && got != instruction {
						t.Fatal("incorrect instruction mapping")
					}
					if strings.HasPrefix(route, "ark-") {
						return discoveryResponse(200, arkAudioResult), nil
					}
					return discoveryResponse(200, bailianAudioResult), nil
				})
				model := &aimodel.ResolvedModel{BaseURL: "https://8.8.8.8/api/v3", RemoteModelID: "remote", Credential: "fixture"}
				speech := rt.SpeechGenerateRequest{Text: "你好", Voice: "preset_1", Instruction: instruction}
				var out *rt.AudioGenerateResponse
				var err error
				switch route {
				case "qwen":
					out, err = rt.NewBailianQwenAudioTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: speech})
				case "legacy", "legacy-prefix":
					if route == "legacy-prefix" {
						model.RemoteModelID = "qwen-audio-3.1-tts-plus"
					}
					out, err = rt.NewBailianTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: speech})
				case "ark-speech":
					out, err = rt.NewArkSpeechAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: speech})
				case "ark-audio":
					out, err = rt.NewArkAudioAdapter(client).Generate(t.Context(), rt.AudioAdapterRequest{Model: model, Request: rt.AudioGenerateRequest{Prompt: "你好", Instruction: instruction}})
				}
				if err != nil || out == nil || string(out.Data) != wavFixture || posts != 1 || !out.Usage.Reported {
					t.Fatal("generation failed", err)
				}
			})
		}
	}
}

func TestAudioInstructionLimitsAndProjection(t *testing.T) {
	registry := protocolRegistry(t)
	for _, tc := range []struct {
		protocol, remote string
		kind             aimodel.ModelType
		supported        bool
	}{
		{"bailian_tts", "qwen3-tts-flash", aimodel.ModelTypeSpeech, false},
		{"bailian_tts", "qwen-audio-3.1-tts-plus", aimodel.ModelTypeSpeech, true},
		{"bailian_qwen_audio_tts", "qwen-audio-3.1-tts-plus", aimodel.ModelTypeSpeech, true},
		{"ark_audio", "remote", aimodel.ModelTypeSpeech, true},
		{"ark_audio", "remote", aimodel.ModelTypeAudio, true},
	} {
		pt, _ := registry.Get(tc.protocol)
		projected, _, err := rt.ProjectGeneration(&aimodel.ResolvedModel{Protocol: tc.protocol, RemoteModelID: tc.remote, ModelType: tc.kind, Capabilities: pt.Capabilities})
		p, exists := projected.Parameters["instruction"]
		if err != nil || exists != tc.supported {
			t.Fatal("incorrect protocol projection", tc, err)
		}
		if exists && (p.MaxLength != rt.MaxAudioInstructionCharacters || !p.MatchesText(strings.Repeat("🙂", 600)) || p.MatchesText(strings.Repeat("音", 601)) || p.MatchesText("\xff") || p.MatchesText("  ")) {
			t.Fatal("incorrect projected length guard")
		}
	}
	calls := 0
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		calls++
		return discoveryResponse(400, `{"message":"provider-private"}`), nil
	})
	model := &aimodel.ResolvedModel{BaseURL: "https://8.8.8.8/api/v3", RemoteModelID: "remote", Credential: "fixture"}
	for _, invalid := range []string{strings.Repeat("音", 601), "\xff"} {
		speech := rt.SpeechGenerateRequest{Text: "你好", Voice: "preset_1", Instruction: invalid}
		for _, adapter := range []rt.SpeechAdapter{rt.NewBailianQwenAudioTTSAdapter(client), rt.NewArkSpeechAdapter(client)} {
			_, err := adapter.Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: speech})
			var problem *rt.RuntimeError
			if !errors.As(err, &problem) || problem.Category != rt.ErrorInvalidRequest || strings.Contains(err.Error(), invalid) {
				t.Fatal("unsafe or missing instruction validation")
			}
		}
		if _, err := rt.NewArkAudioAdapter(client).Generate(t.Context(), rt.AudioAdapterRequest{Model: model, Request: rt.AudioGenerateRequest{Prompt: "风", Instruction: invalid}}); err == nil {
			t.Fatal("invalid audio instruction accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid instruction reached provider")
	}
	// Legacy Qwen3-TTS ignores even overlong content instead of rejecting the request.
	_, err := rt.NewBailianTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: "你好", Instruction: strings.Repeat("音", 601)}})
	if calls != 1 || err == nil || strings.Contains(err.Error(), "provider-private") {
		t.Fatal("legacy did not submit safely")
	}
}

func TestWorkflowAudioInstructionAdmission(t *testing.T) {
	ctx, svc, _ := workflowAudioFixture(t)
	registry := newDraftRegistry(t)
	for _, tc := range []struct{ node, alias, input string }{
		{"speech.synthesize", "qwen-speech", "text"}, {"speech.synthesize", "ark-speech", "text"}, {"audio.generate", "audio", "prompt"},
	} {
		args := map[string]any{"model_alias": tc.alias, tc.input: "你好", "instruction": strings.Repeat("音", 600)}
		if tc.alias == "ark-speech" {
			args["voice"] = "preset_1"
		}
		n := wf.Node{Type: tc.node, Config: map[string]any{"waive_confirmation": true, "arguments": args}}
		if err := registry.ValidateConfig(tc.node, n.Config); err != nil {
			t.Fatal("instruction schema", err)
		}
		if err := svc.Validate(ctx, n); err != nil {
			t.Fatal("valid instruction", err)
		}
		args["instruction"] = strings.Repeat("音", 601)
		raw, _ := json.Marshal(args)
		if registry.ValidateConfig(tc.node, n.Config) == nil || svc.Validate(ctx, n) == nil {
			t.Fatal("overlong instruction admitted")
		}
		if _, err := wf.NewMediaRequest(n, raw); err == nil {
			t.Fatal("overlong instruction decoded")
		}
		delete(args, "instruction")
		n.Config["mapping"] = map[string]any{"instruction": "$input/style"}
		if err := svc.Validate(ctx, n); err != nil {
			t.Fatal("instruction binding rejected", err)
		}
		raw, err := wf.Arguments(n, []byte(`{"style":"请用温柔语气。"}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		req, err := wf.NewMediaRequest(n, raw)
		if err != nil || req.Arguments.Instruction != "请用温柔语气。" {
			t.Fatal("instruction binding lost", err)
		}
	}
	// The old contract is intentionally absent from protocol-specific projection.
	n := wf.Node{Type: "speech.synthesize", Config: map[string]any{"arguments": map[string]any{"model_alias": "speech", "text": "你好", "instruction": "请用温柔语气。"}}}
	if svc.Validate(ctx, n) == nil {
		t.Fatal("legacy instruction exposed in workflow")
	}
}

func TestAssistantAudioInstructionValidation(t *testing.T) {
	for _, slot := range []aitool.RuntimeSlot{speechsynthesis.New(assistantSettings(t), nil), audiogeneration.New(assistantSettings(t), nil)} {
		definition := slot.Definition()
		var schema struct {
			Properties map[string]struct {
				MaxLength int `json:"maxLength"`
			}
		}
		if err := json.Unmarshal(definition.InputSchema, &schema); err != nil || schema.Properties["instruction"].MaxLength != rt.MaxAudioInstructionCharacters {
			t.Fatal("missing instruction limit", err)
		}
		values := map[string]any{"instruction": strings.Repeat("音", 601)}
		if definition.ID == speechsynthesis.ToolID {
			values["text"] = "你好"
			values["voice"] = "preset_1"
		} else {
			values["prompt"] = "风声"
		}
		raw, _ := json.Marshal(values)
		if aitool.ValidateArguments(definition.InputSchema, raw) == nil {
			t.Fatal("overlong instruction accepted by tool schema")
		}
		result, err := slot.Execute(videoToolContext(), aitool.LoadedTool{}, raw)
		if err != nil || result.ErrorCategory != "invalid_request" || result.Data != nil {
			t.Fatal("invalid instruction enqueued", err)
		}
	}
}
