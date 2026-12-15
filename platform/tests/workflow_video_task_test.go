package tests

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/migrations"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

type observedRuntime struct {
	aimodelruntime.VideoRuntime
	onCall func(string)
}

func (r observedRuntime) Submit(ctx context.Context, req aimodelruntime.VideoGenerateRequest) (aimodelruntime.VideoTaskHandle, error) {
	h, err := r.VideoRuntime.Submit(ctx, req)
	r.onCall("submit")
	return h, err
}

func (r observedRuntime) Poll(ctx context.Context, h aimodelruntime.VideoTaskHandle) (aimodelruntime.VideoTaskStatus, error) {
	r.onCall("poll")
	status, err := r.VideoRuntime.Poll(ctx, h)
	if status.Failure != nil {
		// The production Invocation service returns both status and error.
		return status, status.Failure
	}
	return status, err
}

func (r observedRuntime) Fetch(ctx context.Context, h aimodelruntime.VideoTaskHandle) (*aimodelruntime.VideoGenerateResponse, error) {
	r.onCall("fetch")
	return r.VideoRuntime.Fetch(ctx, h)
}

func TestWorkflowVideoObserver(t *testing.T) {
	for _, tc := range []struct {
		final aimodelruntime.VideoTaskState
		stage aimodelruntime.VideoStage
	}{
		{aimodelruntime.VideoSucceeded, aimodelruntime.StageDownloading},
		{aimodelruntime.VideoExpired, aimodelruntime.StageExpired},
		{aimodelruntime.VideoFailed, aimodelruntime.StageFailed},
		{aimodelruntime.VideoCancelled, aimodelruntime.StageCancelled},
	} {
		t.Run(string(tc.final), func(t *testing.T) {
			adapter := &aimodelruntime.FakeVideoAdapter{Statuses: []aimodelruntime.VideoTaskStatus{
				{State: aimodelruntime.VideoQueued}, {State: aimodelruntime.VideoQueued},
				{State: aimodelruntime.VideoRunning}, {State: aimodelruntime.VideoRunning}, {State: tc.final},
			}, Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("video")}}
			var stages []aimodelruntime.VideoStage
			rt := observedRuntime{fakeVideoRuntime{adapter: adapter}, func(call string) {
				if call == "poll" && adapter.PollCalls == 0 && !slices.Equal(stages, []aimodelruntime.VideoStage{"submitting", "submitted"}) {
					t.Fatal("poll before durable handle")
				}
			}}
			req := aimodelruntime.VideoGenerateRequest{ModelAlias: "video", Prompt: "sample", Observe: func(_ context.Context, e aimodelruntime.VideoTaskEvent) error {
				if e.Stage == "submitting" && len(adapter.Submissions) != 0 {
					t.Fatal("missing intent before payment")
				}
				if e.Stage == "submitted" && (e.InvocationID != "inv-1" || e.ProviderTaskID != "fake-video-task") {
					t.Fatal("missing handle")
				}
				stages = append(stages, e.Stage)
				return nil
			}}
			_, err := aimodelruntime.RunVideoTask(t.Context(), rt, req, time.Minute, time.Millisecond)
			if (err == nil) != (tc.final == aimodelruntime.VideoSucceeded) || !slices.Equal(stages, []aimodelruntime.VideoStage{"submitting", "submitted", "queued", "generating", tc.stage}) {
				t.Fatal("unexpected observations", stages, err)
			}
			if len(adapter.Submissions) != 1 || adapter.Submissions[0].Request.Observe != nil {
				t.Fatal("observer crossed the adapter boundary")
			}
		})
	}
}

func TestWorkflowVideoCheckpointFailure(t *testing.T) {
	for _, stage := range []aimodelruntime.VideoStage{"submitting", "submitted", "downloading", "saving"} {
		t.Run(string(stage), func(t *testing.T) {
			ctx, models, svc := generationFixture(t)
			svc.Settings, _ = newVideoTestSettings(t)
			adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("fixture"), MediaType: "video/mp4"}}
			svc.Video = fakeVideoRuntime{adapter, models["video-default"]}
			svc.SaveVideo = func(context.Context, string, string, string, []byte) (string, string, error) {
				t.Fatal("storage after rejected checkpoint")
				return "", "", nil
			}
			req := workflow.MediaRequest{Kind: "video.generate", WaiveConfirmation: true, Arguments: workflow.MediaArguments{Prompt: "video"},
				ObserveVideo: func(_ context.Context, e aimodelruntime.VideoTaskEvent) error {
					if e.Stage == stage {
						return errors.New("private storage information")
					}
					return nil
				}}
			_, err := svc.Generate(ctx, req)
			if !errors.Is(err, aimodelruntime.ErrVideoCheckpoint) || strings.Contains(err.Error(), "private") {
				t.Fatal("unsafe checkpoint failure", err)
			}
			req.Resume = true
			if _, err := svc.Generate(ctx, req); err == nil {
				t.Fatal("missing attachment accepted")
			}
			if (stage == "submitting" && len(adapter.Submissions) != 0) || (stage != "submitting" && len(adapter.Submissions) != 1) ||
				(stage == "submitted" && adapter.PollCalls != 0) || (stage == "downloading" && adapter.FetchCalls != 0) {
				t.Fatal("continued after a failed write or resubmitted")
			}
		})
	}
}

// Interrupt the executor in a subprocess. The counter and attachment stub are
// separate from the observer so that forgetting a checkpoint cannot mask a call.
func TestWorkflowVideoFailureWindows(t *testing.T) {
	if dir := os.Getenv("WORKFLOW_VIDEO_WINDOW_DIR"); dir != "" {
		videoWindowWorker(t, dir, os.Getenv("WORKFLOW_VIDEO_WINDOW"))
		return
	}
	for _, tc := range []struct{ window, stage string }{
		{"submit", "submitting"}, {"poll", "submitted"}, {"fetch", "downloading"}, {"saved", "saving"},
	} {
		t.Run(tc.window, func(t *testing.T) {
			dir := t.TempDir()
			child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWorkflowVideoFailureWindows$")
			child.Env = append(os.Environ(), "WORKFLOW_VIDEO_WINDOW_DIR="+dir, "WORKFLOW_VIDEO_WINDOW="+tc.window)
			var exit *exec.ExitError
			if err := child.Run(); !errors.As(err, &exit) || exit.ExitCode() != 77 {
				t.Fatal("did not reach interruption window", err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "checkpoint"))
			var e aimodelruntime.VideoTaskEvent
			if err != nil || json.Unmarshal(raw, &e) != nil || string(e.Stage) != tc.stage {
				t.Fatal("wrong last checkpoint", err)
			}
			if tc.window == "poll" && (e.InvocationID != "inv-1" || e.ProviderTaskID != "fake-video-task") {
				t.Fatal("handle not saved before first poll")
			}
			videoWindowWorker(t, dir, "")
			count, err := os.ReadFile(filepath.Join(dir, "submits"))
			if err != nil || string(count) != "1" {
				t.Fatal("unexpected submission count", len(count), err)
			}
			t.Logf("interrupted at %s, submissions after redelivery=%d, reused=%t", tc.stage, len(count), tc.window == "saved")
		})
	}
}

func videoWindowWorker(t *testing.T, dir, window string) {
	t.Helper()
	ctx, models, svc := generationFixture(t)
	svc.Settings, _ = newVideoTestSettings(t)
	adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("sample"), MediaType: "video/mp4"}}
	svc.Video = observedRuntime{fakeVideoRuntime{adapter, models["video-default"]}, func(call string) {
		if call == "submit" {
			file, err := os.OpenFile(filepath.Join(dir, "submits"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = file.WriteString("1")
			if file.Close() != nil || err != nil {
				t.Fatal("count failed")
			}
		}
		if call == window {
			os.Exit(77)
		}
	}}
	svc.SaveVideo = func(_ context.Context, id, _, _ string, _ []byte) (string, string, error) {
		if err := os.WriteFile(filepath.Join(dir, "attachment"), []byte(id), 0600); err != nil {
			t.Fatal(err)
		}
		if window == "saved" {
			os.Exit(77)
		}
		return id, "rev", nil
	}
	svc.LookupVideo = func(_ context.Context, id string) (*aimodelruntime.ContentPart, error) {
		data, err := os.ReadFile(filepath.Join(dir, "attachment"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil || string(data) != id {
			return nil, errors.New("unexpected attachment")
		}
		return &aimodelruntime.ContentPart{VideoAttachmentID: id, AttachmentRevision: "rev", Video: &aimodelruntime.VideoMetadata{SizeBytes: 6, MediaType: "video/mp4"}}, nil
	}
	req := workflow.MediaRequest{Kind: "video.generate", WaiveConfirmation: true, Resume: window == "", Arguments: workflow.MediaArguments{Prompt: "sample"},
		ObserveVideo: func(_ context.Context, e aimodelruntime.VideoTaskEvent) error {
			raw, _ := json.Marshal(e)
			return os.WriteFile(filepath.Join(dir, "checkpoint"), raw, 0600)
		}}
	out, err := svc.Generate(ctx, req)
	if window != "" {
		t.Fatal("worker did not stop", err)
	}
	_, statErr := os.Stat(filepath.Join(dir, "attachment"))
	if (statErr == nil) != (err == nil) || (err == nil && (out.AttachmentID != aimodelruntime.VideoAttachmentID(auth.MustFromContext(ctx).WorkflowNodeRunID) || out.Revision != "rev")) {
		t.Fatal("unsafe recovery", err)
	}
}

func TestWorkflowVideoLostAcknowledgements(t *testing.T) {
	for _, fail := range []string{"submit", "download", "save"} {
		t.Run(fail, func(t *testing.T) {
			ctx, models, svc := generationFixture(t)
			svc.Settings, _ = newVideoTestSettings(t)
			adapter := &aimodelruntime.FakeVideoAdapter{Response: &aimodelruntime.VideoGenerateResponse{Data: []byte("fixture"), MediaType: "video/mp4"}}
			private := errors.New("private provider response")
			if fail == "submit" {
				adapter.SubmitFail = private
			} else if fail == "download" {
				adapter.FetchFail = private
			}
			svc.Video = fakeVideoRuntime{adapter, models["video-default"]}
			var saved *aimodelruntime.ContentPart
			svc.SaveVideo = func(_ context.Context, id, _, mime string, data []byte) (string, string, error) {
				saved = &aimodelruntime.ContentPart{VideoAttachmentID: id, AttachmentRevision: "rev", Video: &aimodelruntime.VideoMetadata{MediaType: mime, SizeBytes: int64(len(data))}}
				return "", "", private
			}
			svc.LookupVideo = func(context.Context, string) (*aimodelruntime.ContentPart, error) { return saved, nil }
			req := workflow.MediaRequest{Kind: "video.generate", WaiveConfirmation: true, Arguments: workflow.MediaArguments{Prompt: "sample"}}
			for _, resume := range []bool{false, true} {
				req.Resume = resume
				out, err := svc.Generate(ctx, req)
				if (err == nil) != (fail == "save") || err != nil && strings.Contains(err.Error(), "private") || err == nil && out.Revision != "rev" || len(adapter.Submissions) != 1 {
					t.Fatal("unexpected result after lost acknowledgement", err)
				}
			}
			if saved != nil {
				saved.VideoAttachmentID = "wrong-task"
				if _, err := svc.Generate(ctx, req); err == nil || len(adapter.Submissions) != 1 {
					t.Fatal("unverified attachment accepted")
				}
			}
		})
	}
}

func TestWorkflowVideoStageContract(t *testing.T) {
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	a := app.New(nil, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	stages, ok := a.CodeSets.Get("workflow.video_stage")
	migration, err := migrations.Find(103)
	if !ok || err != nil || len(stages.Items) != 11 {
		t.Fatal("incomplete video lifecycle", err)
	}
	for _, item := range stages.Items {
		if !strings.Contains(migration.SQL, "'"+item.Value+"'") {
			t.Fatal("stage missing from migration", item.Value)
		}
		for _, lang := range i18n.AvailableLangs() {
			if i18n.T(lang, item.LabelKey) == item.LabelKey {
				t.Fatal("stage translation missing", lang, item.Value)
			}
		}
	}
	var legacy studio.WorkflowNodeRun
	if err := json.Unmarshal([]byte(`{"id":"old","status":"succeeded","output_json":{"attachment_id":"clip"}}`), &legacy); err != nil || legacy.Video != nil {
		t.Fatal("legacy history requires video metadata", err)
	}
	raw, err := json.Marshal(legacy)
	if err != nil || strings.Contains(string(raw), "video") || strings.Contains(string(raw), "revision") {
		t.Fatal("internal fields exposed for legacy row", err)
	}
}
