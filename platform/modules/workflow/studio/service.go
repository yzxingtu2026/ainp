package studio

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	app   *app.App
	db    tenant.GuardedDatabase
	nodes *workflow.Registry
}

type CodeRequest struct {
	Code string `json:"code" validate:"required,max=128" title:"工作流编码"`
}

var workflowCode = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func (req CodeRequest) Validate(context.Context) error {
	if !workflowCode.MatchString(req.Code) {
		return errs.ValidationKey("workflow.invalid_code", "工作流编码须为字母、数字、点、横线或下划线，且以字母或数字开头")
	}
	return nil
}

type CreateRequest struct {
	CodeRequest
	Name        string          `json:"name" validate:"required,max=200" title:"名称"`
	Description string          `json:"description" validate:"omitempty,max=4000" title:"说明"`
	Enabled     bool            `json:"enabled" validate:"omitempty" title:"启用"`
	Graph       *workflow.Graph `json:"graph_json,omitempty" validate:"omitempty" title:"画布图"`
}
type RevisionRequest struct {
	expectedID string // Server-side identity captured when an incremental edit reads its base.
	CodeRequest
	Revision int64 `json:"revision" validate:"required,min=1" title:"修订号"`
}
type UpdateRequest struct {
	RevisionRequest
	Name        *string         `json:"name,omitempty" validate:"omitempty,min=1,max=200" title:"名称"`
	Description *string         `json:"description,omitempty" validate:"omitempty,max=4000" title:"说明"`
	Enabled     *bool           `json:"enabled,omitempty" validate:"omitempty" title:"启用"`
	Graph       *workflow.Graph `json:"graph_json,omitempty" validate:"omitempty" title:"画布图"`
}
type VersionListRequest struct {
	CodeRequest
	pagination.Request
}
type NodeRunsRequest struct {
	RunID string `json:"run_id" validate:"required" title:"运行标识"`
	pagination.Request
}
type Detail struct {
	Workflow
	Version WorkflowVersion `json:"version" title:"编辑版本"`
}

func translateDB(err error) error {
	if tenant.IsNotFound(err) {
		return errs.NewKey(errs.CodeNotFound, "workflow.not_found", "工作流或版本不存在")
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return errs.NewKey(errs.CodeConflict, "workflow.duplicate", "工作流编码或版本重复")
	}
	return err
}
func (s *Service) graphJSON(ctx context.Context, g *workflow.Graph) (json.RawMessage, error) {
	if err := g.ValidateLanguage(s.nodes, i18n.FromCtx(ctx)); err != nil {
		return nil, errs.ValidationKey("workflow.invalid_graph", err.Error())
	}
	return json.Marshal(g)
}

func (s *Service) Create(ctx context.Context, req CreateRequest) (any, error) {
	g := req.Graph
	if g == nil {
		g = &workflow.Graph{SchemaVersion: workflow.SchemaVersion, Nodes: []workflow.Node{}, Edges: []workflow.Edge{}}
	}
	if err := g.ValidateLanguage(s.nodes, i18n.FromCtx(ctx)); err != nil {
		return nil, errs.ValidationKey("workflow.invalid_graph", err.Error())
	}
	ac := auth.MustFromContext(ctx)
	w := Workflow{OwnerID: ac.PrincipalID, ID: uuid.NewString(), Code: req.Code, Name: req.Name, Description: req.Description, Enabled: req.Enabled, Revision: 1}
	v := WorkflowVersion{ID: uuid.NewString(), WorkflowID: w.ID, Number: 1, Status: Draft, GraphJSON: *g}
	err := s.versionTransaction(ctx, func(tx tenant.TenantDatabase, links *gorm.DB) error {
		ws, err := tenant.NewTenantRepository[Workflow](tx)
		if err != nil {
			return err
		}
		if err := ws.Create(&w); err != nil {
			return err
		}
		vs, err := tenant.NewTenantRepository[WorkflowVersion](tx)
		if err != nil {
			return err
		}
		if err := vs.Create(&v); err != nil {
			return err
		}
		return s.syncMedia(ctx, links, v.ID, workflow.Graph{}, *g)
	})
	if err == nil {
		ac.AuditResourceID = w.ID
		ac.AuditResourceType = "workflow"
	}
	return Detail{w, v}, translateDB(err)
}

func latest(db tenant.TenantDatabase, id string) (WorkflowVersion, error) {
	versions, err := tenant.NewTenantRepository[WorkflowVersion](db)
	if err != nil {
		return WorkflowVersion{}, err
	}
	return versions.Order("number DESC").First("workflow_id = ?", id)
}

func (s *Service) Get(ctx context.Context, req CodeRequest) (any, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	var detail Detail
	err = db.Transaction(func(tx tenant.TenantDatabase) error {
		ws, err := tenant.NewTenantRepository[Workflow](tx)
		if err != nil {
			return err
		}
		// Hold the parent stable while reading its editable version.
		detail.Workflow, err = ws.Clauses(clause.Locking{Strength: "SHARE"}).First("code = ?", req.Code)
		if err != nil {
			return err
		}
		detail.Version, err = latest(tx, detail.ID)
		if err != nil || detail.PublishedVersionID == nil {
			return err
		}
		if detail.Version.ID == *detail.PublishedVersionID {
			detail.InputSchema, err = detail.Version.GraphJSON.ManualInputSchema()
			return err
		}
		versions, err := tenant.NewTenantRepository[WorkflowVersion](tx)
		if err != nil {
			return err
		}
		published, err := versions.First("id = ? AND workflow_id = ?", *detail.PublishedVersionID, detail.ID)
		if err != nil {
			return err
		}
		detail.InputSchema, err = published.GraphJSON.ManualInputSchema()
		return err
	})
	return detail, translateDB(err)
}

// Updating the parent revision first serializes draft, publish and delete on one workflow.
func (s *Service) change(ctx context.Context, req RevisionRequest, fields map[string]any, apply func(tenant.TenantDatabase, Workflow, *gorm.DB) error) (any, error) {
	var w Workflow
	err := s.versionTransaction(ctx, func(tx tenant.TenantDatabase, links *gorm.DB) error {
		ws, err := tenant.NewTenantRepository[Workflow](tx)
		if err != nil {
			return err
		}
		w, err = ws.First("code = ?", req.Code)
		if err != nil {
			return err
		}
		if w.Revision != req.Revision || req.expectedID != "" && w.ID != req.expectedID {
			return editConflict()
		}
		fields["revision"] = req.Revision + 1
		if err := ws.UpdateRevision(w.ID, uint64(req.Revision), fields); err != nil {
			if tenant.IsNotFound(err) {
				return errs.NewKey(errs.CodeRevisionConflict, "common.revision_conflict", "工作流已被其他请求修改")
			}
			return err
		}
		w.Revision = req.Revision + 1
		return apply(tx, w, links)
	})
	if err != nil {
		return nil, translateDB(err)
	}
	auth.MustFromContext(ctx).SetAuditResource("workflow", w.ID)
	return RevisionResult{Revision: w.Revision}, nil
}
func (s *Service) Update(ctx context.Context, req UpdateRequest) (any, error) {
	fields := map[string]any{}
	if req.Name != nil {
		fields["name"] = *req.Name
	}
	if req.Description != nil {
		fields["description"] = *req.Description
	}
	if req.Enabled != nil {
		fields["enabled"] = *req.Enabled
	}
	var raw json.RawMessage
	if req.Graph != nil {
		var err error
		raw, err = s.graphJSON(ctx, req.Graph)
		if err != nil {
			return nil, err
		}
	} else if len(fields) == 0 {
		return nil, errs.ValidationKey("workflow.no_changes", "请提供需要更新的字段")
	}
	return s.change(ctx, req.RevisionRequest, fields, func(tx tenant.TenantDatabase, w Workflow, links *gorm.DB) error {
		if raw == nil {
			return nil
		}
		v, err := latest(tx, w.ID)
		if err != nil {
			return err
		}
		vs, err := tenant.NewTenantRepository[WorkflowVersion](tx)
		if err != nil {
			return err
		}
		if v.Status == Draft {
			if err := s.syncMedia(ctx, links, v.ID, v.GraphJSON, *req.Graph); err != nil {
				return err
			}
			return vs.Where("id = ? AND status = ?", v.ID, Draft).Updates(map[string]any{"graph_json": raw}).Error
		}
		next := WorkflowVersion{ID: uuid.NewString(), WorkflowID: w.ID, Number: v.Number + 1, Status: Draft, GraphJSON: *req.Graph}
		if err := vs.Create(&next); err != nil {
			return err
		}
		return s.syncMedia(ctx, links, next.ID, workflow.Graph{}, next.GraphJSON)
	})
}
func (s *Service) Publish(ctx context.Context, req RevisionRequest) (any, error) {
	return s.change(ctx, req, map[string]any{}, func(tx tenant.TenantDatabase, w Workflow, links *gorm.DB) error {
		v, err := latest(tx, w.ID)
		if err != nil {
			return err
		}
		if v.Status != Draft {
			return errs.NewKey(errs.CodeConflict, "workflow.no_draft", "没有可发布的草稿")
		}
		if _, err := s.preflight(ctx, tx, w, v.GraphJSON, "publish", true); err != nil {
			return graphValidation(err, v.GraphJSON)
		}
		return s.publishVersion(ctx, tx, links, w, v)
	})
}

// publishVersion receives the draft frozen by publish preflight in this transaction.
func (s *Service) publishVersion(ctx context.Context, tx tenant.TenantDatabase, links *gorm.DB, w Workflow, v WorkflowVersion) error {
	if err := s.syncMedia(ctx, links, v.ID, v.GraphJSON, v.GraphJSON); err != nil {
		return err
	}
	if err := s.syncPublishedTrigger(ctx, tx, w, v.GraphJSON); err != nil {
		return err
	}
	vs, err := tenant.NewTenantRepository[WorkflowVersion](tx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(v.GraphJSON)
	if err != nil {
		return err
	}
	if err := vs.Where("id = ? AND status = ?", v.ID, Draft).Updates(map[string]any{"status": Published, "graph_json": json.RawMessage(raw)}).Error; err != nil {
		return err
	}
	ws, err := tenant.NewTenantRepository[Workflow](tx)
	if err != nil {
		return err
	}
	return ws.Where("id = ?", w.ID).Updates(map[string]any{"published_version_id": v.ID}).Error
}
func (s *Service) Delete(ctx context.Context, req RevisionRequest) (any, error) {
	return s.change(ctx, req, map[string]any{"enabled": false}, func(tx tenant.TenantDatabase, w Workflow, links *gorm.DB) error {
		runs, err := tenant.NewTenantRepository[WorkflowRun](tx)
		if err != nil {
			return err
		}
		active, err := runs.Exists("workflow_id = ? AND status IN ?", w.ID, []string{Queued, Running})
		if err != nil {
			return err
		}
		if active {
			return errs.NewKey(errs.CodeConflict, "workflow.has_active_runs", "工作流存在在途运行，请先取消后再删除")
		}
		triggers, err := tenant.NewTenantRepository[WorkflowTrigger](tx)
		if err != nil {
			return err
		}
		if err := triggers.Where("workflow_id = ?", w.ID).Updates(map[string]any{"enabled": false}).Error; err != nil {
			return err
		}
		ws, err := tenant.NewTenantRepository[Workflow](tx)
		if err != nil {
			return err
		}
		versions, err := tenant.NewTenantRepository[WorkflowVersion](tx)
		if err != nil {
			return err
		}
		all, err := versions.Find("workflow_id = ?", w.ID)
		if err != nil {
			return err
		}
		for _, v := range all {
			if err := s.syncMedia(ctx, links, v.ID, v.GraphJSON, workflow.Graph{}); err != nil {
				return err
			}
		}
		return ws.Delete(&w)
	})
}

var (
	workflowSort = pagination.SortWhitelist{
		"code": "code", "name": "name", "enabled": "enabled", "revision": "revision", "created_at": "created_at", "updated_at": "updated_at",
	}
	workflowTriggerSort = pagination.SortWhitelist{"created_at": "created_at", "updated_at": "updated_at", "action_id": "action_id"}
	workflowVersionSort = pagination.SortWhitelist{
		"number": "number", "status": "status", "created_at": "created_at",
	}
	workflowRunSort = pagination.SortWhitelist{
		"status": "status", "started_at": "started_at", "finished_at": "finished_at",
	}
)

func page[T any](repo *tenant.Repository[T], req pagination.Request, allowed pagination.SortWhitelist, defaultOrder, stableKey string) (any, error) {
	order, err := pagination.OrderClause(req, allowed, defaultOrder, stableKey)
	if err != nil {
		return nil, err
	}
	total, err := repo.Count()
	if err != nil {
		return nil, err
	}
	rows, err := repo.Order(order).List(req.Offset(), req.PageSize)
	return pagination.NewResult(rows, total, req), err
}
func (s *Service) List(ctx context.Context, req pagination.Request) (any, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	ws, err := tenant.NewTenantRepository[Workflow](db)
	if err != nil {
		return nil, err
	}
	result, err := page(ws, req, workflowSort, "code ASC", "id")
	if err != nil {
		return nil, err
	}
	rows := result.(pagination.Result[Workflow])
	ids := make([]string, 0, len(rows.Items))
	for _, w := range rows.Items {
		if w.PublishedVersionID != nil {
			ids = append(ids, *w.PublishedVersionID)
		}
	}
	if len(ids) == 0 {
		return rows, nil
	}
	versions, err := tenant.NewTenantRepository[WorkflowVersion](db)
	if err != nil {
		return nil, err
	}
	published, err := versions.Find("id IN ? AND status = ?", ids, Published)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*workflow.ManualInputSchema, len(published))
	for _, v := range published {
		byID[v.ID], err = v.GraphJSON.ManualInputSchema()
		if err != nil {
			return nil, err
		}
	}
	for i, w := range rows.Items {
		if w.PublishedVersionID != nil {
			rows.Items[i].InputSchema = byID[*w.PublishedVersionID]
		}
	}
	return rows, nil
}
func workflowByCode(db tenant.TenantDatabase, code string) (Workflow, error) {
	ws, err := tenant.NewTenantRepository[Workflow](db)
	if err != nil {
		return Workflow{}, err
	}
	w, err := ws.First("code = ?", code)
	return w, translateDB(err)
}
func (s *Service) Versions(ctx context.Context, req VersionListRequest) (any, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	w, err := workflowByCode(db, req.Code)
	if err != nil {
		return nil, err
	}
	vs, err := tenant.NewTenantRepository[WorkflowVersion](db)
	if err != nil {
		return nil, err
	}
	return page(vs.Where("workflow_id = ?", w.ID), req.Request, workflowVersionSort, "number DESC", "id")
}
func (s *Service) Runs(ctx context.Context, req RunListRequest) (any, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	w, err := workflowByCode(db, req.Code)
	if err != nil {
		return nil, err
	}
	runs, err := tenant.NewTenantRepository[WorkflowRun](db)
	if err != nil {
		return nil, err
	}
	if req.TriggerSource != "" {
		runs = runs.Where("trigger_source = ?", req.TriggerSource)
	}
	return page(runs.Where("workflow_id = ?", w.ID), req.Request, workflowRunSort, "started_at DESC, id ASC", "id")
}
func (s *Service) NodeRuns(ctx context.Context, req NodeRunsRequest) (any, error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	runs, err := tenant.NewTenantRepository[WorkflowNodeRun](db)
	if err != nil {
		return nil, err
	}
	result, err := page(runs.Where("run_id = ?", req.RunID), req.Request, workflowRunSort, "started_at ASC, id ASC", "id")
	if err != nil {
		return nil, err
	}
	rows := result.(pagination.Result[WorkflowNodeRun])
	now := time.Now().UTC()
	for i := range rows.Items {
		rows.Items[i].Video = rows.Items[i].VideoTask.progress(now)
		rows.Items[i].MediaFailure.Localize(ctx)
	}
	if err := s.attachAgentHistory(ctx, req.RunID, rows.Items); err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Service) attachAgentHistory(ctx context.Context, runID string, rows []WorkflowNodeRun) error {
	reader, ok := s.app.WorkflowAgent.(workflow.AgentHistoryReader)
	if !ok || len(rows) == 0 {
		return nil
	}
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	records, err := reader.WorkflowAgentHistory(ctx, runID, ids)
	if err != nil {
		return err
	}
	for i := range rows {
		rows[i].Agent = records[rows[i].ID]
	}
	return nil
}
