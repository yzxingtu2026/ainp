package studio

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/connector"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
)

type ConnectorConfig struct {
	Code           string `json:"code" validate:"required,max=128" title:"连接器编码"`
	Name           string `json:"name" validate:"required,max=200" title:"连接器名称"`
	Kind           string `json:"kind" validate:"required,oneof=mcp openapi" title:"连接器类型"`
	Endpoint       string `json:"endpoint" validate:"required,max=8192" title:"服务地址"`
	SpecURL        string `json:"spec_url,omitempty" validate:"omitempty,max=8192" title:"接口文档地址"`
	CredentialName string `json:"credential_name,omitempty" validate:"omitempty,max=128" title:"凭据名称"`
	Enabled        bool   `json:"enabled" validate:"omitempty" title:"启用"`
}
type ConnectorInfo struct {
	ConnectorConfig `gorm:"embedded"`
	Revision        int64 `json:"revision" title:"修订号"`
	SnapshotVersion int64 `json:"snapshot_version" title:"能力快照版本"`
}
type connectorRecord struct {
	ID            string `gorm:"primaryKey" json:"-"`
	TenantID      string `gorm:"not null" json:"-"`
	ConnectorInfo `gorm:"embedded"`
	Snapshot      json.RawMessage `gorm:"type:jsonb" json:"-"`
}

func (connectorRecord) TableName() string { return "workflow_connectors" }

type SaveConnector struct {
	ConnectorConfig
	Revision int64  `json:"revision,omitempty" validate:"omitempty,min=1" title:"原修订号"`
	Spec     string `json:"spec,omitempty" validate:"omitempty,max=1048576" title:"上传的接口文档"`
}
type CapabilityPreview struct {
	SnapshotVersion int64                  `json:"snapshot_version" title:"能力快照版本"`
	Capabilities    []connector.Capability `json:"capabilities" title:"能力清单"`
}

func (s *Service) connectorActions() []action.Action {
	return []action.Action{
		management[ConnectorInfo]("connector_save", "保存连接器", "external", s.saveConnector),
		management[ConnectorInfo]("connector_refresh", "刷新连接器能力", "external", s.refreshConnector),
		management[pagination.Result[ConnectorInfo]]("connector_list", "连接器列表", "read", s.listConnectors),
		management[CapabilityPreview]("capability_preview", "预览连接器能力", "read", s.previewConnector),
	}
}
func (s *Service) connectors(ctx context.Context) (*tenant.Repository[connectorRecord], error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	return tenant.NewTenantRepository[connectorRecord](db)
}
func (s *Service) listConnectors(ctx context.Context, req pagination.Request) (any, error) {
	repo, err := s.connectors(ctx)
	if err != nil {
		return nil, err
	}
	res, err := page(repo, req, pagination.SortWhitelist{"code": "code", "name": "name"}, "code ASC", "id")
	if err != nil {
		return nil, err
	}
	rows := res.(pagination.Result[connectorRecord])
	items := make([]ConnectorInfo, 0, len(rows.Items))
	for _, r := range rows.Items {
		items = append(items, r.ConnectorInfo)
	}
	return pagination.NewResult(items, rows.Total, req), nil
}
func (s *Service) previewConnector(ctx context.Context, req CodeRequest) (any, error) {
	repo, err := s.connectors(ctx)
	if err != nil {
		return nil, err
	}
	row, err := repo.First("code = ?", req.Code)
	if err != nil {
		return nil, connectorError(err)
	}
	var p CapabilityPreview
	p.SnapshotVersion = row.SnapshotVersion
	if err = json.Unmarshal(row.Snapshot, &p.Capabilities); err != nil {
		return nil, errs.Validation("连接器快照无效")
	}
	for i := range p.Capabilities {
		p.Capabilities[i].Operation = nil
	}
	return p, nil
}
func connectorError(err error) error {
	if tenant.IsNotFound(err) {
		return errs.New(errs.CodeNotFound, "连接器不存在")
	}
	return err
}
func discoveryError(err error) error {
	key := "workflow.connector_invalid"
	switch {
	case errors.Is(err, httpnode.ErrUnreachable):
		key = "workflow.connector_unreachable"
	case errors.Is(err, httpnode.ErrInternalAddress):
		key = "workflow.http_private_address"
	case errors.Is(err, connector.ErrMCPTimeout):
		key = "workflow.connector_timeout"
	case errors.Is(err, connector.ErrMCPProtocol):
		key = "workflow.connector_protocol"
	case errors.Is(err, connector.ErrInvalidSpec):
		key = "workflow.connector_spec"
	}
	return errs.ValidationKey(key, err.Error(), errs.FieldError{Field: "config", Message: err.Error()})
}
func connectorURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.RawQuery == "" && !u.ForceQuery && httpnode.ValidateURL(raw) == nil
}
func (s *Service) discover(ctx context.Context, c ConnectorConfig, spec string, previous connectorRecord) (json.RawMessage, error) {
	if !credentialName.MatchString(c.Code) || !connectorURL(c.Endpoint) || (c.CredentialName != "" && !credentialName.MatchString(c.CredentialName)) {
		return nil, errs.Validation("连接器编码、服务地址或凭据名称无效")
	}
	cred, err := s.resolveCredential(ctx, c.CredentialName)
	if err != nil {
		return nil, err
	}
	if _, err := httpnode.ConnectorClient(c.Endpoint, cred); err != nil {
		return nil, discoveryError(err)
	}
	var caps []connector.Capability
	switch c.Kind {
	case "mcp":
		if c.SpecURL != "" || spec != "" {
			return nil, errs.Validation("MCP 连接器仅支持 Streamable HTTP 服务地址")
		}
		caps, err = connector.DiscoverMCP(ctx, c.Endpoint, cred)
	case "openapi":
		raw := []byte(spec)
		if c.SpecURL != "" {
			if spec != "" || !connectorURL(c.SpecURL) {
				return nil, errs.Validation("请选择一种有效的接口文档来源")
			}
			specCred := cred
			if origin, _ := httpnode.Origin(c.SpecURL); origin != cred.Origin {
				specCred = httpnode.Credential{}
			}
			raw, err = httpnode.ReadDocument(ctx, c.SpecURL, specCred)
			if err != nil {
				return nil, discoveryError(err)
			}
		}
		if len(raw) == 0 && c.SpecURL == "" && previous.Kind == "openapi" && previous.SpecURL == "" {
			err = json.Unmarshal(previous.Snapshot, &caps)
		} else {
			caps, err = connector.ImportOpenAPI(raw)
		}
		if err == nil {
			for _, cap := range caps {
				if cap.Operation == nil {
					return nil, errs.Validation("连接器快照无效")
				}
				binding := cap.Operation.Security
				if binding.Mode != "" && (cred.Value == "" || cred.Mode != binding.Mode || cred.Key != binding.Key) {
					return nil, errs.Validation("接口认证方式与连接器凭据不匹配")
				}
			}
		}
	default:
		return nil, errs.Validation("未知连接器类型")
	}
	if err != nil {
		return nil, discoveryError(err)
	}
	raw, err := json.Marshal(caps)
	if err != nil || len(raw) > 1<<20 {
		return nil, errs.Validation("连接器快照过大或无效")
	}
	if cred.Value != "" {
		// Compare decoded string values as well as keys, including escaped JSON strings.
		var v any
		if json.Unmarshal(raw, &v) != nil || cred.ContainsSecret(v) || cred.ContainsSecret([]any{c.Endpoint, c.SpecURL, c.Name, c.Code}) {
			return nil, errs.Validation("连接器配置或能力定义包含凭据内容")
		}
	}
	return raw, nil
}
func (s *Service) saveConnector(ctx context.Context, req SaveConnector) (any, error) {
	repo, err := s.connectors(ctx)
	if err != nil {
		return nil, err
	}
	var old connectorRecord
	if req.Revision > 0 {
		old, err = repo.First("code = ?", req.Code)
		if err != nil {
			return nil, connectorError(err)
		}
		if old.Revision != req.Revision {
			return nil, connectorConflict()
		}
	}
	// Disabling an unchanged connection must work even when its service is offline.
	snapshot := old.Snapshot
	unchanged := old.ConnectorConfig
	unchanged.Enabled = req.Enabled
	if req.Enabled || old.ID == "" || unchanged != req.ConnectorConfig || req.Spec != "" {
		snapshot, err = s.discover(ctx, req.ConnectorConfig, req.Spec, old)
		if err != nil {
			return nil, err
		}
	}
	info := ConnectorInfo{ConnectorConfig: req.ConnectorConfig, Revision: req.Revision + 1, SnapshotVersion: old.SnapshotVersion + 1}
	if old.ID == "" {
		err = repo.Create(&connectorRecord{ID: uuid.NewString(), ConnectorInfo: info, Snapshot: snapshot})
	} else {
		err = repo.UpdateRevision(old.ID, uint64(req.Revision), map[string]any{"name": req.Name, "endpoint": req.Endpoint, "kind": req.Kind, "spec_url": req.SpecURL, "credential_name": req.CredentialName, "enabled": req.Enabled, "revision": info.Revision, "snapshot_version": info.SnapshotVersion, "snapshot": snapshot})
		if tenant.IsNotFound(err) {
			return nil, connectorConflict()
		}
	}
	return info, translateDB(err)
}
func connectorConflict() error {
	return errs.NewKey(errs.CodeRevisionConflict, "common.revision_conflict", "连接器已被其他请求修改")
}
func (s *Service) refreshConnector(ctx context.Context, req RevisionRequest) (any, error) {
	repo, err := s.connectors(ctx)
	if err != nil {
		return nil, err
	}
	row, err := repo.First("code = ?", req.Code)
	if err != nil {
		return nil, connectorError(err)
	}
	if row.Revision != req.Revision {
		return nil, connectorConflict()
	}
	raw, err := s.discover(ctx, row.ConnectorConfig, "", row)
	if err != nil {
		return nil, err
	}
	err = repo.UpdateRevision(row.ID, uint64(req.Revision), map[string]any{"snapshot": raw, "snapshot_version": row.SnapshotVersion + 1, "revision": row.Revision + 1})
	if tenant.IsNotFound(err) {
		return nil, connectorConflict()
	}
	row.Revision++
	row.SnapshotVersion++
	return row.ConnectorInfo, err
}
