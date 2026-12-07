package aimodelruntime

import (
	"context"
)

// FakeImageAdapter returns caller-supplied bytes without contacting a provider.
type FakeImageAdapter struct {
	Images []GeneratedImage
	Usage  Usage
	Fail   error
	Calls  []ImageAdapterRequest
}

func (a *FakeImageAdapter) Generate(ctx context.Context, in ImageAdapterRequest) (*ImageGenerateResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyTransportError(ctx, err)
	}
	a.Calls = append(a.Calls, in)
	if a.Fail != nil {
		return nil, a.Fail
	}
	if len(a.Images) == 0 {
		return nil, &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: "fake image response is empty"}
	}
	out := &ImageGenerateResponse{Model: imageModelSummary(in.Request.ModelAlias, in.Model), Usage: a.Usage}
	for _, item := range a.Images {
		out.Images = append(out.Images, GeneratedImage{Data: append([]byte(nil), item.Data...), MediaType: item.MediaType})
	}
	return out, nil
}
