package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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

func bailianVideoModel(base string) *aimodel.ResolvedModel {
	return &aimodel.ResolvedModel{Protocol: aimodel.ProtocolDashScopeVideo, BaseURL: base, Credential: "test-video-secret", RemoteModelID: "wan2.7-t2v"}
}
func bailianVideoRequest() aimodelruntime.VideoGenerateRequest {
	return aimodelruntime.VideoGenerateRequest{ModelAlias: "video-test", Prompt: "a boat moving on a calm lake"}
}
func videoTestFrame(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	frame := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			frame.SetRGBA(x, y, color.RGBA{uint8(x / 2), uint8(80 + y/2), 180, 255})
		}
	}
	if err := png.Encode(&buf, frame); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func videoJSONResponse(r *http.Request, body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}
func TestDashScopeVideoSubmitEndpointAndMedia(t *testing.T) {
	for _, base := range []string{
		"https://dashscope.aliyuncs.com",
		"https://dashscope.aliyuncs.com/compatible-mode/v1/",
		"https://ws-x.cn-beijing.maas.aliyuncs.com/compatible-mode/v1",
		"https://ws-x.ap-southeast-1.maas.aliyuncs.com/other/path",
	} {
		for _, mode := range []string{"text", "first", "first_last"} {
			t.Run(base+"/"+mode, func(t *testing.T) {
				request := bailianVideoRequest()
				request.Ratio = "9:16"
				if mode != "text" {
					data := videoTestFrame(t)
					request.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), MediaType: "image/png"}}
					if mode == "first_last" {
						request.References = append(request.References, aimodelruntime.VideoReference{Role: aimodelruntime.VideoLastFrame, URL: "http://example.com/last.png"})
					}
				}
				calls := 0
				client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Method != "POST" || r.URL.Path != "/api/v1/services/aigc/video-generation/video-synthesis" || r.Header.Get("X-DashScope-Async") != "enable" || r.Header.Get("Authorization") != "Bearer test-video-secret" {
						t.Fatal("incorrect submit endpoint or headers")
					}
					if !strings.HasPrefix(base, r.URL.Scheme+"://"+r.URL.Host) {
						t.Fatal("endpoint host changed")
					}
					var payload struct {
						Model string
						Input struct {
							Prompt string
							Media  []struct{ Type, URL string }
						}
						Parameters map[string]any
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if payload.Model != "wan2.7-t2v" || payload.Input.Prompt != request.Prompt || payload.Parameters["duration"] != float64(5) || payload.Parameters["resolution"] != "1080P" || payload.Parameters["watermark"] != false {
						t.Fatal("intent or default mapping failed")
					}
					if _, ok := payload.Parameters["prompt_extend"]; ok {
						t.Fatal("private prompt_extend must use provider default")
					}
					if mode == "text" {
						if payload.Parameters["ratio"] != "9:16" || len(payload.Input.Media) != 0 {
							t.Fatal("t2v mapping failed")
						}
					} else {
						if _, ok := payload.Parameters["ratio"]; ok {
							t.Fatal("i2v must not send ratio")
						}
						if payload.Input.Media[0].Type != "first_frame" || !strings.HasPrefix(payload.Input.Media[0].URL, "data:image/png;base64,") {
							t.Fatal("first frame mapping failed")
						}
						if mode == "first_last" && (len(payload.Input.Media) != 2 || payload.Input.Media[1].Type != "last_frame" || payload.Input.Media[1].URL != "http://example.com/last.png") {
							t.Fatal("last frame mapping failed")
						}
					}
					return videoJSONResponse(r, `{"output":{"task_id":"task-1","task_status":"PENDING"}}`), nil
				})
				id, err := aimodelruntime.NewDashScopeVideoAdapter(client).Submit(context.Background(), aimodelruntime.VideoAdapterRequest{Request: request, Model: bailianVideoModel(base)})
				if err != nil || id != "task-1" || calls != 1 {
					t.Fatalf("submit failed: %v", err)
				}
			})
		}
	}
}

func TestDashScopeVideoProfileAndValidation(t *testing.T) {
	for _, base := range []string{"https://dashscope.aliyuncs.com", "https://ws-x.cn-beijing.maas.aliyuncs.com/compatible-mode/v1", "https://ws-x.ap-southeast-1.maas.aliyuncs.com"} {
		out, err := aimodelruntime.PrepareVideoIntent(bailianVideoRequest(), bailianVideoModel(base))
		if err != nil || out.Resolution != "1080P" || out.Duration != 5 || out.Ratio != "16:9" {
			t.Fatalf("host profile failed: %v", err)
		}
	}
	pinned := bailianVideoModel("https://example.com/proxy/v1")
	pinned.Config = map[string]any{"video_profile": "bailian"}
	if out, err := aimodelruntime.PrepareVideoIntent(bailianVideoRequest(), pinned); err != nil || out.Duration != 5 {
		t.Fatal("pinned profile failed")
	}
	for _, mutate := range []func(*aimodelruntime.VideoGenerateRequest){
		func(r *aimodelruntime.VideoGenerateRequest) { r.Resolution = "480P" },
		func(r *aimodelruntime.VideoGenerateRequest) { r.Duration = 1 },
		func(r *aimodelruntime.VideoGenerateRequest) { r.Duration = 16 },
		func(r *aimodelruntime.VideoGenerateRequest) { r.Ratio = "21:9" },
		func(r *aimodelruntime.VideoGenerateRequest) { v := false; r.GenerateAudio = &v },
		func(r *aimodelruntime.VideoGenerateRequest) {
			r.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoLastFrame, Data: videoTestFrame(t)}}
		},
		func(r *aimodelruntime.VideoGenerateRequest) {
			r.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoReferenceImage, Data: videoTestFrame(t)}}
		},
		func(r *aimodelruntime.VideoGenerateRequest) {
			r.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, Data: testPNG}}
		},
		func(r *aimodelruntime.VideoGenerateRequest) {
			r.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, URL: "https://127.0.0.1/frame.png"}}
		},
		func(r *aimodelruntime.VideoGenerateRequest) {
			r.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, DataURL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(videoTestFrame(t))}}
		},
	} {
		req := bailianVideoRequest()
		mutate(&req)
		client := imageHTTPClient(func(*http.Request) (*http.Response, error) {
			t.Fatal("invalid intent reached provider")
			return nil, nil
		})
		_, err := aimodelruntime.NewDashScopeVideoAdapter(client).Submit(context.Background(), aimodelruntime.VideoAdapterRequest{Request: req, Model: pinned})
		var re *aimodelruntime.RuntimeError
		if !errors.As(err, &re) || !strings.ContainsAny(re.Message, "百炼视频参考图") {
			t.Fatalf("missing safe actionable validation: %v", err)
		}
	}
	frame := videoTestFrame(t)
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(frame)
	req := bailianVideoRequest()
	req.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, DataURL: dataURL}}
	prepared, err := aimodelruntime.PrepareVideoIntent(req, pinned)
	if err != nil || len(prepared.References[0].Data) != len(frame) || prepared.References[0].DataURL != "" || req.References[0].DataURL != dataURL {
		t.Fatal("DataURL canonicalization lost byte accounting or mutated caller")
	}
	registry := aimodel.NewProviderTypeRegistry()
	if err := aimodel.RegisterBuiltinProviderTypes(registry); err != nil {
		t.Fatal(err)
	}
	pt, ok := registry.Get(aimodel.ProtocolDashScopeVideo)
	if !ok || pt.ModelDiscovery || !aimodel.Satisfies(pt.Capabilities, aimodel.VideoRequirements(true)) {
		t.Fatal("video protocol capability declaration failed")
	}
}

func TestDashScopeVideoStatesErrorsAndDownload(t *testing.T) {
	for _, tc := range []struct {
		status  string
		state   aimodelruntime.VideoTaskState
		failure aimodelruntime.ErrorCategory
	}{
		{"PENDING", aimodelruntime.VideoQueued, ""}, {"RUNNING", aimodelruntime.VideoRunning, ""}, {"SUCCEEDED", aimodelruntime.VideoSucceeded, ""},
		{"FAILED", aimodelruntime.VideoFailed, aimodelruntime.ErrorInvalidRequest}, {"CANCELED", aimodelruntime.VideoFailed, aimodelruntime.ErrorCancelled}, {"UNKNOWN", aimodelruntime.VideoExpired, aimodelruntime.ErrorTimeout},
	} {
		calls := 0
		client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "GET" || r.URL.Path != "/api/v1/tasks/task-1" {
				t.Fatal("incorrect poll path")
			}
			return videoJSONResponse(r, `{"output":{"task_id":"task-1","task_status":"`+tc.status+`","code":"InvalidParameter","message":"secret prompt https://secret.example/video"}}`), nil
		})
		status, err := aimodelruntime.NewDashScopeVideoAdapter(client).Poll(context.Background(), "task-1", bailianVideoModel("https://dashscope.aliyuncs.com/compatible-mode/v1"))
		if err != nil || status.State != tc.state || calls != 1 {
			t.Fatalf("state %s failed: %v", tc.status, err)
		}
		if tc.failure != "" && (status.Failure == nil || status.Failure.Category != tc.failure || strings.Contains(status.Failure.Error(), "secret")) {
			t.Fatalf("unsafe failure for %s", tc.status)
		}
	}
	for _, tc := range []struct {
		code     string
		http     int
		category aimodelruntime.ErrorCategory
	}{
		{"RegionMismatch", 400, aimodelruntime.ErrorProviderRegionMismatch}, {"InvalidApiKey", 401, aimodelruntime.ErrorAuthenticationFailed},
		{"AccessDenied", 403, aimodelruntime.ErrorPermissionDenied}, {"ModelNotFound", 404, aimodelruntime.ErrorModelNotFound},
		{"InvalidParameter", 400, aimodelruntime.ErrorInvalidRequest}, {"Throttling", 429, aimodelruntime.ErrorRateLimited},
		{"DataInspectionFailed", 400, aimodelruntime.ErrorContentFiltered},
	} {
		client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
			resp := videoJSONResponse(r, `{"code":"`+tc.code+`","message":"SECRET BODY"}`)
			resp.StatusCode = tc.http
			return resp, nil
		})
		_, err := aimodelruntime.NewDashScopeVideoAdapter(client).Submit(context.Background(), aimodelruntime.VideoAdapterRequest{Request: bailianVideoRequest(), Model: bailianVideoModel("https://dashscope.aliyuncs.com")})
		var re *aimodelruntime.RuntimeError
		if !errors.As(err, &re) || re.Category != tc.category || strings.Contains(re.Error(), "SECRET") {
			t.Fatalf("classification %s failed: %v", tc.code, err)
		}
	}
	calls := 0
	mp4 := []byte("\x00\x00\x00\x18ftypmp42fake-video")
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path == "/api/v1/tasks/task-1" {
			return videoJSONResponse(r, `{"output":{"task_id":"task-1","task_status":"SUCCEEDED","video_url":"https://example.com/video.mp4?signature=SECRET"},"usage":{"duration":5,"SR":720,"video_count":1}}`), nil
		}
		if r.Header.Get("Authorization") != "" {
			t.Fatal("API key forwarded to artifact host")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(mp4)), Request: r}, nil
	})
	result, err := aimodelruntime.NewDashScopeVideoAdapter(client).Fetch(context.Background(), "task-1", bailianVideoModel("https://dashscope.aliyuncs.com"))
	if err != nil || calls != 2 || result.MediaType != "video/mp4" || !bytes.Equal(result.Data, mp4) || result.Usage.VideoSeconds == nil || *result.Usage.VideoSeconds != 5 || result.Usage.TotalTokens != nil {
		t.Fatalf("fetch or seconds metering failed: %v", err)
	}
	encoded, _ := json.Marshal(result)
	if bytes.Contains(encoded, []byte("SECRET")) || bytes.Contains(encoded, mp4) {
		t.Fatal("artifact leaked into response projection")
	}
}

// This bridge exercises the public runtime orchestration without a database.
// Alias resolution and Invocation persistence are covered separately with PG.
type bailianAdapterRuntime struct {
	adapter aimodelruntime.VideoAdapter
	model   *aimodel.ResolvedModel
}

func (r bailianAdapterRuntime) Submit(ctx context.Context, req aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	id, err := r.adapter.Submit(ctx, aimodelruntime.VideoAdapterRequest{Request: req, Model: r.model})
	return aimodelruntime.VideoTaskHandle{TaskID: id}, err
}
func (r bailianAdapterRuntime) Poll(ctx context.Context, h aimodelruntime.VideoTaskHandle) (aimodelruntime.VideoTaskStatus, error) {
	return r.adapter.Poll(ctx, h.TaskID, r.model)
}
func (r bailianAdapterRuntime) Fetch(ctx context.Context, h aimodelruntime.VideoTaskHandle) (*aimodelruntime.VideoGenerateResponse, error) {
	return r.adapter.Fetch(ctx, h.TaskID, r.model)
}

func TestLiveDashScopeVideoGeneration(t *testing.T) {
	base, model, key := os.Getenv("AINP_TEST_VIDEO_BAILIAN_BASE_URL"), os.Getenv("AINP_TEST_VIDEO_BAILIAN_MODEL"), os.Getenv("AINP_TEST_VIDEO_BAILIAN_API_KEY")
	if base == "" || model == "" || key == "" {
		t.Skip("百炼视频环境变量不完整；需要 AINP_TEST_VIDEO_BAILIAN_BASE_URL/MODEL/API_KEY")
	}
	for _, mode := range []string{"text", "first", "first_last"} {
		t.Run(mode, func(t *testing.T) {
			remote := model
			req := bailianVideoRequest()
			req.Duration = 2
			req.Resolution = "720P"
			if mode != "text" {
				remote = os.Getenv("AINP_TEST_VIDEO_BAILIAN_I2V_MODEL")
				if remote == "" {
					t.Skip("未配置 AINP_TEST_VIDEO_BAILIAN_I2V_MODEL")
				}
				req.References = []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, Data: videoTestFrame(t), MediaType: "image/png"}}
				if mode == "first_last" {
					req.References = append(req.References, aimodelruntime.VideoReference{Role: aimodelruntime.VideoLastFrame, Data: videoTestFrame(t), MediaType: "image/png"})
				}
			}
			resolved := &aimodel.ResolvedModel{Protocol: aimodel.ProtocolDashScopeVideo, BaseURL: base, Credential: key, RemoteModelID: remote}
			runtime := bailianAdapterRuntime{adapter: aimodelruntime.NewDashScopeVideoAdapter(nil), model: resolved}
			response, err := aimodelruntime.RunVideoTask(context.Background(), runtime, req, time.Hour, 10*time.Second)
			if err != nil {
				var re *aimodelruntime.RuntimeError
				if errors.As(err, &re) {
					if re.Category == aimodelruntime.ErrorPermissionDenied || re.Category == aimodelruntime.ErrorModelNotFound {
						t.Skipf("百炼模型尚未开通或未授权（%s）；开通后补测", re.Category)
					}
					t.Fatalf("百炼视频链路失败：category=%s stage=%s guidance=%s", re.Category, re.Stage, re.Message)
				}
				t.Fatalf("百炼视频链路失败：%T", err)
			}
			if response.MediaType != "video/mp4" || len(response.Data) < 12 || response.Usage.VideoSeconds == nil || *response.Usage.VideoSeconds <= 0 {
				t.Fatal("真实端点未返回 MP4 字节或秒计量")
			}
			t.Logf("百炼视频链路成功：MP4 %d bytes，计费 %d 秒", len(response.Data), *response.Usage.VideoSeconds)
		})
	}
}

func TestDashScopeVideoRejectsUnsafeOrMalformedResults(t *testing.T) {
	for _, tc := range []struct {
		name, body         string
		redirect, oversize bool
	}{
		{name: "unknown status", body: `{"output":{"task_status":"SURPRISE"}}`},
		{name: "pending fetch", body: `{"output":{"task_status":"PENDING"}}`},
		{name: "wrong task", body: `{"output":{"task_id":"another-task","task_status":"SUCCEEDED"}}`},
		{name: "private artifact", body: `{"output":{"task_status":"SUCCEEDED","video_url":"https://127.0.0.1/video"}}`},
		{name: "invalid usage", body: `{"output":{"task_status":"SUCCEEDED"},"usage":{"duration":-1}}`},
		{name: "multiple videos", body: `{"output":{"task_status":"SUCCEEDED"},"usage":{"video_count":2}}`},
		{name: "not mp4", body: `{"output":{"task_status":"SUCCEEDED","video_url":"https://example.com/video"}}`},
		{name: "redirect", body: `{"output":{"task_status":"SUCCEEDED","video_url":"https://example.com/video"}}`, redirect: true},
		{name: "oversize", body: `{"output":{"task_status":"SUCCEEDED","video_url":"https://example.com/video"}}`, oversize: true},
		{name: "oversize task body", body: strings.Repeat("x", (1<<20)+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := imageHTTPClient(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Path, "/api/v1/tasks/") {
					return videoJSONResponse(r, tc.body), nil
				}
				resp := videoJSONResponse(r, "not mp4")
				if tc.redirect {
					redirected := r.Clone(r.Context())
					u := *r.URL
					u.Path = "/redirected"
					redirected.URL = &u
					resp.Request = redirected
				}
				if tc.oversize {
					resp.ContentLength = aimodelruntime.MaxVideoBytes + 1
				}
				return resp, nil
			})
			_, err := aimodelruntime.NewDashScopeVideoAdapter(client).Fetch(context.Background(), "task-1", bailianVideoModel("https://dashscope.aliyuncs.com"))
			if err == nil {
				t.Fatal("unsafe or malformed artifact accepted")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := imageHTTPClient(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() })
	_, err := aimodelruntime.NewDashScopeVideoAdapter(client).Poll(ctx, "task-1", bailianVideoModel("https://dashscope.aliyuncs.com"))
	var re *aimodelruntime.RuntimeError
	if !errors.As(err, &re) || re.Category != aimodelruntime.ErrorCancelled {
		t.Fatal("cancellation was not propagated")
	}
}

func TestDashScopeWanDiscoveryTaggingRemainsUnconfirmed(t *testing.T) {
	adapter := aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible)
	adapter.Client = &http.Client{Transport: discoveryTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "example.com" {
			return discoveryResponse(200, `{"data":[{"id":"wan2.7-t2v"},{"id":"wan2.7-i2v"}]}`), nil
		}
		return discoveryResponse(200, `{"data":[]}`), nil
	})}
	page, err := adapter.Discover(context.Background(), aimodel.DiscoveryRequest{BaseURL: "https://example.com", ProviderCode: "bailian"})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("discovery failed: %v", err)
	}
	for _, model := range page.Items {
		if model.SuggestedType != aimodel.ModelTypeVideo || model.MetadataConfirmed {
			t.Fatal("wan2.7 must be tagged video without inferring confirmed capabilities")
		}
	}
}
