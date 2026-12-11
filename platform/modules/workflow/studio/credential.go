package studio

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
)

type CredentialInfo struct {
	Name   string `json:"name" validate:"required,max=128" title:"凭据名称"`
	Origin string `json:"origin" validate:"required,max=8192" title:"凭据所属服务源"`
	Mode   string `json:"mode" validate:"required,oneof=bearer header query" title:"注入方式"`
	Key    string `json:"key,omitempty" validate:"omitempty,max=128" title:"请求头或参数名称"`
}
type credentialRecord struct {
	ID             string `gorm:"primaryKey" json:"-"`
	TenantID       string `gorm:"not null" json:"-"`
	CredentialInfo `gorm:"embedded"`
	Ciphertext     string `json:"-"`
}

func (credentialRecord) TableName() string { return "workflow_credentials" }
func init() {
	if err := tenant.DefaultRegistry.Register(credentialRecord{}, tenant.ModelOptions{Kind: tenant.TenantOwned, InjectOnCreate: true}); err != nil {
		panic(err)
	}
}

type CreateCredentialRequest struct {
	CredentialInfo
	Value string `json:"value" validate:"required,max=8192" title:"凭据密钥"`
}
type CredentialName struct {
	Name string `json:"name" validate:"required,max=128" title:"凭据名称"`
}

var credentialName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,127}$`)

func (s *Service) credentials(ctx context.Context) (*tenant.Repository[credentialRecord], error) {
	db, err := s.db.Tenant(ctx)
	if err != nil {
		return nil, err
	}
	return tenant.NewTenantRepository[credentialRecord](db)
}
func (r credentialRecord) aad(tenantID string) []byte {
	b, _ := json.Marshal([]string{"workflow.http", tenantID, r.ID, r.Name, r.Origin, r.Mode, r.Key})
	return b
}
func (s *Service) createCredential(ctx context.Context, in CreateCredentialRequest) (any, error) {
	u, err := url.Parse(in.Origin)
	if err != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || !credentialName.MatchString(in.Name) {
		return nil, errs.Validation("凭据名称或服务源无效")
	}
	origin, err := httpnode.Origin(in.Origin)
	if err != nil || !(httpnode.Credential{Mode: in.Mode, Key: in.Key, Value: in.Value}).Valid() {
		return nil, errs.Validation("凭据服务源或注入方式无效")
	}
	repo, err := s.credentials(ctx)
	if err != nil {
		return nil, err
	}
	row := credentialRecord{ID: uuid.NewString(), CredentialInfo: in.CredentialInfo}
	row.Origin = origin
	if s.app.CredentialCipher == nil {
		return nil, errs.Validation("凭据加密服务不可用")
	}
	row.Ciphertext, err = s.app.CredentialCipher.Encrypt(ctx, in.Value, row.aad(auth.MustFromContext(ctx).TenantID))
	if err != nil {
		return nil, errs.Validation("无法保存凭据")
	}
	if err := repo.Create(&row); err != nil {
		return nil, translateDB(err)
	}
	return row.CredentialInfo, nil
}
func (s *Service) listCredentials(ctx context.Context, in pagination.Request) (any, error) {
	repo, err := s.credentials(ctx)
	if err != nil {
		return nil, err
	}
	result, err := page(repo, in, pagination.SortWhitelist{"name": "name"}, "name ASC", "id")
	if err != nil {
		return nil, err
	}
	rows := result.(pagination.Result[credentialRecord])
	items := make([]CredentialInfo, 0, len(rows.Items))
	for _, r := range rows.Items {
		items = append(items, r.CredentialInfo)
	}
	return pagination.NewResult(items, rows.Total, in), nil
}
func (s *Service) deleteCredential(ctx context.Context, in CredentialName) (any, error) {
	repo, err := s.credentials(ctx)
	if err != nil {
		return nil, err
	}
	res := repo.DeleteWhere("name = ?", in.Name)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, errs.New(errs.CodeNotFound, "凭据不存在")
	}
	return in, nil
}
func (s *Service) resolveCredential(ctx context.Context, name string) (httpnode.Credential, error) {
	if name == "" {
		return httpnode.Credential{}, nil
	}
	unavailable := errs.Validation("HTTP 凭据不存在或不可用")
	repo, err := s.credentials(ctx)
	if err != nil {
		return httpnode.Credential{}, err
	}
	r, err := repo.First("name = ?", name)
	if err != nil || s.app.CredentialCipher == nil {
		return httpnode.Credential{}, unavailable
	}
	value, err := s.app.CredentialCipher.Decrypt(ctx, r.Ciphertext, r.aad(auth.MustFromContext(ctx).TenantID))
	if err != nil {
		return httpnode.Credential{}, unavailable
	}
	return httpnode.Credential{Origin: r.Origin, Mode: r.Mode, Key: r.Key, Value: value}, nil
}
