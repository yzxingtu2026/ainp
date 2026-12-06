package tests

import (
	"context"
	"errors"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
)

type stubImageAssets struct{ revision string }

func (s stubImageAssets) Resolve(_ context.Context, r aimodelruntime.AssetResolveRequest) (*aimodelruntime.ResolvedImage, error) {
	return &aimodelruntime.ResolvedImage{AttachmentID: r.AttachmentID, Revision: s.revision, MIME: "image/png", Size: 3, Data: []byte{1, 2, 3}}, nil
}

// ADK turns drive the Eino adapter directly and must resolve native image
// parts before projection; unresolved images fail with "model image must be
// resolved" inside the adapter.
func TestResolveRequestImagesPreparesAndReleasesNativeImages(t *testing.T) {
	service := modelruntime.NewInvocationService(nil, nil, nil)
	service.SetAssetResolver(stubImageAssets{revision: "rev"})
	req := aimodelruntime.GenerateRequest{Messages: []aimodelruntime.Message{{
		Role:    aimodelruntime.RoleUser,
		Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputImage, ImageAttachmentID: "att", AttachmentRevision: "rev"}},
	}}}
	release, err := service.ResolveRequestImages(context.Background(), &req)
	if err != nil {
		t.Fatal(err)
	}
	part := req.Messages[0].Content[0]
	if part.ResolvedImage == nil || len(part.ResolvedImage.Data) != 3 {
		t.Fatalf("image must be resolved for the adapter, got %#v", part.ResolvedImage)
	}
	release()
	for _, b := range part.ResolvedImage.Data {
		if b != 0 {
			t.Fatal("release must clear resolved image bytes")
		}
	}
}

func TestResolveRequestImagesRejectsRevisionMismatch(t *testing.T) {
	service := modelruntime.NewInvocationService(nil, nil, nil)
	service.SetAssetResolver(stubImageAssets{revision: "other"})
	req := aimodelruntime.GenerateRequest{Messages: []aimodelruntime.Message{{
		Role:    aimodelruntime.RoleUser,
		Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputImage, ImageAttachmentID: "att", AttachmentRevision: "rev"}},
	}}}
	_, err := service.ResolveRequestImages(context.Background(), &req)
	var runtimeErr *aimodelruntime.RuntimeError
	if !errors.As(err, &runtimeErr) || runtimeErr.Category != aimodelruntime.ErrorInvalidRequest {
		t.Fatalf("revision mismatch must be a classified invalid request, got %v", err)
	}
}
