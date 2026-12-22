package tests

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	rt "github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	systemsettings "github.com/yzxingtu2026/ainp/platform/modules/system/settings"
)

const wavFixture = "RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\xc0\x5d\x00\x00\x80\xbb\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x00\x01\x00"
const bailianAudioResult = `{"request_id":"request-1234","output":{"audio":{"url":"https://8.8.8.8/file?signature=private","expires_at":2000000000}},"usage":{"characters":2,"total_tokens":0}}`
const arkAudioResult = `{"id":"audio-1234","content":{"audios":[{"url":"https://8.8.8.8/file?signature=private"}]},"usage":{"duration_ms":5100}}`

func TestAudioProtocolsAndProjection(t *testing.T) {
	registry := protocolRegistry(t)
	protocols := []string{aimodel.ProtocolOpenAICompatible, aimodel.ProtocolBailianTTS, aimodel.ProtocolBailianQwenAudioTTS, aimodel.ProtocolArkAudio}
	for _, tc := range []struct {
		kind      aimodel.ModelType
		pin, want string
		problem   error
	}{
		{"speech", "", "", aimodel.ErrProtocolAmbiguous}, {"speech", "ark_audio", "ark_audio", nil}, {"speech", "bailian_tts", "bailian_tts", nil},
		{"speech", "bailian_qwen_audio_tts", "bailian_qwen_audio_tts", nil},
		{"speech", "openai_compatible", "", aimodel.ErrProtocolUnavailable}, {"audio", "", "ark_audio", nil}, {"audio", "bailian_tts", "", aimodel.ErrProtocolUnavailable},
		{"audio", "bailian_qwen_audio_tts", "", aimodel.ErrProtocolUnavailable},
	} {
		pt, err := registry.DeploymentProtocol(protocols, tc.kind, tc.pin, true)
		if !errors.Is(err, tc.problem) || pt.Protocol != tc.want {
			t.Fatalf("kind=%s pin=%s protocol=%s err=%v", tc.kind, tc.pin, pt.Protocol, err)
		}
		if err != nil {
			continue
		}
		if pt.ModelDiscovery || len(pt.ConfigSchema) != 0 {
			t.Fatal("unexpected discovery or configuration")
		}
		model := &aimodel.ResolvedModel{ModelType: tc.kind, Protocol: pt.Protocol, Capabilities: pt.Capabilities}
		projection, target, err := rt.ProjectGeneration(model)
		if err != nil || target == nil || target.Check(model) != nil || projection.Kind != tc.kind || len(projection.Modes) != 1 {
			t.Fatal("projection or target missing", err)
		}
		if _, ok := projection.Parameters["voice"]; ok != (tc.kind == "speech") {
			t.Fatal("incorrect voice projection")
		}
		if tc.kind == "speech" && !projection.Parameters["voice"].MatchesText("zh_female_test_speaker_bigtts") {
			t.Fatal("valid speaker rejected by catalog")
		}
		model.Capabilities.Features = nil
		if target.Check(model) == nil {
			t.Fatal("capability change accepted")
		}
	}
	f, _ := reflect.TypeOf(rt.SpeechGenerateRequest{}).FieldByName("Voice")
	for _, url := range []string{rt.BailianVoiceList, rt.BailianQwenAudioVoiceList, rt.ArkVoiceList} {
		if !strings.Contains(f.Tag.Get("description"), url) {
			t.Fatal("voice documentation missing")
		}
	}
}

func TestAudioProviderWireAndDownload(t *testing.T) {
	for _, tc := range []struct{ mode, path, body, reply, mime, data string }{
		{"bailian", "/api/v1/services/aigc/multimodal-generation/generation", `{"model":"remote","input":{"text":"你好","voice":"Cherry","language_type":"Chinese"}}`, bailianAudioResult, "audio/wav", wavFixture},
		{"qwen-audio", "/api/v1/services/audio/tts/SpeechSynthesizer", `{"model":"remote","input":{"text":"你好","voice":"longanhuan_v3.1","format":"wav","sample_rate":24000,"language_hints":["zh"]}}`, bailianAudioResult, "audio/wav", wavFixture},
		{"qwen-audio-prefix", "/api/v1/services/audio/tts/SpeechSynthesizer", `{"model":"qwen-audio-3.1-tts-plus","input":{"text":"你好","voice":"longanhuan_v3.1","format":"wav","sample_rate":24000}}`, bailianAudioResult, "audio/wav", wavFixture},
		{"speaker", "/api/v3/contents/generations", `{"model":"remote","output_format":"mp3","content":[{"type":"text","text":"你好"},{"type":"audio_url","audio_url":{"url":"speaker://zh_female_1"},"role":"reference_audio"}],"audio_config":{"sample_rate":44100,"speech_rate":-50,"pitch_rate":12,"loudness_rate":100}}`, arkAudioResult, "audio/mpeg", "ID3\x04\x00\x00\x00\x00\x00\x00"},
		{"audio-preset", "/api/v3/contents/generations", `{"model":"remote","output_format":"wav","content":[{"type":"text","text":"wind"},{"type":"audio_url","audio_url":{"url":"speaker://preset_1"},"role":"reference_audio"}]}`, arkAudioResult, "audio/wav", wavFixture},
		{"audio", "/api/v3/contents/generations", `{"model":"remote","output_format":"wav","content":[{"type":"text","text":"wind"}]}`, arkAudioResult, "audio/wav", wavFixture},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					if r.URL.RequestURI() != "/file?signature=private" || r.Header.Get("Authorization") != "" {
						t.Error("invalid artifact request")
					}
					w.Header().Set("Content-Type", tc.mime)
					_, _ = io.WriteString(w, tc.data)
					return
				}
				if r.Method != "POST" || r.URL.Path != tc.path || r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-DashScope-Async") != "" {
					t.Error("incorrect generation request")
				}
				var body, want any
				if json.NewDecoder(r.Body).Decode(&body) != nil || json.Unmarshal([]byte(tc.body), &want) != nil || !reflect.DeepEqual(body, want) {
					t.Errorf("payload=%v", body)
				}
				_, _ = io.WriteString(w, tc.reply)
			}))
			defer server.Close()
			// Route the public fixture IP to the TLS server only after the URL guard.
			client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
				local := req.Clone(req.Context())
				if req.Method == "GET" && req.URL.Host != "8.8.8.8" {
					t.Fatal("wrong download host")
				}
				local.URL.Host = server.Listener.Addr().String()
				resp, err := server.Client().Do(local)
				if resp != nil {
					resp.Request = req
				}
				return resp, err
			})
			model := &aimodel.ResolvedModel{BaseURL: server.URL + "/api/v3/", Credential: "fixture", RemoteModelID: "remote"}
			var out *rt.AudioGenerateResponse
			var err error
			switch tc.mode {
			case "bailian":
				model.BaseURL = server.URL + "/compatible-mode/v1/"
				out, err = rt.NewBailianTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: "你好", Voice: "Cherry", Language: "Chinese"}})
			case "qwen-audio":
				model.BaseURL = server.URL + "/compatible-mode/v1/"
				out, err = rt.NewBailianQwenAudioTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: "你好", Language: "Chinese"}})
			case "qwen-audio-prefix":
				model.BaseURL = server.URL + "/compatible-mode/v1/"
				model.RemoteModelID = "qwen-audio-3.1-tts-plus"
				out, err = rt.NewBailianTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: "你好"}})
			case "speaker":
				out, err = rt.NewArkSpeechAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: "你好", Voice: "zh_female_1", OutputFormat: "mp3", SampleRate: 44100, SpeechRate: -50, LoudnessRate: 100, PitchRate: 12}})
			case "audio-preset":
				out, err = rt.NewArkAudioAdapter(client).Generate(t.Context(), rt.AudioAdapterRequest{Model: model, Request: rt.AudioGenerateRequest{Prompt: "wind", Voice: "speaker://preset_1"}})
			case "audio":
				out, err = rt.NewArkAudioAdapter(client).Generate(t.Context(), rt.AudioAdapterRequest{Model: model, Request: rt.AudioGenerateRequest{Prompt: "wind"}})
			}
			if err != nil || out == nil || out.MediaType != tc.mime || string(out.Data) != tc.data || !out.Usage.Reported {
				t.Fatal("invalid artifact", err)
			}
			if tc.mode == "bailian" || tc.mode == "qwen-audio" || tc.mode == "qwen-audio-prefix" {
				if out.Characters != 2 || out.ProviderRequestID != "request-1234" || out.Usage.AudioDurationMS != nil || out.Usage.TotalTokens != nil {
					t.Fatal("incorrect character billing")
				}
			} else if out.DurationMS != 5100 || out.ProviderRequestID != "audio-1234" || out.Usage.InputCharacters != nil {
				t.Fatal("incorrect duration billing")
			}
		})
	}
}

func TestAudioRejectionsAndLimits(t *testing.T) {
	model := &aimodel.ResolvedModel{BaseURL: "https://8.8.8.8/api/v3", RemoteModelID: "remote", Credential: "fixture"}
	calls := 0
	status := 400
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		calls++
		return discoveryResponse(status, `{"error":{"message":"private diagnostic","code":"InvalidParameter"}}`), nil
	})
	b, ark := rt.NewBailianTTSAdapter(client), rt.NewArkSpeechAdapter(client)
	q := rt.NewBailianQwenAudioTTSAdapter(client)
	for _, tc := range []struct {
		adapter    rt.SpeechAdapter
		voice, url string
		wantCalls  int
	}{
		{ark, "", rt.ArkVoiceList, 0}, {ark, "file://id", rt.ArkVoiceList, 0}, {ark, "invalid", rt.ArkVoiceList, 1}, {b, "invalid", rt.BailianVoiceList, 2},
		{q, "invalid", rt.BailianQwenAudioVoiceList, 3},
	} {
		_, err := tc.adapter.Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: "你好", Voice: tc.voice}})
		var failure *rt.RuntimeError
		if !errors.As(err, &failure) || failure.Category != rt.ErrorInvalidRequest || !strings.Contains(failure.Message, tc.url) || strings.Contains(failure.Message, "private") || calls != tc.wantCalls {
			t.Fatalf("unsafe or missing voice guidance: %v", err)
		}
	}
	status = 401
	_, err := b.Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: strings.Repeat("音", 600)}})
	var failure *rt.RuntimeError
	if !errors.As(err, &failure) || failure.Category != rt.ErrorAuthenticationFailed || failure.Stage != "provider" || failure.Retryable || calls != 4 {
		t.Fatal("provider credential classification", err)
	}
	if _, err = b.Generate(t.Context(), rt.SpeechAdapterRequest{Model: model, Request: rt.SpeechGenerateRequest{Text: strings.Repeat("音", 601)}}); err == nil {
		t.Fatal("long TTS input accepted")
	}
	for _, r := range []rt.AudioGenerateRequest{{Prompt: "wind", Voice: "preset_1"}, {Prompt: "wind", Voice: "speaker://../../file"}, {Prompt: "wind", Voice: "https://example.com/a"}, {Prompt: strings.Repeat("音", 10001)}, {Prompt: "a", SpeechRate: 101}, {Prompt: "a", LoudnessRate: -51}, {Prompt: "a", PitchRate: 13}, {Prompt: "a", OutputFormat: "ogg_opus", SampleRate: 44100}, {Prompt: "a", OutputFormat: "unknown"}} {
		if _, err := rt.NewArkAudioAdapter(client).Generate(t.Context(), rt.AudioAdapterRequest{Model: model, Request: r}); err == nil {
			t.Fatal("invalid parameters accepted")
		}
	}
	if calls != 4 {
		t.Fatal("invalid requests reached provider")
	}
}

func TestAudioDownloadGuards(t *testing.T) {
	for _, tc := range []struct {
		name, address, mime, data string
		size                      int64
	}{
		{"loopback", "https://127.0.0.1", "audio/wav", wavFixture, 0},
		{"size", "https://8.8.8.8", "audio/wav", wavFixture, attachment.DefaultAudioSizeBytes + 1},
		{"mime", "https://8.8.8.8", "text/html", wavFixture, 0}, {"signature", "https://8.8.8.8", "audio/wav", "<html>", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
				if r.Method == "POST" {
					return videoJSONResponse(r, strings.Replace(bailianAudioResult, "https://8.8.8.8", tc.address, 1)), nil
				}
				if tc.address != "https://8.8.8.8" {
					t.Fatal("unsafe download attempted")
				}
				return &http.Response{StatusCode: 200, ContentLength: tc.size, Header: http.Header{"Content-Type": []string{tc.mime}}, Body: io.NopCloser(strings.NewReader(tc.data))}, nil
			})
			partial, err := rt.NewBailianTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: &aimodel.ResolvedModel{BaseURL: "https://8.8.8.8", Credential: "fixture", RemoteModelID: "test"}, Request: rt.SpeechGenerateRequest{Text: "你好"}})
			if partial == nil || partial.Characters != 2 || partial.ProviderRequestID != "request-1234" || len(partial.Data) != 0 {
				t.Fatal("billing lost or partial download returned")
			}
			var re *rt.RuntimeError
			if !errors.As(err, &re) || re.Stage != "download" || re.Category != rt.ErrorResponseMismatch || strings.Contains(err.Error(), "signature=") {
				t.Fatal("invalid artifact accepted", err)
			}
		})
	}
	t.Run("plaintext-upgrade", func(t *testing.T) {
		client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
			if r.Method == "POST" {
				return videoJSONResponse(r, strings.Replace(bailianAudioResult, "https://8.8.8.8", "http://8.8.8.8", 1)), nil
			}
			if r.URL.Scheme != "https" || r.URL.Host != "8.8.8.8" {
				t.Fatalf("plaintext artifact request not upgraded: %s", r.URL.Scheme)
			}
			return &http.Response{StatusCode: 200, ContentLength: int64(len(wavFixture)), Header: http.Header{"Content-Type": []string{"audio/wav"}}, Body: io.NopCloser(strings.NewReader(wavFixture))}, nil
		})
		out, err := rt.NewBailianTTSAdapter(client).Generate(t.Context(), rt.SpeechAdapterRequest{Model: &aimodel.ResolvedModel{BaseURL: "https://8.8.8.8", Credential: "fixture", RemoteModelID: "test"}, Request: rt.SpeechGenerateRequest{Text: "你好"}})
		if err != nil || out == nil || string(out.Data) != wavFixture {
			t.Fatal("plaintext artifact not upgraded and downloaded", err)
		}
	})
}

type audioSettingStore struct {
	emptySettingStore
	seconds float64
}

func (s audioSettingStore) Get(context.Context, string, string) (*setting.StoredValue, error) {
	return &setting.StoredValue{SchemaVersion: 1, Values: map[string]any{"timeout_seconds": s.seconds}}, nil
}
func TestAudioTenantSettings(t *testing.T) {
	a := &app.App{Settings: setting.NewRegistry(), SettingValidators: setting.NewValidatorRegistry()}
	if err := systemsettings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"audio", "speech"} {
		def, ok := a.Settings.GetDefinition("ai.default_" + kind + "_model")
		if !ok || def.GroupKey != "aigc" || def.Scope != setting.ScopeTenant || def.Fields[0].RemoteSource.Params["model_type"] != kind {
			t.Fatal("missing alias setting for", kind)
		}
	}
	def, ok := a.Settings.GetDefinition(rt.AudioTimeoutSettingKey)
	if !ok || def.Fields[0].Default != float64(300) || def.GroupKey != "aigc" {
		t.Fatal("timeout definition")
	}
	for _, sec := range []float64{29, 30, 300, 1800, 1801} {
		valid := sec >= 30 && sec <= 1800
		if (setting.ValidateValues(def, map[string]any{"timeout_seconds": sec}) == nil) != valid {
			t.Fatal("incorrect bound", sec)
		}
		provider := setting.NewProvider(a.Settings, audioSettingStore{seconds: sec})
		want := int64(300000)
		if valid {
			want = int64(sec * 1000)
		}
		if rt.AudioTimeoutMS(t.Context(), provider, "tenant") != want {
			t.Fatal("timeout read", sec)
		}
	}
}

func TestAudioArkAdditionalFormats(t *testing.T) {
	for _, tc := range []struct {
		format, typ, data string
		rate              int
	}{
		{"ogg_opus", "audio/ogg", "OggS\x00\x02fixtureOpusHead", 48000},
		{"pcm", "audio/pcm", "\x00\x00\x01\x00", 44100},
	} {
		client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
			if r.Method == "POST" {
				return discoveryResponse(200, arkAudioResult), nil
			}
			resp := discoveryResponse(200, tc.data)
			resp.Header.Set("Content-Type", tc.typ)
			return resp, nil
		})
		result, err := rt.NewArkAudioAdapter(client).Generate(t.Context(), rt.AudioAdapterRequest{
			Model:   &aimodel.ResolvedModel{BaseURL: "https://8.8.8.8/api/v3", RemoteModelID: "test", Credential: "fixture"},
			Request: rt.AudioGenerateRequest{Prompt: "wind", OutputFormat: tc.format, SampleRate: tc.rate},
		})
		if err != nil || result.MediaType != tc.typ || string(result.Data) != tc.data {
			t.Fatal("incorrect audio format", tc.format, err)
		}
		if (attachment.GeneratedAudioMIME(result.Data) == "") != (tc.format == "pcm") {
			t.Fatal("unexpected attachment availability")
		}
	}
}
