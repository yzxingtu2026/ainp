package aimodelruntime

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

// VideoReferenceRole describes the public intent, not a provider wire field.
type VideoReferenceRole string

const (
	VideoFirstFrame     VideoReferenceRole = "first_frame"
	VideoLastFrame      VideoReferenceRole = "last_frame"
	VideoReferenceImage VideoReferenceRole = "reference_image"
)

const maxVideoReferenceImages = 9

type VideoReference struct {
	Role      VideoReferenceRole `json:"role"`
	Data      []byte             `json:"-"`
	DataURL   string             `json:"-"`
	URL       string             `json:"-"`
	MediaType string             `json:"media_type"`
}

type VideoGenerateRequest struct {
	Observe       VideoTaskObserver `json:"-"`
	Target        *GenerationTarget `json:"-"`
	ModelAlias    string            `json:"model_alias"`
	Prompt        string            `json:"prompt"`
	References    []VideoReference  `json:"references,omitempty"`
	Resolution    string            `json:"resolution,omitempty"`
	Duration      int               `json:"duration,omitempty"`
	Ratio         string            `json:"ratio,omitempty"`
	GenerateAudio *bool             `json:"generate_audio,omitempty"`
	Watermark     *bool             `json:"watermark,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
}

func (r VideoGenerateRequest) Validate() error {
	invalid := func(message string) error {
		return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: message}
	}
	if strings.TrimSpace(r.ModelAlias) == "" || strings.TrimSpace(r.Prompt) == "" || len(r.Prompt) > 16000 {
		return invalid("model_alias and prompt are required and prompt must be at most 16000 characters")
	}
	if len(r.References) > maxVideoReferenceImages || r.Duration < -1 || r.Duration > 60 || len(r.Resolution) > 32 || len(r.Ratio) > 32 {
		return invalid("video intent exceeds supported limits")
	}
	seen := map[VideoReferenceRole]bool{}
	for _, ref := range r.References {
		if ref.Role != VideoFirstFrame && ref.Role != VideoLastFrame && ref.Role != VideoReferenceImage || (ref.Role != VideoReferenceImage && seen[ref.Role]) {
			return invalid("invalid or duplicate video reference role")
		}
		seen[ref.Role] = true
		data, _, err := decodeVideoReference(ref)
		if err != nil {
			return err
		}
		if r.Target != nil && r.Target.protocol == aimodel.ProtocolDashScopeVideo && len(data) > 0 {
			if err := validateBailianFrame(data); err != nil {
				return err
			}
		}
	}
	return nil
}

type VideoTaskState string

const (
	VideoQueued    VideoTaskState = "queued"
	VideoRunning   VideoTaskState = "running"
	VideoSucceeded VideoTaskState = "succeeded"
	VideoFailed    VideoTaskState = "failed"
	VideoExpired   VideoTaskState = "expired"
	VideoCancelled VideoTaskState = "cancelled"
)

type VideoTaskHandle struct {
	TaskID       string       `json:"task_id"`
	InvocationID string       `json:"invocation_id"`
	Model        ModelSummary `json:"model"`
}

type VideoTaskStatus struct {
	State   VideoTaskState `json:"state"`
	Failure *RuntimeError  `json:"failure,omitempty"`
}

type VideoGenerateResponse struct {
	Model        ModelSummary `json:"model"`
	Data         []byte       `json:"-"`
	MediaType    string       `json:"media_type"`
	Usage        Usage        `json:"usage"`
	InvocationID string       `json:"invocation_id"`
}

type VideoRuntime interface {
	Submit(context.Context, VideoGenerateRequest) (VideoTaskHandle, error)
	Poll(context.Context, VideoTaskHandle) (VideoTaskStatus, error)
	Fetch(context.Context, VideoTaskHandle) (*VideoGenerateResponse, error)
}

type VideoTaskAborter interface {
	Abort(context.Context, VideoTaskHandle, error) error
}

const VideoGenerationTaskType = "ai.video_generation"

const DefaultVideoTaskTimeout = 15 * time.Minute

// RunVideoTask owns polling cadence; provider adapters only perform one query.
// The caller supplies the tenant setting as timeout and stores the returned bytes
// through CreateGeneratedVideo before exposing an attachment reference.
func RunVideoTask(ctx context.Context, runtime VideoRuntime, req VideoGenerateRequest, timeout, interval time.Duration) (response *VideoGenerateResponse, runErr error) {
	if runtime == nil || timeout < time.Minute || timeout > time.Hour || interval <= 0 {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: "invalid video task timeout or poll interval"}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Keep execution controls out of the adapter request.
	observe := req.Observe
	req.Observe = nil
	intent := VideoTaskEvent{Stage: StageSubmitting}
	if req.Target != nil {
		intent.DeploymentID = req.Target.deployment
	}
	if err := observe.Record(runCtx, intent); err != nil {
		return nil, err
	}
	handle, err := runtime.Submit(runCtx, req)
	if err != nil {
		return nil, err
	}
	defer func() {
		if runErr == nil {
			return
		}
		if aborter, ok := runtime.(VideoTaskAborter); ok {
			finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer finishCancel()
			_ = aborter.Abort(finishCtx, handle, runErr)
		}
	}()
	if err := observe.Record(runCtx, VideoTaskEvent{Stage: StageSubmitted, ProviderTaskID: handle.TaskID, InvocationID: handle.InvocationID}); err != nil {
		return nil, err
	}
	var last VideoStage
	for {
		status, err := runtime.Poll(runCtx, handle)
		// The invocation service may return a terminal provider status AND
		// an error. Preserve the explicit outcome before handling the error.
		stage := videoPollStage(status)
		if stage != "" && stage != last && !(last == StageGenerating && stage == StageQueued) &&
			(err == nil || stage == StageFailed || stage == StageExpired || stage == StageCancelled) {
			if recordErr := observe.Record(runCtx, VideoTaskEvent{Stage: stage}); recordErr != nil {
				return nil, recordErr
			}
			last = stage
		}
		if err != nil {
			return nil, err
		}
		switch status.State {
		case VideoSucceeded:
			return runtime.Fetch(runCtx, handle)
		case VideoQueued, VideoRunning:
		case VideoFailed, VideoExpired, VideoCancelled:
			if status.Failure != nil {
				return nil, status.Failure
			}
			if status.State == VideoCancelled {
				return nil, &RuntimeError{Category: ErrorCancelled, Stage: "poll", Message: "视频任务已取消，请重新提交。"}
			}
			if status.State == VideoExpired {
				return nil, &RuntimeError{Category: ErrorTimeout, Stage: "poll", Message: "视频任务已过期，请重新提交。"}
			}
			return nil, &RuntimeError{Category: ErrorProviderUnavailable, Stage: "poll", Message: "video task failed"}
		default:
			return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "poll", Message: "unexpected video task state"}
		}
		timer := time.NewTimer(interval)
		select {
		case <-runCtx.Done():
			timer.Stop()
			return nil, classifyTransportError(runCtx, runCtx.Err())
		case <-timer.C:
		}
	}
}

type VideoAdapterRequest struct {
	Request VideoGenerateRequest
	Model   *aimodel.ResolvedModel
}

type VideoAdapter interface {
	Submit(context.Context, VideoAdapterRequest) (string, error)
	Poll(context.Context, string, *aimodel.ResolvedModel) (VideoTaskStatus, error)
	Fetch(context.Context, string, *aimodel.ResolvedModel) (*VideoGenerateResponse, error)
}

type VideoAdapterRegistry struct {
	mu    sync.RWMutex
	items map[string]VideoAdapter
}

func NewVideoAdapterRegistry() *VideoAdapterRegistry {
	return &VideoAdapterRegistry{items: map[string]VideoAdapter{}}
}

func (r *VideoAdapterRegistry) Register(protocol string, adapter VideoAdapter) error {
	if strings.TrimSpace(protocol) == "" || adapter == nil {
		return fmt.Errorf("protocol and adapter are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.items[protocol]; exists {
		return fmt.Errorf("video adapter already registered: %s", protocol)
	}
	r.items[protocol] = adapter
	return nil
}

func (r *VideoAdapterRegistry) Get(protocol string) (VideoAdapter, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	adapter, ok := r.items[protocol]
	return adapter, ok
}
