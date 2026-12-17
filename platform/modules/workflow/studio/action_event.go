package studio

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/dblock"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const actionCompleted = "action.completed"

func (s *Service) registerActionEvents() error {
	rt := s.app.Outbox
	if err := rt.RegisterDefinition(outbox.Definition{EventType: actionCompleted, SchemaVersion: 1, Description: "租户动作完成摘要与资源引用"}); err != nil {
		return err
	}
	if err := rt.RegisterHandler(outbox.HandlerFunc{HandlerName: "workflow.match_action_event", Types: []string{actionCompleted}, Fn: s.matchEvent}); err != nil {
		return err
	}
	if rt.Enabled && s.app.Jobs.Enabled {
		s.app.Actions.SetCompletionHandler(func(ctx context.Context, actionID string, summary action.Completion) error {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				_, err := rt.Writer.Append(ctx, tx, outbox.AppendInput{EventType: actionCompleted, AggregateType: "action", AggregateID: actionID, Payload: summary})
				return err
			})
		})
	}
	return nil
}

func (s *Service) matchEvent(ctx context.Context, e outbox.Envelope) error {
	ac := auth.MustFromContext(ctx)
	if e.EventType != actionCompleted || e.ID == "" || !ac.Authenticated || e.TenantID == "" || ac.TenantID != e.TenantID || ac.Realm != auth.RealmTenant || e.Realm != ac.Realm {
		return fmt.Errorf("动作事件租户或来源无效")
	}
	depth := 1
	if e.Metadata["workflow_run_id"] != "" {
		// Resolve trusted workflow provenance within this tenant. Draft runs
		// never fan out, even when a binding permits nested workflows.
		run, err := s.getRun(ctx, e.Metadata["workflow_run_id"])
		if err != nil {
			return err
		}
		if isDebugSource(run.TriggerSource) {
			return nil
		}
		parent, err := strconv.Atoi(e.Metadata["workflow_depth"])
		if err != nil || parent < 1 || parent > MaxTriggerDepth {
			return fmt.Errorf("动作事件的工作流深度无效")
		}
		depth = parent + 1
	}
	var bindings []WorkflowTrigger
	err := s.db.WithContext(ctx).Select("id", "workflow_id").Where("kind = ? AND action_id = ? AND enabled AND updated_at <= ?", actionEvent, e.AggregateID, e.OccurredAt).Order("id").Find(&bindings).Error
	if err != nil {
		return err
	}
	var failures []error
	for _, t := range bindings {
		if err := s.startForBinding(ctx, e, t, depth); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Service) startForBinding(ctx context.Context, e outbox.Envelope, binding WorkflowTrigger, depth int) (err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("工作流事件处理异常")
		}
	}()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// All binding and publish mutations update the parent first. Recheck
		// after locking so a concurrent disable/delete cannot admit a new run.
		if err := dblock.LockRowsForUpdate(tx, "workflows", e.TenantID, []string{binding.WorkflowID}); err != nil {
			return err
		}
		var t WorkflowTrigger
		err := tx.Where("id = ? AND kind = ? AND action_id = ? AND enabled AND updated_at <= ?", binding.ID, actionEvent, e.AggregateID, e.OccurredAt).First(&t).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if depth > 1 && !t.Config.AllowWorkflow {
			return nil
		}
		var w Workflow
		err = tx.First(&w, "id = ?", t.WorkflowID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !w.Enabled || w.PublishedVersionID == nil {
			return nil
		}
		input, match, mapErr := t.Config.EventInput(e.Payload)
		if mapErr != nil || !match {
			return mapErr
		}

		now := time.Now().UTC()
		r := WorkflowRun{
			ID: uuid.NewString(), WorkflowID: w.ID, VersionID: *w.PublishedVersionID,
			TriggeredBy: w.OwnerID, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience,
			TriggerSource: actionEvent, SourceEventID: &e.ID, TriggerID: &t.ID, Depth: depth,
			RunSnapshot: RunSnapshot{InputJSON: input, Status: Queued, StartedAt: now},
		}
		owner, err := s.eventOwner(ctx, &r)
		if err != nil && !errors.Is(err, auth.ErrAuthorizationInvalid) && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		source, ok := s.app.Actions.Get(t.ActionID)
		start, _ := s.app.Actions.Get("workflow.run")
		switch {
		case depth > MaxTriggerDepth:
			r.Error = "工作流触发深度超过上限，已停止触发"
		case err != nil || !ok || !source.Meta.EmitsCompletion() || !action.AllowsActor(eventSourceAccount(owner), source.Meta, source.ID) || !action.AllowsActor(owner, start.Meta, start.ID):
			r.Error = "工作流创建者身份或动作授权已失效"
		}
		if r.Error == "" {
			var version WorkflowVersion
			if err := tx.Select("graph_json").First(&version, "id = ? AND workflow_id = ?", r.VersionID, w.ID).Error; err != nil {
				return err
			}
			r.InputJSON, err = s.prepareRunInput(ctx, owner, version.GraphJSON, input)
			if err != nil {
				return err
			}
			if err := s.validateSandbox(owner, version.GraphJSON.Sandbox); err != nil {
				r.Error = "工作流脚本执行授权已失效"
			}
			if version.GraphJSON.Sandbox != nil {
				r.OwnerAuthVersion = owner.AuthVersion
			}
		}
		if r.Error != "" {
			r.Status = Failed
			r.FinishedAt = &now
		}
		insert := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "source_event_id"}, {Name: "trigger_id"}}, DoNothing: true}).Create(&r)
		if insert.Error != nil || insert.RowsAffected == 0 {
			return insert.Error
		}
		if r.Status == Failed {
			return s.event(ctx, tx, runChanged, r.ID, Failed)
		}
		return s.event(auth.WithContext(ctx, owner), tx, runRequested, r.ID, Queued)
	})
}

// Source eligibility checks the owner's permission to perform the originating
// action in the console. Dispatch itself retains the workflow identity.
func eventSourceAccount(owner *auth.Context) *auth.Context {
	account := *owner
	account.Client = "web"
	return &account
}

func (s *Service) eventOwner(ctx context.Context, r *WorkflowRun) (*auth.Context, error) {
	snap, err := s.currentOwner(ctx, r.TriggeredBy)
	if err != nil {
		return nil, err
	}
	principal := snap.Principal
	r.AuthVersion = snap.AuthVersion
	return &auth.Context{
		Authenticated: true, Realm: auth.RealmTenant, TenantID: snap.TenantID,
		Principal: principal, PrincipalID: r.TriggeredBy, AuthVersion: r.AuthVersion,
		Permissions: snap.Permissions, Roles: snap.Roles, ClientSurface: r.ClientSurface, Audience: r.Audience,
		RequestID: auth.MustFromContext(ctx).RequestID, Client: "workflow",
	}, nil
}
