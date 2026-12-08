package tests

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/host"
	systemsettings "github.com/yzxingtu2026/ainp/platform/modules/system/settings"
)

type fakeVideoRuntime struct {
	adapter *aimodelruntime.FakeVideoAdapter
	model   *aimodel.ResolvedModel
}

type downstreamVideoModule struct{ invoked bool }

func (*downstreamVideoModule) ID() string { return "videoconsumer" }
func (m *downstreamVideoModule) Register(application *app.App) error {
	m.invoked = true
	_, err := aimodelruntime.RunVideoTask(context.Background(), application.VideoRuntime, aimodelruntime.VideoGenerateRequest{ModelAlias: "video-a", Prompt: "a running horse"}, time.Minute, time.Millisecond)
	return err
}

func (r fakeVideoRuntime) Submit(ctx context.Context, req aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	if err := req.Validate(); err != nil {
		return aimodelruntime.VideoTaskHandle{}, err
	}
	id, err := r.adapter.Submit(ctx, aimodelruntime.VideoAdapterRequest{Request: req, Model: r.model})
	return aimodelruntime.VideoTaskHandle{TaskID: id, InvocationID: "inv-1", Model: aimodelruntime.ModelSummary{Alias: req.ModelAlias}}, err
}
func (r fakeVideoRuntime) Poll(ctx context.Context, h aimodelruntime.VideoTaskHandle) (aimodelruntime.VideoTaskStatus, error) {
	return r.adapter.Poll(ctx, h.TaskID, r.model)
}
func (r fakeVideoRuntime) Fetch(ctx context.Context, h aimodelruntime.VideoTaskHandle) (*aimodelruntime.VideoGenerateResponse, error) {
	return r.adapter.Fetch(ctx, h.TaskID, r.model)
}

func TestVideoThreeStageFakeAndDownstreamHost(t *testing.T) {
	seconds := int64(8)
	adapter := &aimodelruntime.FakeVideoAdapter{Statuses: []aimodelruntime.VideoTaskStatus{{State: aimodelruntime.VideoQueued}, {State: aimodelruntime.VideoRunning}, {State: aimodelruntime.VideoSucceeded}}, Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("fake-mp4"), MediaType: "video/mp4", Usage: aimodelruntime.Usage{VideoSeconds: &seconds, Reported: true}}}
	runtime := fakeVideoRuntime{adapter: adapter, model: &aimodel.ResolvedModel{Protocol: aimodel.ProtocolOpenAICompatible}}
	module := &downstreamVideoModule{}
	if _, err := host.New(host.WithModules(module)); err != nil {
		t.Fatal(err)
	}
	application := &app.App{VideoRuntime: runtime, CreateGeneratedVideo: func(_ context.Context, _, _, _ string, data []byte) (string, string, error) {
		if string(data) != "fake-mp4" {
			t.Fatal("video bytes changed")
		}
		return "attachment-1", "rev-1", nil
	}}
	request := aimodelruntime.VideoGenerateRequest{ModelAlias: "video-a", Prompt: "a running horse"}
	result, err := aimodelruntime.RunVideoTask(context.Background(), application.VideoRuntime, request, time.Minute, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if result.Usage.VideoSeconds == nil || *result.Usage.VideoSeconds != 8 || adapter.PollCalls != 3 || adapter.FetchCalls != 1 {
		t.Fatalf("three-stage call failed: %#v", result)
	}
	id, rev, err := application.CreateGeneratedVideo(context.Background(), "", "horse.mp4", result.MediaType, result.Data)
	if err != nil || id != "attachment-1" || rev != "rev-1" {
		t.Fatalf("downstream attachment contract failed: %s %s %v", id, rev, err)
	}
	if err := module.Register(application); err != nil || !module.invoked {
		t.Fatalf("downstream video host contract failed: %v", err)
	}
}

func TestVideoValidationProfilesAndProtocolFailClosed(t *testing.T) {
	request := aimodelruntime.VideoGenerateRequest{ModelAlias: "video-a", Prompt: "horse", References: []aimodelruntime.VideoReference{{Role: aimodelruntime.VideoFirstFrame, Data: testPNG, MediaType: "image/png"}}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request.References[0].MediaType = "image/jpeg"
	if err := request.Validate(); err == nil {
		t.Fatal("reference mime mismatch accepted")
	}
	request.References[0].MediaType = "image/png"
	request.References = append(request.References, aimodelruntime.VideoReference{Role: aimodelruntime.VideoLastFrame, Data: testPNG, MediaType: "image/png"})
	unknown := &aimodel.ResolvedModel{BaseURL: "https://gateway.example.com", Protocol: aimodel.ProtocolOpenAICompatible}
	if _, err := aimodelruntime.PrepareVideoIntent(request, unknown); err == nil {
		t.Fatal("unknown provider accepted last_frame")
	}
	ark := &aimodel.ResolvedModel{BaseURL: "https://ark.cn-beijing.volces.com/api/v3", Protocol: aimodel.ProtocolArkVideo, RemoteModelID: "doubao-seedance-2-5-261000"}
	if _, err := aimodelruntime.PrepareVideoIntent(request, ark); err != nil {
		t.Fatal(err)
	}
	registry := aimodelruntime.NewVideoAdapterRegistry()
	if _, ok := registry.Get("unknown"); ok {
		t.Fatal("unknown video protocol resolved")
	}
	if err := registry.Register(aimodel.ProtocolOpenAICompatible, &aimodelruntime.FakeVideoAdapter{}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(aimodel.ProtocolOpenAICompatible, &aimodelruntime.FakeVideoAdapter{}); err == nil {
		t.Fatal("duplicate adapter accepted")
	}
	if _, err := aimodelruntime.PrepareVideoIntent(aimodelruntime.VideoGenerateRequest{ModelAlias: "x", Prompt: "x"}, &aimodel.ResolvedModel{Config: map[string]any{"video_profile": "invalid"}}); err == nil {
		t.Fatal("invalid pinned profile accepted")
	}
	if aimodel.VideoRequirements(true).ModelType != aimodel.ModelTypeVideo || !aimodel.FeatureVideoGeneration.Valid() {
		t.Fatal("video capability template invalid")
	}
}

func TestVideoFailedAndExpiredStates(t *testing.T) {
	for _, state := range []aimodelruntime.VideoTaskState{aimodelruntime.VideoFailed, aimodelruntime.VideoExpired, aimodelruntime.VideoCancelled} {
		adapter := &aimodelruntime.FakeVideoAdapter{Statuses: []aimodelruntime.VideoTaskStatus{{State: state}}}
		status, err := adapter.Poll(context.Background(), "task", &aimodel.ResolvedModel{})
		if err != nil || status.State != state || status.Failure == nil {
			t.Fatalf("status mapping failed: %s %v", status.State, err)
		}
		if state == aimodelruntime.VideoExpired && status.Failure.Category != aimodelruntime.ErrorTimeout {
			t.Fatalf("expired classification: %+v", status.Failure)
		}
		if state == aimodelruntime.VideoCancelled && status.Failure.Category != aimodelruntime.ErrorCancelled {
			t.Fatalf("cancelled classification: %+v", status.Failure)
		}
		_, err = aimodelruntime.RunVideoTask(context.Background(), fakeVideoRuntime{adapter: adapter, model: &aimodel.ResolvedModel{}}, aimodelruntime.VideoGenerateRequest{ModelAlias: "video", Prompt: "boat"}, time.Minute, time.Millisecond)
		if err == nil {
			t.Fatal("terminal failure did not stop video execution")
		}
	}
	deadline, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := (&aimodelruntime.FakeVideoAdapter{}).Poll(deadline, "task", &aimodel.ResolvedModel{})
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorCancelled {
		t.Fatalf("cancel classification: %v", err)
	}
}

func TestVideoTaskTimeoutSettingBounds(t *testing.T) {
	application := &app.App{Settings: setting.NewRegistry(), SettingValidators: setting.NewValidatorRegistry()}
	if err := systemsettings.RegisterExampleSettings(application); err != nil {
		t.Fatal(err)
	}
	definition, ok := application.Settings.GetDefinition("ai.video_task_timeout_seconds")
	if !ok || definition.Fields[0].Default != float64(900) {
		t.Fatalf("video timeout default: %#v", definition)
	}
	for _, tc := range []struct {
		seconds float64
		valid   bool
	}{{60, true}, {900, true}, {3600, true}, {59, false}, {3601, false}} {
		err := setting.ValidateValues(definition, map[string]any{"timeout_seconds": tc.seconds})
		if (err == nil) != tc.valid {
			t.Fatalf("timeout %v validation: %v", tc.seconds, err)
		}
	}
}
