package tests

import (
	"encoding/json"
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

// The platform never parses inline emotion tags: whatever the caller puts in
// text/prompt must reach the provider byte-for-byte.
func TestAudioEmotionTagPassthrough(t *testing.T) {
	const tagged = "今天真开心 [excited] 哈哈哈 [laughing]"
	for _, route := range []string{"qwen", "legacy", "ark-speech", "ark-audio"} {
		t.Run(route, func(t *testing.T) {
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
				if strings.HasPrefix(route, "ark-") {
					content, _ := payload["content"].([]any)
					if len(content) == 0 || content[0].(map[string]any)["text"] != tagged {
						t.Fatalf("ark text rewritten: %#v", payload["content"])
					}
					return discoveryResponse(200, arkAudioResult), nil
				}
				input, _ := payload["input"].(map[string]any)
				if input["text"] != tagged {
					t.Fatalf("bailian text rewritten: %#v", input["text"])
				}
				return discoveryResponse(200, bailianAudioResult), nil
			})
			model := &aimodel.ResolvedModel{BaseURL: "https://8.8.8.8/api/v3", RemoteModelID: "remote", Credential: "fixture"}
			var err error
			switch route {
			case "qwen":
				_, err = rt.NewBailianQwenAudioTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: tagged, Voice: "preset_1"}})
			case "legacy":
				_, err = rt.NewBailianTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: tagged, Voice: "preset_1"}})
			case "ark-speech":
				_, err = rt.NewArkSpeechAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: tagged, Voice: "preset_1"}})
			case "ark-audio":
				_, err = rt.NewArkAudioAdapter(client).Generate(t.Context(), rt.AudioAdapterRequest{Model: model, Request: rt.AudioGenerateRequest{Prompt: tagged}})
			}
			if err != nil || posts != 1 {
				t.Fatal("tagged generation failed", err, posts)
			}
		})
	}
}

// The projection and the built-in assistant tools must point at the provider's
// own tag lexicon for the selected protocol, and describe pass-through only.
func TestAudioEmotionTagProjectionAndToolDocs(t *testing.T) {
	registry := protocolRegistry(t)
	for _, tc := range []struct {
		protocol, remote string
		kind             aimodel.ModelType
		field, doc       string
	}{
		{"bailian_tts", "qwen3-tts-flash", aimodel.ModelTypeSpeech, "text", rt.BailianSpeechTagDoc},
		{"bailian_tts", "qwen-audio-3.1-tts-plus", aimodel.ModelTypeSpeech, "text", rt.BailianSpeechTagDoc},
		{"bailian_qwen_audio_tts", "qwen-audio-3.1-tts-plus", aimodel.ModelTypeSpeech, "text", rt.BailianSpeechTagDoc},
		{"ark_audio", "remote", aimodel.ModelTypeSpeech, "text", rt.ArkSpeechTagDoc},
		{"ark_audio", "remote", aimodel.ModelTypeAudio, "prompt", rt.ArkSpeechTagDoc},
	} {
		pt, _ := registry.Get(tc.protocol)
		projected, _, err := rt.ProjectGeneration(&aimodel.ResolvedModel{Protocol: tc.protocol, RemoteModelID: tc.remote, ModelType: tc.kind, Capabilities: pt.Capabilities})
		p, exists := projected.Parameters[tc.field]
		if err != nil || !exists || !strings.Contains(p.Title, tc.doc) || !strings.Contains(p.Title, "[excited]") {
			t.Fatalf("projection tag hint missing: %+v %v", tc, err)
		}
	}
	for _, slot := range []aitool.RuntimeSlot{speechsynthesis.New(assistantSettings(t), nil), audiogeneration.New(assistantSettings(t), nil)} {
		d := slot.Definition()
		schema := string(d.InputSchema)
		if !strings.Contains(d.DescriptionForLLM, "原样透传") || !strings.Contains(schema, "原样透传") {
			t.Fatalf("tool omits pass-through hint: %s", d.ID)
		}
		if d.ID == speechsynthesis.ToolID {
			if !strings.Contains(schema, rt.BailianSpeechTagDoc) || !strings.Contains(schema, rt.ArkSpeechTagDoc) {
				t.Fatalf("speech tool missing tag docs: %s", schema)
			}
		} else if !strings.Contains(schema, rt.ArkSpeechTagDoc) {
			t.Fatalf("audio tool missing tag doc: %s", schema)
		}
	}
	for _, tc := range []struct{ node, doc string }{
		{"speech.synthesize", rt.BailianSpeechTagDoc},
		{"audio.generate", rt.ArkSpeechTagDoc},
	} {
		kind, ok := wf.MediaKindForNode(tc.node)
		if !ok {
			t.Fatalf("missing media kind %s", tc.node)
		}
		schema := string(kind.ConfigSchema())
		if !strings.Contains(schema, tc.doc) || !strings.Contains(schema, "原样透传") {
			t.Fatalf("workflow schema omits tag hint: %s", tc.node)
		}
	}
}
