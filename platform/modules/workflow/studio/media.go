package studio

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

type versionMediaPolicy struct{}
type mediaVersionKey struct{}

func (versionMediaPolicy) ResourceType() string { return "workflow.version" }
func (versionMediaPolicy) RetentionOnly() bool  { return true }
func (versionMediaPolicy) CanAccess(ctx context.Context, tenantID, userID, id, field string) error {
	op := attachment.ResourceLinkOperationFromContext(ctx)
	if (op != attachment.ResourceLinkBind && op != attachment.ResourceLinkUnbind) || id == "" || ctx.Value(mediaVersionKey{}) != id || field != "references" || tenantID == "" || userID == "" {
		return errors.New("工作流版本引用只能随版本变更")
	}
	return nil
}

// Both repositories and the resource linker use the very same transaction.
func (s *Service) versionTransaction(ctx context.Context, fn func(tenant.TenantDatabase, *gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scoped, err := tenant.TenantDB(ctx, tx)
		if err != nil {
			return err
		}
		return fn(scoped, tx)
	})
}

func (s *Service) syncMedia(ctx context.Context, tx *gorm.DB, version string, before, after workflow.Graph) error {
	old, err := before.FixedMedia()
	if err != nil {
		return err
	}
	refs, err := after.FixedMedia()
	if err != nil {
		return err
	}
	if len(old) == 0 && len(refs) == 0 {
		return nil
	}
	linker := s.app.AttachmentResourceLinker
	if linker == nil || s.app.WorkflowAttachments == nil {
		return errors.New("附件服务不可用")
	}
	prior, next := map[string]bool{}, map[string]bool{}
	for _, ref := range old {
		prior[ref.AttachmentID] = true
	}
	if err := s.checkFixedMedia(ctx, refs); err != nil {
		return err
	}
	for _, ref := range refs {
		next[ref.AttachmentID] = true
	}
	ctx = context.WithValue(ctx, mediaVersionKey{}, version)
	req := attachment.ResourceLinkRequest{ResourceType: versionMediaPolicy{}.ResourceType(), ResourceID: version, Field: "references"}
	for _, id := range slices.Sorted(maps.Keys(next)) {
		if prior[id] {
			continue
		}
		req.AttachmentID = id
		if _, err := linker.BindResource(ctx, tx, req); err != nil {
			return err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(prior)) {
		if next[id] {
			continue
		}
		req.AttachmentID = id
		if err := linker.UnbindResource(ctx, tx, req); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) checkFixedMedia(ctx context.Context, refs []workflow.MediaRef) error {
	if len(refs) > 0 && (s.app.WorkflowAttachments == nil || s.app.AttachmentResourceLinker == nil) {
		return errors.New("附件服务不可用")
	}
	for i, ref := range refs {
		var actual workflow.MediaRef
		var err error
		if ref.MediaType == "file" && s.app.WorkflowInputAttachments != nil {
			var info workflow.MediaInfo
			info, err = s.app.WorkflowInputAttachments(ctx, ref.AttachmentID)
			actual = info.MediaRef
		} else {
			actual, err = s.app.WorkflowAttachments(ctx, ref.AttachmentID)
		}
		if err != nil || actual.AttachmentID != ref.AttachmentID || actual.MediaType != ref.MediaType || actual.Revision != ref.Revision || ref.MIME != "" && ref.MIME != actual.MIME {
			message := fmt.Sprintf("references[%d]：素材无权访问、已删除或版本不符，请重新选择", i)
			return errs.ValidationKey("workflow.invalid_graph", message, errs.FieldError{Field: "graph_json", Message: message})
		}
	}
	return nil
}
