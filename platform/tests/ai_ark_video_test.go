package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

func arkVideoInput() aimodelruntime.VideoAdapterRequest {
	return aimodelruntime.VideoAdapterRequest{
		Request: aimodelruntime.VideoGenerateRequest{ModelAlias: "video", Prompt: "a small paper boat", Duration: 4},
		Model:   &aimodel.ResolvedModel{Protocol: aimodel.ProtocolArkVideo, BaseURL: "https://ark.cn-beijing.volces.com/api/v3/", RemoteModelID: "doubao-seedance-2-5-261000", Credential: "fixture-secret"},
	}
}

func arkVideoBody(value string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(value))}
}

func TestArkVideoContentRolesDefaultsAndEndpoint(t *testing.T) {
	for _, roles := range [][]aimodelruntime.VideoReferenceRole{nil, {aimodelruntime.VideoFirstFrame}, {aimodelruntime.VideoFirstFrame, aimodelruntime.VideoLastFrame}, {aimodelruntime.VideoReferenceImage, aimodelruntime.VideoReferenceImage}} {
		t.Run(fmt.Sprint(roles), func(t *testing.T) {
			in := arkVideoInput()
			for _, role := range roles {
				in.Request.References = append(in.Request.References, aimodelruntime.VideoReference{Role: role, Data: testPNG, MediaType: "image/png"})
			}
			client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
				if req.Method != "POST" || req.URL.String() != "https://ark.cn-beijing.volces.com/api/v3/contents/generations/tasks" || req.Header.Get("Authorization") != "Bearer fixture-secret" {
					t.Fatal("invalid submit endpoint, method or authorization")
				}
				var payload struct {
					Content []struct {
						Type     string                            `json:"type"`
						Text     string                            `json:"text"`
						Role     aimodelruntime.VideoReferenceRole `json:"role"`
						ImageURL struct {
							URL string `json:"url"`
						} `json:"image_url"`
					} `json:"content"`
					GenerateAudio bool   `json:"generate_audio"`
					Watermark     bool   `json:"watermark"`
					Ratio         string `json:"ratio"`
				}
				body, _ := io.ReadAll(req.Body)
				if err := json.Unmarshal(body, &payload); err != nil {
					t.Fatal(err)
				}
				if !payload.GenerateAudio || payload.Watermark || len(payload.Content) != len(roles)+1 || payload.Content[0].Text != in.Request.Prompt {
					t.Fatal("invalid video intent mapping")
				}
				for i, role := range roles {
					item := payload.Content[i+1]
					if item.Role != role || item.Type != "image_url" || !strings.HasPrefix(item.ImageURL.URL, "data:image/png;base64,") {
						t.Fatal("reference role/data URL lost")
					}
				}
				if len(roles) > 0 && roles[0] == aimodelruntime.VideoFirstFrame && payload.Ratio != "adaptive" {
					t.Fatal("2.5 frame ratio was not forced to adaptive")
				}
				for _, field := range []string{"draft", "priority", "callback_url", "tools", "return_last_frame", "omni_reference_task_type"} {
					if strings.Contains(string(body), `"`+field+`"`) {
						t.Fatal("private option leaked")
					}
				}
				return arkVideoBody(`{"id":"task-1"}`), nil
			})
			if _, err := aimodelruntime.NewArkVideoAdapter(client).Submit(context.Background(), in); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestArkVideoReferenceSourcesAndExplicitFlags(t *testing.T) {
	for _, ref := range []aimodelruntime.VideoReference{
		{Role: aimodelruntime.VideoFirstFrame, URL: "https://8.8.8.8/first.png"},
		{Role: aimodelruntime.VideoFirstFrame, DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG)},
	} {
		in := arkVideoInput()
		off, on := false, true
		in.Request.GenerateAudio, in.Request.Watermark = &off, &on
		in.Request.References = []aimodelruntime.VideoReference{ref}
		client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["generate_audio"] != false || body["watermark"] != true {
				t.Fatal("explicit flags lost")
			}
			return arkVideoBody(`{"id":"task-1"}`), nil
		})
		if _, err := aimodelruntime.NewArkVideoAdapter(client).Submit(context.Background(), in); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range []aimodelruntime.VideoReference{
		{Role: aimodelruntime.VideoFirstFrame, URL: "http://8.8.8.8/a.png"},
		{Role: aimodelruntime.VideoFirstFrame, URL: "https://127.0.0.1/a.png"},
		{Role: aimodelruntime.VideoFirstFrame, DataURL: "data:image/PNG;base64," + base64.StdEncoding.EncodeToString(testPNG)},
		{Role: aimodelruntime.VideoFirstFrame, Data: testPNG, URL: "https://8.8.8.8/a.png"},
	} {
		in := arkVideoInput()
		in.Request.References = []aimodelruntime.VideoReference{ref}
		client := imageHTTPClient(func(*http.Request) (*http.Response, error) {
			return arkVideoBody(`{"id":"task-1"}`), nil
		})
		if _, err := aimodelruntime.NewArkVideoAdapter(client).Submit(context.Background(), in); err == nil {
			t.Fatal("unsafe or ambiguous reference accepted")
		}
	}
}

func TestArkVideoModelTiersAndProfilePin(t *testing.T) {
	for _, tc := range []struct {
		model, resolution string
		duration          int
		valid             bool
	}{
		{"2-5", "4k", 30, true}, {"2-5-flash", "1080p", 4, false}, {"2-5-flash", "720p", 30, true},
		{"2-0", "4k", 15, true}, {"2-0-fast", "1080p", 4, false}, {"2-0-mini", "4k", 4, false},
		{"2-0", "720p", 16, false}, {"2-5", "720p", 31, false}, {"2-5", "720p", 3, false},
		{"2-0", "480p", -1, true}, {"2-5", "480p", -1, true}, {"2-5", "480p", -2, false}, {"1-0", "720p", 4, false},
	} {
		t.Run(fmt.Sprintf("%s/%s/%d", tc.model, tc.resolution, tc.duration), func(t *testing.T) {
			in := arkVideoInput()
			in.Model.RemoteModelID = "doubao-seedance-" + tc.model + "-261000"
			in.Request.Resolution, in.Request.Duration = tc.resolution, tc.duration
			_, err := aimodelruntime.PrepareVideoIntent(in.Request, in.Model)
			if (err == nil) != tc.valid {
				t.Fatalf("unexpected tier validation: %v", err)
			}
		})
	}
	frame := aimodelruntime.VideoReference{Role: aimodelruntime.VideoFirstFrame, Data: testPNG}
	for _, refs := range [][]aimodelruntime.VideoReference{{frame}, {frame, {Role: aimodelruntime.VideoLastFrame, Data: testPNG}}} {
		in := arkVideoInput()
		in.Request.References = refs
		in.Request.Ratio = "16:9"
		if _, err := aimodelruntime.PrepareVideoIntent(in.Request, in.Model); err == nil || !strings.Contains(err.Error(), "adaptive") {
			t.Fatal("incompatible explicit ratio accepted")
		}
		in.Model.RemoteModelID = "doubao-seedance-2-0-260128"
		if _, err := aimodelruntime.PrepareVideoIntent(in.Request, in.Model); err != nil {
			t.Fatal(err)
		}
	}
	in := arkVideoInput()
	in.Model.BaseURL = "https://gateway.example.com/api/v3"
	in.Model.Config = map[string]any{"video_profile": "ark", "video_model_family": "seedance-2.5-flash"}
	in.Model.RemoteModelID = "ep-fixture"
	if _, err := aimodelruntime.PrepareVideoIntent(in.Request, in.Model); err != nil {
		t.Fatal(err)
	}
	in.Request.Resolution = "4k"
	if _, err := aimodelruntime.PrepareVideoIntent(in.Request, in.Model); err == nil {
		t.Fatal("pinned flash tier accepted 4k")
	}
	in = arkVideoInput()
	in.Request.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoLastFrame, Data: testPNG}}
	if _, err := aimodelruntime.PrepareVideoIntent(in.Request, in.Model); err == nil {
		t.Fatal("lone last frame accepted")
	}
	in.Request.References = append(in.Request.References, frame, aimodelruntime.VideoReference{Role: aimodelruntime.VideoReferenceImage, Data: testPNG})
	if _, err := aimodelruntime.PrepareVideoIntent(in.Request, in.Model); err == nil {
		t.Fatal("mixed reference modes accepted")
	}
}

func TestArkVideoPollStatesAndAsyncErrors(t *testing.T) {
	for _, state := range []aimodelruntime.VideoTaskState{aimodelruntime.VideoQueued, aimodelruntime.VideoRunning, aimodelruntime.VideoSucceeded, aimodelruntime.VideoFailed, aimodelruntime.VideoCancelled, aimodelruntime.VideoExpired} {
		in := arkVideoInput()
		calls := 0
		client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != "GET" || !strings.HasSuffix(req.URL.Path, "/tasks/task-1") {
				t.Fatal("invalid poll request")
			}
			return arkVideoBody(fmt.Sprintf(`{"id":"task-1","status":%q}`, state)), nil
		})
		status, err := aimodelruntime.NewArkVideoAdapter(client).Poll(context.Background(), "task-1", in.Model)
		if err != nil || status.State != state || calls != 1 {
			t.Fatalf("invalid state %s: %v", state, err)
		}
		if state == aimodelruntime.VideoCancelled && status.Failure.Category != aimodelruntime.ErrorCancelled {
			t.Fatal("cancelled classification lost")
		}
		if state == aimodelruntime.VideoExpired && (status.Failure.Category != aimodelruntime.ErrorTimeout || !strings.Contains(status.Failure.Message, "重新提交")) {
			t.Fatal("expired guidance lost")
		}
	}
	for _, tc := range []struct {
		code, message string
		category      aimodelruntime.ErrorCategory
		guide         string
	}{
		{"InvalidParameter.TaskTypeConstraint", "", aimodelruntime.ErrorInvalidRequest, "adaptive"},
		{"InvalidParameter.TaskTypeMismatch", "", aimodelruntime.ErrorInvalidRequest, "任务类型"},
		{"InputImageSensitiveContentDetected", "contains real person face", aimodelruntime.ErrorContentFiltered, "授权"},
		{"ModelNotOpen", "", aimodelruntime.ErrorPermissionDenied, ">200"},
		{"OutputVideoSensitiveContentDetected", "", aimodelruntime.ErrorContentFiltered, "安全审核"},
	} {
		in := arkVideoInput()
		for _, httpError := range []bool{false, true} {
			client := imageHTTPClient(func(*http.Request) (*http.Response, error) {
				body := fmt.Sprintf(`{"id":"task-1","status":"failed","error":{"code":%q,"message":%q}}`, tc.code, tc.message+" fixture-secret https://private.example/video")
				resp := arkVideoBody(body)
				if httpError {
					resp.StatusCode = 400
				}
				return resp, nil
			})
			status, err := aimodelruntime.NewArkVideoAdapter(client).Poll(context.Background(), "task-1", in.Model)
			var failure *aimodelruntime.RuntimeError
			if httpError {
				if !errors.As(err, &failure) {
					t.Fatal("HTTP error missing")
				}
			} else {
				failure = status.Failure
			}
			if failure == nil || failure.Category != tc.category || failure.Retryable || !strings.Contains(failure.Message, tc.guide) {
				t.Fatalf("classification %s: %+v", tc.code, failure)
			}
			encoded, _ := json.Marshal(failure)
			if strings.Contains(string(encoded), "fixture-secret") || strings.Contains(string(encoded), "private.example") {
				t.Fatal("provider diagnostic leaked")
			}
		}
	}
}

func TestArkVideoFetchFormatsUsageAndDownloadSafety(t *testing.T) {
	for _, format := range []string{"mp4", "mov", ""} {
		t.Run("format/"+format, func(t *testing.T) {
			in := arkVideoInput()
			downloads := 0
			client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "8.8.8.8" {
					downloads++
					if req.Header.Get("Authorization") != "" {
						t.Fatal("credential sent to artifact host")
					}
					brand := "isom"
					if format == "mov" {
						brand = "qt  "
					}
					return arkVideoBody("\x00\x00\x00\x18ftyp" + brand + "fixture-video"), nil
				}
				return arkVideoBody(fmt.Sprintf(`{"id":"task-1","status":"succeeded","output_format":%q,"content":{"video_url":"https://8.8.8.8/video?signature=private"},"usage":{"completion_tokens":12345,"total_tokens":12345}}`, format)), nil
			})
			response, err := aimodelruntime.NewArkVideoAdapter(client).Fetch(context.Background(), "task-1", in.Model)
			if err != nil {
				t.Fatal(err)
			}
			want := "video/mp4"
			if format == "mov" {
				want = "video/quicktime"
			}
			if downloads != 1 || response.MediaType != want || !response.Usage.Reported || *response.Usage.OutputTokens != 12345 || *response.Usage.InputTokens != 0 || *response.Usage.TotalTokens != 12345 || response.Usage.VideoSeconds != nil {
				t.Fatal("format/token billing mapping failed")
			}
			encoded, _ := json.Marshal(response)
			if strings.Contains(string(encoded), "signature") || strings.Contains(string(encoded), "fixture-video") {
				t.Fatal("artifact bytes/URL escaped response")
			}
		})
	}
	for _, tc := range []struct {
		name, url, state, format, data string
		status                         int
	}{
		{"private URL", "https://127.0.0.1/video", "succeeded", "mp4", "", 200},
		{"not ready", "https://8.8.8.8/video", "running", "mp4", "", 200},
		{"unknown format", "https://8.8.8.8/video", "succeeded", "avi", "", 200},
		{"expired URL", "https://8.8.8.8/video", "succeeded", "mp4", "", 403},
		{"not video", "https://8.8.8.8/video", "succeeded", "mp4", "<html>not video</html>", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := arkVideoInput()
			client := imageHTTPClient(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "8.8.8.8" {
					r := arkVideoBody(tc.data)
					r.StatusCode = tc.status
					return r, nil
				}
				return arkVideoBody(fmt.Sprintf(`{"id":"task-1","status":%q,"output_format":%q,"content":{"video_url":%q}}`, tc.state, tc.format, tc.url)), nil
			})
			if _, err := aimodelruntime.NewArkVideoAdapter(client).Fetch(context.Background(), "task-1", in.Model); err == nil {
				t.Fatal("invalid fetch accepted")
			}
		})
	}
}

func TestArkVideoRegistryAndSeedanceDiscovery(t *testing.T) {
	registry := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(registry); err != nil {
		t.Fatal(err)
	}
	provider, ok := registry.Get(aimodel.ProtocolArkVideo)
	if !ok || provider.ModelDiscovery || !hasDiscoveryFeature(provider.Capabilities.Features, aimodel.FeatureVideoGeneration) || !hasDiscoveryModality(provider.Capabilities.OutputModalities, aimodel.ModalityVideo) {
		t.Fatal("ark video provider capabilities missing")
	}
	adapter := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible)
	adapter.Client = &http.Client{Transport: discoveryTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "example.com" {
			return discoveryResponse(200, `{"data":[{"id":"doubao-seedance-2-5-261000"},{"id":"doubao-seedance-2-5-flash-261000"},{"id":"doubao-seedance-2-0-260128"}]}`), nil
		}
		return nil, context.DeadlineExceeded
	})}
	page, err := adapter.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://example.com/api/v3"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item.SuggestedType != aimodel.ModelTypeVideo {
			t.Fatal("Seedance was not classified as video")
		}
	}
}

// Live tests have their own explicit credentials and never print provider bodies,
// signed URLs or errors containing transport request URLs.
func TestLiveArkVideo(t *testing.T) {
	base, model, key := os.Getenv("AINP_TEST_VIDEO_ARK_BASE_URL"), os.Getenv("AINP_TEST_VIDEO_ARK_MODEL"), os.Getenv("AINP_TEST_VIDEO_ARK_API_KEY")
	if base == "" || model == "" || key == "" {
		t.Skip("AINP_TEST_VIDEO_ARK_BASE_URL/MODEL/API_KEY 未完整配置")
	}
	i2v := os.Getenv("AINP_TEST_VIDEO_ARK_I2V_MODEL")
	for _, mode := range []string{"text", "first_frame", "first_last_frame"} {
		t.Run(mode, func(t *testing.T) {
			if mode != "text" && i2v == "" {
				t.Skip("AINP_TEST_VIDEO_ARK_I2V_MODEL 未配置")
			}
			in := arkVideoInput()
			in.Model.BaseURL, in.Model.RemoteModelID, in.Model.Credential = base, model, key
			in.Request.Prompt = "A small red paper boat floats gently on calm blue water. No people."
			in.Request.Resolution = "480p"
			if mode != "text" {
				in.Model.RemoteModelID = i2v
				// A valid >=300px synthetic, face-free image avoids external assets.
				img := image.NewRGBA(image.Rect(0, 0, 320, 320))
				for y := 0; y < 320; y++ {
					for x := 0; x < 320; x++ {
						img.Set(x, y, color.RGBA{R: 30, G: 100, B: 220, A: 255})
					}
				}
				var data bytes.Buffer
				if err := png.Encode(&data, img); err != nil {
					t.Fatal(err)
				}
				in.Request.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, Data: data.Bytes(), MediaType: "image/png"}}
				if mode == "first_last_frame" {
					in.Request.References = append(in.Request.References, aimodelruntime.VideoReference{Role: aimodelruntime.VideoLastFrame, Data: data.Bytes(), MediaType: "image/png"})
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			adapter := aimodelruntime.NewArkVideoAdapter(nil)
			check := func(err error) {
				t.Helper()
				var re *aimodelruntime.RuntimeError
				if errors.As(err, &re) {
					if re.ProviderCode == "ark_model_not_enabled" {
						t.Skip("Seedance 尚未开通：需账户余额 >200 元或符合要求的资源包；开通后补测")
					}
					t.Fatalf("方舟视频验收失败 category=%s stage=%s", re.Category, re.Stage)
				}
				if err != nil {
					t.Fatal("方舟视频验收失败（已隐藏敏感诊断）")
				}
			}
			id, err := adapter.Submit(ctx, in)
			check(err)
			for {
				status, err := adapter.Poll(ctx, id, in.Model)
				check(err)
				if status.Failure != nil {
					check(status.Failure)
				}
				if status.State == aimodelruntime.VideoSucceeded {
					break
				}
				select {
				case <-ctx.Done():
					check(&aimodelruntime.RuntimeError{Category: aimodelruntime.ErrorTimeout, Stage: "poll"})
				case <-time.After(3 * time.Second):
				}
			}
			response, err := adapter.Fetch(ctx, id, in.Model)
			check(err)
			if len(response.Data) < 12 || response.MediaType != "video/mp4" && response.MediaType != "video/quicktime" || !response.Usage.Reported {
				t.Fatal("方舟产物或 token 计量不完整")
			}
		})
	}
}
