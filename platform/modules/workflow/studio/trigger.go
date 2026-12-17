package studio

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

const actionEvent = "action_event"

type WorkflowTrigger struct {
	ID         string                     `gorm:"primaryKey" json:"id" title:"触发器标识"`
	TenantID   string                     `gorm:"not null" json:"-"`
	WorkflowID string                     `json:"workflow_id" title:"工作流标识"`
	Kind       string                     `json:"kind" title:"来源类型"`
	ActionID   string                     `json:"action_id" title:"来源动作"`
	Config     workflow.ActionEventConfig `gorm:"serializer:json;type:jsonb" json:"config" title:"事件配置"`
	Enabled    bool                       `json:"enabled" title:"启用"`
	CreatedAt  time.Time                  `json:"created_at" title:"创建时间"`
	UpdatedAt  time.Time                  `json:"updated_at" title:"更新时间"`
}

func (WorkflowTrigger) TableName() string { return "workflow_triggers" }

type TriggerCreateRequest struct {
	RevisionRequest
	Kind    string                     `json:"kind" validate:"required,oneof=action_event" title:"来源类型"`
	Config  workflow.ActionEventConfig `json:"config" validate:"required" title:"事件配置"`
	Enabled bool                       `json:"enabled" validate:"omitempty" title:"启用"`
}
type TriggerReadRequest struct {
	CodeRequest
	TriggerID string `json:"trigger_id" validate:"required,uuid" title:"触发器标识"`
}
type TriggerChangeRequest struct {
	RevisionRequest
	TriggerID string `json:"trigger_id" validate:"required,uuid" title:"触发器标识"`
}
type TriggerUpdateRequest struct {
	TriggerChangeRequest
	Config workflow.ActionEventConfig `json:"config" validate:"required" title:"事件配置"`
}
type TriggerEnableRequest struct {
	TriggerChangeRequest
	Enabled *bool `json:"enabled" validate:"required" title:"启用"`
}
type TriggerResult struct {
	RevisionResult
	TriggerID string `json:"trigger_id" title:"触发器标识"`
}

func (s *Service) validateBinding(ctx context.Context, cfg workflow.ActionEventConfig) error {
	a, ok := s.app.Actions.Get(cfg.ActionID)
	if !ok || !a.Meta.EmitsCompletion() || !action.AllowsActor(auth.MustFromContext(ctx), a.Meta, a.ID) {
		return errs.ValidationKey("workflow.invalid_trigger", "请选择当前账号可执行的写入或删除动作")
	}
	validPath := func(path string) bool {
		if len(path) > 512 {
			return false
		}
		if path == "$input" {
			return true
		}
		rest, ok := strings.CutPrefix(path, "$input/")
		if !ok {
			return false
		}
		for _, segment := range strings.Split(rest, "/") {
			if segment == "" {
				return false
			}
		}
		return true
	}
	for path, value := range cfg.Filters {
		if !validPath(path) || len(value) > 1024 {
			return errs.ValidationKey("workflow.invalid_trigger", "事件条件的路径或比较值无效")
		}
	}
	for name, path := range cfg.Mapping {
		if name == "" || len(name) > 128 || !validPath(path) {
			return errs.ValidationKey("workflow.invalid_trigger", "事件输入映射无效")
		}
	}
	return nil
}

// syncPublishedTrigger runs under change's parent lock in the publish transaction.
// The published canvas replaces all legacy action-event bindings with one binding.
func (s *Service) syncPublishedTrigger(ctx context.Context, tx tenant.TenantDatabase, w Workflow, g workflow.Graph) error {
	repo, err := tenant.NewTenantRepository[WorkflowTrigger](tx)
	if err != nil {
		return err
	}
	repo = repo.Where("workflow_id = ? AND kind = ?", w.ID, actionEvent)
	for _, node := range g.Nodes {
		if node.Type != "trigger.action_event" {
			continue
		}
		cfg, err := s.publishedTriggerConfig(ctx, w, node)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		binding, err := repo.Order("created_at ASC, id ASC").First("kind = ?", actionEvent)
		if tenant.IsNotFound(err) {
			return repo.Create(&WorkflowTrigger{ID: uuid.NewString(), WorkflowID: w.ID, Kind: actionEvent, ActionID: cfg.ActionID, Config: cfg, Enabled: true})
		}
		if err != nil {
			return err
		}
		// Keep a stable ID for delivery provenance, but refresh the activation
		// time even when config is unchanged: earlier events must not replay.
		if err := repo.Where("id = ?", binding.ID).Updates(map[string]any{"action_id": cfg.ActionID, "config": json.RawMessage(raw), "enabled": true, "updated_at": time.Now().UTC()}).Error; err != nil {
			return err
		}
		return repo.DeleteWhere("id <> ?", binding.ID).Error
	}
	return repo.DeleteWhere("kind = ?", actionEvent).Error
}

// Serialize binding changes with publication, disable and deletion on the parent.
func (s *Service) changeTrigger(ctx context.Context, req RevisionRequest, id string, change func(*tenant.Repository[WorkflowTrigger], Workflow) error) (any, error) {
	v, err := s.change(ctx, req, map[string]any{}, func(tx tenant.TenantDatabase, w Workflow, _ *gorm.DB) error {
		if w.OwnerID != auth.MustFromContext(ctx).PrincipalID {
			return errs.New(errs.CodeForbidden, "仅工作流创建者可配置事件触发器")
		}
		repo, err := tenant.NewTenantRepository[WorkflowTrigger](tx)
		if err != nil {
			return err
		}
		return change(repo.Where("workflow_id = ?", w.ID), w)
	})
	if err != nil {
		return nil, err
	}
	auth.MustFromContext(ctx).SetAuditResource("workflow_trigger", id)
	return TriggerResult{v.(RevisionResult), id}, nil
}

// TriggerCreate is a compatibility API. Users configure canvas nodes and publish;
// the next publication overwrites manual binding changes (including extra rows).
func (s *Service) TriggerCreate(ctx context.Context, req TriggerCreateRequest) (any, error) {
	if err := s.validateBinding(ctx, req.Config); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	return s.changeTrigger(ctx, req.RevisionRequest, id, func(repo *tenant.Repository[WorkflowTrigger], w Workflow) error {
		return repo.Create(&WorkflowTrigger{ID: id, WorkflowID: w.ID, Kind: req.Kind, Config: req.Config, ActionID: req.Config.ActionID, Enabled: req.Enabled})
	})
}

func changedBinding(res tenant.Result) error {
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errs.New(errs.CodeNotFound, "触发器不存在")
	}
	return nil
}

// TriggerUpdate is a compatibility API; publication replaces its configuration.
func (s *Service) TriggerUpdate(ctx context.Context, req TriggerUpdateRequest) (any, error) {
	if err := s.validateBinding(ctx, req.Config); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req.Config)
	if err != nil {
		return nil, err
	}
	return s.changeTrigger(ctx, req.RevisionRequest, req.TriggerID, func(repo *tenant.Repository[WorkflowTrigger], _ Workflow) error {
		return changedBinding(repo.Where("id = ?", req.TriggerID).Updates(map[string]any{"config": json.RawMessage(raw), "action_id": req.Config.ActionID}))
	})
}

// TriggerEnable is a compatibility API; publication enables the canvas binding.
func (s *Service) TriggerEnable(ctx context.Context, req TriggerEnableRequest) (any, error) {
	return s.changeTrigger(ctx, req.RevisionRequest, req.TriggerID, func(repo *tenant.Repository[WorkflowTrigger], _ Workflow) error {
		if *req.Enabled {
			t, err := repo.GetByID(req.TriggerID)
			if err != nil {
				return err
			}
			if err := s.validateBinding(ctx, t.Config); err != nil {
				return err
			}
		}
		return changedBinding(repo.Where("id = ?", req.TriggerID).Updates(map[string]any{"enabled": *req.Enabled}))
	})
}

// TriggerDelete is a compatibility API; publication restores the canvas binding.
func (s *Service) TriggerDelete(ctx context.Context, req TriggerChangeRequest) (any, error) {
	return s.changeTrigger(ctx, req.RevisionRequest, req.TriggerID, func(repo *tenant.Repository[WorkflowTrigger], _ Workflow) error {
		return changedBinding(repo.DeleteWhere("id = ?", req.TriggerID))
	})
}

func (s *Service) bindings(ctx context.Context, code string) (*tenant.Repository[WorkflowTrigger], error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	w, err := workflowByCode(db, code)
	if err != nil {
		return nil, err
	}
	repo, err := tenant.NewTenantRepository[WorkflowTrigger](db)
	if err != nil {
		return nil, err
	}
	return repo.Where("workflow_id = ?", w.ID), nil
}
func (s *Service) TriggerList(ctx context.Context, req VersionListRequest) (any, error) {
	repo, err := s.bindings(ctx, req.Code)
	if err != nil {
		return nil, err
	}
	return page(repo, req.Request, workflowTriggerSort, "created_at ASC", "id")
}
func (s *Service) TriggerGet(ctx context.Context, req TriggerReadRequest) (any, error) {
	repo, err := s.bindings(ctx, req.Code)
	if err != nil {
		return nil, err
	}
	row, err := repo.GetByID(req.TriggerID)
	return row, translateDB(err)
}

func (s *Service) publishedTriggerConfig(ctx context.Context, w Workflow, node workflow.Node) (workflow.ActionEventConfig, error) {
	var cfg workflow.ActionEventConfig
	invalid := func(message string) error {
		return errs.ValidationKey("workflow.invalid_trigger", message, errs.FieldError{Field: "graph_json", Message: message})
	}
	raw, err := json.Marshal(node.Config)
	if err != nil {
		return cfg, invalid("事件触发器配置无效")
	}

	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, invalid("事件触发器配置无效")
	}
	if err := s.validateBinding(ctx, cfg); err != nil {
		return cfg, invalid("事件触发器配置不可用")
	}
	owner, err := s.eventOwner(ctx, &WorkflowRun{TriggeredBy: w.OwnerID, ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience})
	if err != nil {
		return cfg, invalid("无法校验工作流创建者的当前授权，请确认账号可用后重试")
	}
	if err := s.validateBinding(auth.WithContext(ctx, eventSourceAccount(owner)), cfg); err != nil {
		return cfg, invalid("工作流创建者的事件触发器配置无效：" + err.Error())
	}
	return cfg, nil
}
