package aimodelruntime

import (
	"context"
	"sync"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

// FakeVideoAdapter models the three provider calls without network access.
type FakeVideoAdapter struct {
	mu          sync.Mutex
	TaskID      string
	Statuses    []VideoTaskStatus
	Response    *VideoGenerateResponse
	SubmitFail  error
	PollFail    error
	FetchFail   error
	Submissions []VideoAdapterRequest
	PollCalls   int
	FetchCalls  int
}

func (a *FakeVideoAdapter) Submit(ctx context.Context, in VideoAdapterRequest) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", classifyTransportError(ctx, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Submissions = append(a.Submissions, in)
	if a.SubmitFail != nil {
		return "", a.SubmitFail
	}
	if a.TaskID == "" {
		return "fake-video-task", nil
	}
	return a.TaskID, nil
}

func (a *FakeVideoAdapter) Poll(ctx context.Context, _ string, _ *aimodel.ResolvedModel) (VideoTaskStatus, error) {
	if err := ctx.Err(); err != nil {
		return VideoTaskStatus{}, classifyTransportError(ctx, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.PollCalls++
	if a.PollFail != nil {
		return VideoTaskStatus{}, a.PollFail
	}
	if len(a.Statuses) == 0 {
		return VideoTaskStatus{State: VideoSucceeded}, nil
	}
	index := a.PollCalls - 1
	if index >= len(a.Statuses) {
		index = len(a.Statuses) - 1
	}
	status := a.Statuses[index]
	if status.Failure == nil {
		switch status.State {
		case VideoFailed:
			status.Failure = &RuntimeError{Category: ErrorProviderUnavailable, Stage: "poll", Message: "video task failed"}
		case VideoExpired:
			status.Failure = &RuntimeError{Category: ErrorTimeout, Stage: "poll", Message: "video task expired"}
		case VideoCancelled:
			status.Failure = &RuntimeError{Category: ErrorCancelled, Stage: "poll", Message: "video task cancelled"}
		}
	}
	return status, nil
}

func (a *FakeVideoAdapter) Fetch(ctx context.Context, _ string, _ *aimodel.ResolvedModel) (*VideoGenerateResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyTransportError(ctx, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.FetchCalls++
	if a.FetchFail != nil {
		return nil, a.FetchFail
	}
	if a.Response == nil {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "fetch", Message: "fake video response is empty"}
	}
	out := *a.Response
	out.Data = append([]byte(nil), a.Response.Data...)
	return &out, nil
}
