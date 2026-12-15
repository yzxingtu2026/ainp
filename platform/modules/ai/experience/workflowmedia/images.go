package workflowmedia

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/imagegeneration"
)

func (s *Service) generateImages(ctx context.Context, req workflow.MediaRequest, target *aimodelruntime.GenerationTarget) (workflow.MediaOutput, error) {
	ac := auth.MustFromContext(ctx)
	args := req.Arguments
	request := aimodelruntime.ImageGenerateRequest{
		Target: target, AllowFewer: true, ModelAlias: args.ModelAlias, Prompt: args.Prompt,
		Size: args.Size, AspectRatio: args.AspectRatio, N: 1, OutputFormat: args.OutputFormat,
		Background: args.Background, Watermark: args.Watermark,
		TimeoutMS: imagegeneration.ImageTimeoutMS(ctx, s.Settings, ac.TenantID),
	}
	if args.N != nil {
		request.N = *args.N
	}
	var out workflow.MediaOutput
	if req.ReturnedCount < 0 || req.ReturnedCount > request.N {
		return out, errors.New("图片结果清单无效，请核对任务状态")
	}
	expected := request.N
	if req.ReturnedCount > 0 {
		expected = req.ReturnedCount
	}
	// A resumed node can only recover originals. A missing checkpoint never
	// turns a prefix of saved images into a shorter successful response.
	existing, err := s.existingImages(ctx, ac.WorkflowNodeRunID, expected)
	if err != nil {
		return out, err
	}
	if len(existing) > 0 || req.Resume || req.ReturnedCount > 0 {
		if len(existing) == 0 {
			return out, errors.New("上次图片生成结果未知，已停止自动调用，请核对任务状态")
		}
		out, err := imageBatch(existing, request.N, expected, nil)
		if err != nil && req.ReturnedCount == 0 {
			out.ReturnedCount = 0 // No stored fact distinguishes a short batch from interrupted storage.
		}
		return out, err
	}
	if s.Image == nil || s.SaveImage == nil {
		return out, errors.New("图片生成服务不可用")
	}
	for i, ref := range args.References {
		if s.Assets == nil {
			return out, errors.New("references：图片服务不可用")
		}
		asset, err := s.Assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: ref.AttachmentID, Purpose: "image_reference"})
		if asset != nil {
			defer clear(asset.Data)
		}
		if err != nil || asset == nil || asset.AttachmentID != ref.AttachmentID || asset.Revision != ref.Revision ||
			ref.MIME != "" && ref.MIME != asset.MIME || fmt.Sprintf("%x", sha256.Sum256(asset.Data)) != ref.Revision {
			return out, fmt.Errorf("references[%d]：图片不可用或版本已变更", i)
		}
		request.References = append(request.References, aimodelruntime.ImageReference{Data: asset.Data, MediaType: asset.MIME})
	}
	if err := request.Validate(ctx); err != nil {
		return out, errors.New("图片参数或 references 图片格式、大小无效")
	}
	response, err := s.Image.Generate(ctx, request)
	if response != nil {
		for _, img := range response.Images {
			defer clear(img.Data)
		}
	}
	if ctx.Err() != nil {
		return out, errors.New("图片生成已超时或取消")
	}
	if err != nil {
		return out, imageFailure(err)
	}
	return s.saveImages(ctx, ac.WorkflowNodeRunID, request, req.RecordCount, response)
}

func imageFailure(err error) error {
	var re *aimodelruntime.RuntimeError
	if errors.As(err, &re) {
		switch re.Stage {
		case "resolve":
			return errors.New("model_alias：模型或授权已变更，请刷新后重新选择")
		case "empty_response":
			return errors.New("供应商未返回图片")
		case "response":
			return errors.New("供应商图片响应无效")
		case "request":
			return errors.New("图片参数不符合模型要求")
		}
	}
	return errors.New("图片生成失败，请核对模型及任务状态")
}

func (s *Service) saveImages(ctx context.Context, nodeID string, request aimodelruntime.ImageGenerateRequest, recordCount func(int) error, response *aimodelruntime.ImageGenerateResponse) (workflow.MediaOutput, error) {
	var out workflow.MediaOutput
	if response == nil || len(response.Images) == 0 {
		return out, errors.New("供应商未返回图片")
	}
	returned := len(response.Images)
	if err := request.CheckImageCount(returned); err != nil {
		return out, errors.New("供应商返回图片超出请求数量")
	}
	if recordCount != nil && recordCount(returned) != nil {
		return out, errors.New("无法记录供应商返回数量，请核对任务状态")
	}
	var items []workflow.GeneratedAttachment
	var failed []int
	for index, image := range response.Images {
		id := imagegeneration.AttachmentID(nodeID, index)
		saved, err := imagegeneration.StoreImage(ctx, s.SaveImage, id, image)
		if err != nil || saved.ID != id || saved.Revision == "" {
			failed = append(failed, index+1)
			continue
		}
		item := generatedImage(saved)
		if s.LookupMedia != nil {
			ref, err := s.LookupMedia(ctx, id)
			if err != nil || ref != item.MediaRef {
				failed = append(failed, index+1)
				continue
			}
		}
		items = append(items, item)
	}
	return imageBatch(items, request.N, returned, failed)
}

func generatedImage(img imagegeneration.SavedImage) workflow.GeneratedAttachment {
	return workflow.GeneratedAttachment{
		MediaRef: workflow.MediaRef{AttachmentID: img.ID, Revision: img.Revision, MediaType: "image", MIME: img.MIME},
		Width:    img.Width, Height: img.Height, FileSize: img.Size,
	}
}

func imageBatch(items []workflow.GeneratedAttachment, requested, returned int, failed []int) (workflow.MediaOutput, error) {
	out, err := workflow.ImageOutput(items)
	out.RequestedCount, out.ReturnedCount = requested, returned
	if len(failed) > 0 {
		return out, fmt.Errorf("第 %v 张图片校验或保存失败，返回 %d 张，已保存 %d 张，未重新生成", failed, returned, len(items))
	}
	if len(items) != returned {
		return out, fmt.Errorf("仅找到 %d/%d 张已保存图片，结果不完整，未重新生成", len(items), returned)
	}
	return out, err
}

func (s *Service) existingImages(ctx context.Context, nodeID string, expected int) ([]workflow.GeneratedAttachment, error) {
	if s.Assets == nil {
		return nil, nil
	}
	var items []workflow.GeneratedAttachment
	for i := 0; i < expected; i++ {
		id := imagegeneration.AttachmentID(nodeID, i)
		asset, err := s.Assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: id, Purpose: "image_reference"})
		if appErr, ok := errs.AsAppError(err); ok && appErr.Code == errs.CodeNotFound {
			continue
		}
		if err != nil || asset == nil || asset.AttachmentID != id || asset.Revision == "" {
			return nil, errors.New("无法确认已有图片状态，未重新生成")
		}
		validRevision := fmt.Sprintf("%x", sha256.Sum256(asset.Data)) == asset.Revision
		item, err := imagegeneration.MeasureImage(aimodelruntime.GeneratedImage{Data: asset.Data, MediaType: asset.MIME})
		clear(asset.Data)
		if err != nil || !validRevision {
			return nil, errors.New("已有图片格式或版本无效，未重新生成")
		}
		item.ID, item.Revision = id, asset.Revision
		items = append(items, generatedImage(item))
	}
	return items, nil
}
