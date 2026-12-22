package modelruntime

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/diagnostic"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/pagination"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"gorm.io/gorm"
)

const enabled = "enabled"

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,63}$`)
var aliasCodePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]{0,63}$`)

func credentialAAD(tenantID, providerID string) []byte {
	return []byte("ai-provider:" + tenantID + ":" + providerID)
}
func configureProviderView(provider *Provider) {
	provider.CredentialConfigured = provider.CredentialCiphertext != ""
}

type Service struct {
	db           tenantdata.GuardedDatabase
	types        *aimodel.ProviderTypeRegistry
	credentials  aimodel.CredentialCipher
	adapters     map[string]aimodel.ModelDiscoveryProvider
	einoRecorder einoadapter.InvocationRecorder
}

func NewService(db *gorm.DB, types *aimodel.ProviderTypeRegistry, credentials aimodel.CredentialCipher) *Service {
	if err := registerModelCatalogTenantModels(); err != nil {
		panic(err)
	}
	return &Service{db: tenantdata.GuardedDB(db), types: types, credentials: credentials, adapters: map[string]aimodel.ModelDiscoveryProvider{aimodel.ProtocolOpenAI: aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAI), aimodel.ProtocolAnthropic: aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolAnthropic), aimodel.ProtocolOpenAICompatible: aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenAICompatible), aimodel.ProtocolOpenRouterImage: aimodel.NewHTTPDiscoveryAdapter(aimodel.ProtocolOpenRouterImage)}}
}

// SetEinoInvocationRecorder connects the new ChatModel path to the existing
// invocation ledger during module registration.
func (s *Service) SetEinoInvocationRecorder(recorder einoadapter.InvocationRecorder) {
	s.einoRecorder = recorder
}

// NewChatModel routes a tenant alias through the same provider, deployment,
// capability and credential checks used by the existing model runtime.
func (s *Service) NewChatModel(ctx context.Context, alias string, features ...aimodel.Feature) (einoadapter.ChatModel, error) {
	return (einomodel.Factory{Recorder: s.einoRecorder}).Resolve(ctx, s, alias, features...)
}
func tenant(ctx context.Context) (string, error) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || strings.TrimSpace(ac.TenantID) == "" {
		return "", errs.New(errs.CodeUnauthorized, "unauthorized")
	}
	return ac.TenantID, nil
}
func statusOK(v string) bool        { return v == "enabled" || v == "disabled" }
func marshal(v any) json.RawMessage { b, _ := json.Marshal(v); return json.RawMessage(b) }
func dbError(err error, what string) error {
	if err == nil {
		return nil
	}
	s := strings.ToLower(err.Error())
	if (what == "delete provider" || what == "delete deployment") && (errors.Is(err, gorm.ErrForeignKeyViolated) || strings.Contains(s, "23503")) {
		return errs.NewKey(errs.CodeConflict, "ai.catalog.still_referenced", "catalog entry is still referenced")
	}
	if strings.Contains(s, "duplicate") || strings.Contains(s, "unique") {
		switch what {
		case "provider", "update provider":
			return errs.NewKey(errs.CodeConflict, "ai.provider.code_conflict", "供应商代码已存在，请更换代码后重试。")
		case "deployment", "update deployment":
			return errs.NewKey(errs.CodeConflict, "ai.deployment.code_conflict", "模型代码或该供应商下的远端模型 ID 已存在，请更换后重试。")
		case "alias":
			return errs.NewKey(errs.CodeConflict, "ai.alias.code_conflict", "模型别名已存在，请更换别名后重试。")
		}
		return errs.New(errs.CodeConflict, what+" already exists")
	}
	return errs.Wrap(errs.CodeInternal, what+" failed", err)
}

type ListRequest struct {
	pagination.Request
	Keyword string `json:"keyword" validate:"omitempty"`
	Status  string `json:"status" validate:"omitempty"`
}
type IDRequest = action.IDRequest
type ProviderCreateRequest struct {
	Code       string         `json:"code" validate:"required"`
	Name       string         `json:"name" validate:"required"`
	Protocols  []string       `json:"protocols" validate:"required,min=1,dive,required"`
	BaseURL    string         `json:"base_url"`
	Credential string         `json:"credential" validate:"required"`
	Status     string         `json:"status"`
	Config     map[string]any `json:"config"`
}
type ProviderUpdateRequest struct {
	Protocols  []string       `json:"protocols" validate:"required,min=1,dive,required"`
	Revision   int64          `json:"revision" validate:"omitempty,min=1"`
	ID         string         `json:"id" validate:"required"`
	Name       string         `json:"name" validate:"required"`
	BaseURL    string         `json:"base_url"`
	Credential string         `json:"credential"`
	Config     map[string]any `json:"config"`
}
type StatusRequest struct {
	ID     string `json:"id" validate:"required"`
	Status string `json:"status" validate:"required"`
}
type DiscoverRequest struct {
	Protocol   string `json:"protocol" validate:"omitempty"`
	ProviderID string `json:"provider_id" validate:"required"`
	Cursor     string `json:"cursor" validate:"omitempty"`
	Limit      int    `json:"limit" validate:"omitempty"`
}
type DeploymentCreateRequest struct {
	Protocol      string               `json:"protocol" validate:"omitempty"`
	ProviderID    string               `json:"provider_id" validate:"required"`
	Code          string               `json:"code" validate:"required"`
	RemoteModelID string               `json:"remote_model_id" validate:"required"`
	DisplayName   string               `json:"display_name" validate:"required"`
	ModelType     aimodel.ModelType    `json:"model_type" validate:"required"`
	Capabilities  aimodel.Capabilities `json:"capabilities" validate:"omitempty"`
	Limits        aimodel.Limits       `json:"limits" validate:"omitempty"`
	Status        string               `json:"status" validate:"omitempty"`
	Config        map[string]any       `json:"config" validate:"omitempty"`
}
type DeploymentUpdateRequest struct {
	Revision     int64                `json:"revision" validate:"omitempty,min=1"`
	Protocol     string               `json:"protocol" validate:"omitempty"`
	ID           string               `json:"id" validate:"required"`
	DisplayName  string               `json:"display_name" validate:"required"`
	ModelType    aimodel.ModelType    `json:"model_type" validate:"required"`
	Capabilities aimodel.Capabilities `json:"capabilities" validate:"omitempty"`
	Limits       aimodel.Limits       `json:"limits" validate:"omitempty"`
	Config       map[string]any       `json:"config" validate:"omitempty"`
}
type ImportRequest struct {
	Items []DeploymentCreateRequest `json:"items" validate:"required,min=1,max=100,dive"`
}
type AliasUpsertRequest struct {
	Code         string `json:"code" validate:"required"`
	DeploymentID string `json:"deployment_id" validate:"required"`
}

func (r *AliasUpsertRequest) Normalize() {
	r.Code = strings.TrimSpace(r.Code)
	r.DeploymentID = strings.TrimSpace(r.DeploymentID)
}

type AliasDeleteRequest struct {
	Code string `json:"code" validate:"required"`
}

func (s *Service) ProviderTypes(context.Context, struct{}) (any, error) { return s.types.List(), nil }
func (s *Service) ListProviders(ctx context.Context, r ListRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	q := s.db.WithContext(ctx)
	if r.Keyword != "" {
		q = q.Where("code ILIKE ? OR name ILIKE ?", "%"+r.Keyword+"%", "%"+r.Keyword+"%")
	}
	if r.Status != "" {
		q = q.Where("status = ?", r.Status)
	}
	var n int64
	q.Model(&Provider{}).Count(&n)
	var rows []Provider
	e = q.Order("created_at desc").Offset(r.Offset()).Limit(r.PageSize).Find(&rows).Error
	for i := range rows {
		configureProviderView(&rows[i])
	}
	return pagination.NewResult(rows, n, r.Request), dbError(e, "list providers")
}
func (s *Service) GetProvider(ctx context.Context, r IDRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	var v Provider
	e = s.db.WithContext(ctx).Where("id=?", r.ID).First(&v).Error
	if e == gorm.ErrRecordNotFound {
		return nil, errs.New(errs.CodeNotFound, "provider not found")
	}
	configureProviderView(&v)
	return v, dbError(e, "get provider")
}
func (s *Service) CreateProvider(ctx context.Context, r ProviderCreateRequest) (any, error) {
	tid, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	if !codePattern.MatchString(r.Code) {
		return nil, errs.Validation("invalid code")
	}
	protocols, e := s.providerProtocols(r.Protocols)
	if e != nil {
		return nil, e
	}
	if e = s.providerConfig(protocols, r.Config); e != nil {
		return nil, e
	}
	if r.Config == nil {
		r.Config = map[string]any{}
	}
	if r.Status == "" {
		r.Status = enabled
	}
	if !statusOK(r.Status) {
		return nil, errs.Validation("invalid status")
	}
	if r.BaseURL != "" {
		if _, e = aimodel.SafeEndpoint(r.BaseURL); e != nil {
			return nil, errs.Validation(e.Error())
		}
	}
	providerID := uuid.NewString()
	ciphertext, e := s.credentials.Encrypt(ctx, r.Credential, credentialAAD(tid, providerID))
	if e != nil {
		return nil, errs.Wrap(errs.CodeInternal, "encrypt provider credential failed", e)
	}
	v := Provider{ID: providerID, TenantID: tid, Code: r.Code, Name: r.Name, Protocols: protocols, BaseURL: r.BaseURL, CredentialCiphertext: ciphertext, Status: r.Status, ConfigJSON: marshal(r.Config)}
	e = s.db.WithContext(ctx).Create(&v).Error
	if e == nil {
		auth.MustFromContext(ctx).SetAuditResource("ai_provider", v.ID)
	}
	configureProviderView(&v)
	return v, dbError(e, "provider")
}
func (s *Service) UpdateProvider(ctx context.Context, r ProviderUpdateRequest) (any, error) {
	tid, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	if r.BaseURL != "" {
		if _, e = aimodel.SafeEndpoint(r.BaseURL); e != nil {
			return nil, errs.Validation(e.Error())
		}
	}
	protocols, e := s.providerProtocols(r.Protocols)
	if e != nil {
		return nil, e
	}
	if r.Config == nil {
		r.Config = map[string]any{}
	}
	updates := map[string]any{"name": r.Name, "protocols_json": marshal(protocols), "base_url": r.BaseURL, "config_json": marshal(r.Config)}
	if r.Credential != "" {
		ciphertext, err := s.credentials.Encrypt(ctx, r.Credential, credentialAAD(tid, r.ID))
		if err != nil {
			return nil, errs.Wrap(errs.CodeInternal, "encrypt provider credential failed", err)
		}
		updates["credential_ciphertext"] = ciphertext
	}
	e = s.withProviders(ctx, []string{r.ID}, func(scoped *Service, providers map[string]Provider) error {
		current := providers[r.ID]
		var codes []string
		if err := scoped.db.WithContext(ctx).Model(&Deployment{}).
			Where("provider_id=? AND protocol NOT IN ?", r.ID, protocols).Order("code").Pluck("code", &codes).Error; err != nil {
			return dbError(err, "check protocol references")
		}
		if len(codes) > 0 {
			return errs.WithPublicCodes(errs.NewKey(errs.CodeConflict, "ai.provider.protocol_in_use", "protocol still used by deployments"), codes)
		}
		if err := s.providerConfig(protocols, r.Config); err != nil {
			return err
		}
		if r.Revision == 0 {
			r.Revision = current.Revision
		}
		return updateCatalogRow(scoped.db.WithContext(ctx).Model(&Provider{}), r.ID, r.Revision, updates, "provider")
	})
	if e != nil {
		return nil, e
	}
	auth.MustFromContext(ctx).SetAuditResource("ai_provider", r.ID)
	return s.GetProvider(ctx, IDRequest{ID: r.ID})
}
func (s *Service) UpdateProviderStatus(ctx context.Context, r StatusRequest) (any, error) {
	if !statusOK(r.Status) {
		return nil, errs.Validation("invalid status")
	}
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	res := s.db.WithContext(ctx).Model(&Provider{}).Where("id=?", r.ID).Updates(map[string]any{"status": r.Status, "revision": gorm.Expr("revision + 1")})
	if res.Error != nil {
		return nil, dbError(res.Error, "update provider status")
	}
	if res.RowsAffected == 0 {
		return nil, errs.New(errs.CodeNotFound, "provider not found")
	}
	auth.MustFromContext(ctx).SetAuditResource("ai_provider", r.ID)
	return s.GetProvider(ctx, IDRequest{ID: r.ID})
}
func (s *Service) Discover(ctx context.Context, r DiscoverRequest) (any, error) {
	tid, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	var p Provider
	e = s.db.WithContext(ctx).Where("id=? AND status=?", r.ProviderID, enabled).First(&p).Error
	if e != nil {
		return nil, errs.New(errs.CodeNotFound, "enabled provider not found")
	}
	pt, err := s.types.DiscoveryProtocol(p.Protocols, r.Protocol)
	if errors.Is(err, aimodel.ErrProtocolAmbiguous) {
		return nil, errs.ValidationKey("ai.provider.choose_protocol", "choose a matching protocol")
	}
	if err != nil {
		return nil, errs.ValidationKey("ai.provider_discovery.unsupported", "model discovery is not supported for this protocol")
	}
	key, e := s.credentials.Decrypt(ctx, p.CredentialCiphertext, credentialAAD(tid, p.ID))
	if e != nil {
		return nil, errs.New(errs.CodeValidation, "provider credential cannot be decrypted")
	}
	adapter := s.adapters[pt.Protocol]
	if adapter == nil {
		return nil, errs.New(errs.CodeValidation, "model discovery adapter is unavailable")
	}
	page, err := adapter.Discover(ctx, aimodel.DiscoveryRequest{BaseURL: p.BaseURL, APIKey: key, ProviderCode: p.Code, Cursor: r.Cursor, Limit: r.Limit})
	if err != nil {
		return nil, discoveryError(err)
	}
	var imported []string
	if err := s.db.WithContext(ctx).Model(&Deployment{}).Where("provider_id=?", p.ID).Pluck("remote_model_id", &imported).Error; err != nil {
		return nil, dbError(err, "load imported models")
	}
	seen := make(map[string]bool, len(imported))
	for _, id := range imported {
		seen[id] = true
	}
	for i := range page.Items {
		page.Items[i].Imported = seen[page.Items[i].ID]
	}
	return page, nil
}

// discoveryError turns upstream diagnostics into an actionable message while
// keeping the diagnostic cause so logs retain host, path and status.
func discoveryError(err error) error {
	meta := diagnostic.Describe(err, "ai.model_discovery")
	key, fallback := "ai.provider_discovery.failed", "model discovery failed"
	switch meta.Category {
	case diagnostic.UpstreamDNS, diagnostic.UpstreamConnect, diagnostic.UpstreamTLS:
		key, fallback = "ai.provider_discovery.unreachable", "provider endpoint is unreachable"
	case diagnostic.UpstreamTimeout:
		key, fallback = "ai.provider_discovery.timeout", "provider did not respond in time"
	case diagnostic.RateLimited:
		key, fallback = "ai.provider_discovery.rate_limited", "provider rate limit reached"
	case diagnostic.UpstreamInvalidResponse:
		key, fallback = "ai.provider_discovery.invalid_response", "provider model list is not readable"
	case diagnostic.UpstreamHTTPStatus:
		status, _ := meta.Attributes["upstream_status"].(int)
		switch {
		case status == 401 || status == 403:
			key, fallback = "ai.provider_discovery.credential_rejected", "provider rejected the credential"
		case status == 404:
			key, fallback = "ai.provider_discovery.endpoint_not_found", "provider model list endpoint not found"
		case status >= 500:
			key, fallback = "ai.provider_discovery.upstream_error", "provider returned a server error"
		default:
			key, fallback = "ai.provider_discovery.rejected", "provider rejected the discovery request"
		}
	}
	appErr := errs.NewKey(errs.CodeValidation, key, fallback)
	appErr.Cause = err
	return appErr
}

func (s *Service) validateDeployment(provider Provider, r *DeploymentCreateRequest) error {
	if err := s.validateDeploymentShape(r); err != nil {
		return err
	}
	status := r.Status
	if status == "" {
		status = enabled
	}
	pt, err := s.types.DeploymentProtocol(provider.Protocols, r.ModelType, r.Protocol, status == enabled)
	if errors.Is(err, aimodel.ErrProtocolAmbiguous) {
		return errs.ValidationKey("ai.provider.choose_protocol", "choose a matching protocol")
	}
	if err != nil {
		return deploymentProtocolError(r.ModelType, provider.Protocols, r.Protocol)
	}
	r.Protocol = pt.Protocol
	if status != enabled {
		return nil
	}
	switch r.ModelType {
	case aimodel.ModelTypeEmbedding:
		if err := aimodel.ValidateEmbeddingDeployment(r.ModelType, r.Capabilities, r.Limits, aimodel.Satisfies(pt.Capabilities, aimodel.EmbeddingRequirements())); err != nil {
			return errs.Validation(err.Error())
		}
	case aimodel.ModelTypeImage:
		if !aimodel.Satisfies(aimodel.Intersect(pt.Capabilities, r.Capabilities), aimodel.ImageRequirements(false)) {
			return errs.Validation("image deployment requires an available image generation protocol and capabilities")
		}
		if pt.Protocol == aimodel.ProtocolOpenRouterImage && len(r.Limits.ImageParameters) == 0 {
			return errs.ValidationKey("ai.deployment.image_parameters_required", "OpenRouter image deployment requires image_parameters")
		}
	case aimodel.ModelTypeSpeech, aimodel.ModelTypeAudio:
		req := aimodel.SpeechRequirements()
		if r.ModelType == aimodel.ModelTypeAudio {
			req = aimodel.AudioRequirements()
		}
		if !aimodel.Satisfies(aimodel.Intersect(pt.Capabilities, r.Capabilities), req) {
			return errs.ValidationKey("ai.deployment.audio_capabilities_required", "audio output, text input and the corresponding generation feature are required")
		}
	case aimodel.ModelTypeVideo:
		if !aimodel.Satisfies(aimodel.Intersect(pt.Capabilities, r.Capabilities), aimodel.VideoRequirements(false)) {
			return errs.Validation("video deployment requires an available video generation protocol and capabilities")
		}
	}
	return nil
}

// validateDeploymentShape checks the request contract before any provider row is
// locked, so invalid payloads fail fast without touching persistence.
func (s *Service) validateDeploymentShape(r *DeploymentCreateRequest) error {
	if !codePattern.MatchString(r.Code) {
		return errs.ValidationKey("ai.deployment.code_invalid",
			"code must start with a lowercase letter and contain only lowercase letters, digits, hyphens or underscores (2-64 characters)",
			errs.FieldError{Field: "code", Message: "invalid deployment code", MessageKey: "ai.deployment.code_invalid"})
	}
	if !r.ModelType.Valid() {
		return errs.ValidationKey("ai.deployment.model_type_invalid", "invalid model type",
			errs.FieldError{Field: "model_type", Message: "invalid model type", MessageKey: "ai.deployment.model_type_invalid"})
	}
	if err := r.Capabilities.Validate(); err != nil {
		return errs.Validation(err.Error())
	}
	hasStructuredOutput := containsFeature(r.Capabilities.Features, aimodel.FeatureStructuredOutput)
	if hasStructuredOutput != (len(r.Capabilities.StructuredOutputStrategies) > 0) {
		return errs.Validation("structured_output feature and structured_output_strategies must be declared together")
	}
	status := r.Status
	if status == "" {
		status = enabled
	}
	if err := aimodel.ValidateDeploymentLimits(r.ModelType, status, r.Limits); err != nil {
		return deploymentLimitsError(err)
	}
	if !statusOK(status) {
		return errs.Validation("invalid status")
	}
	return nil
}

func deploymentProtocolError(kind aimodel.ModelType, protocols []string, explicit string) error {
	key, fallback := "ai.deployment.invalid_protocol", "choose a compatible provider protocol"
	if explicit == "" || kind == aimodel.ModelTypeAudio || kind == aimodel.ModelTypeSpeech {
		switch kind {
		case aimodel.ModelTypeSpeech:
			key, fallback = "ai.deployment.speech_protocol_required", "speech requires bailian_qwen_audio_tts (recommended), bailian_tts or ark_audio"
		case aimodel.ModelTypeAudio:
			key, fallback = "ai.deployment.audio_protocol_required", "audio requires ark_audio"
		case aimodel.ModelTypeChat:
			key, fallback = "ai.deployment.chat_protocol_required", "chat requires openai, anthropic or openai_compatible"
		case aimodel.ModelTypeEmbedding:
			key, fallback = "ai.deployment.embedding_protocol_required", "embedding requires openai or openai_compatible"
		case aimodel.ModelTypeImage:
			key, fallback = "ai.deployment.image_protocol_required", "image requires openai, openai_compatible or openrouter_image"
		case aimodel.ModelTypeVideo:
			key, fallback = "ai.deployment.video_protocol_required", "video requires ark_video or dashscope_video"
		}
	}
	return errs.WithPublicCodes(errs.ValidationKey(key, fallback), protocols)
}

func (s *Service) validateStoredDeployment(p Provider, d Deployment) error {
	r := DeploymentCreateRequest{ProviderID: d.ProviderID, Protocol: d.Protocol, Code: d.Code, ModelType: aimodel.ModelType(d.ModelType), Status: enabled}
	if d.Protocol == "" || json.Unmarshal(d.CapabilitiesJSON, &r.Capabilities) != nil || json.Unmarshal(d.LimitsJSON, &r.Limits) != nil {
		return errs.Validation("deployment metadata is invalid")
	}
	return s.validateDeployment(p, &r)
}

func deploymentLimitsError(err error) error {
	var limitErr *aimodel.LimitsValidationError
	if errors.As(err, &limitErr) {
		return errs.WithStableCategory(
			errs.ValidationKey(limitErr.Code, limitErr.Message, errs.FieldError{Field: limitErr.Field, Message: limitErr.Message, MessageKey: limitErr.Code}),
			limitErr.Code,
		)
	}
	return errs.Validation(err.Error())
}
func (s *Service) createDeployment(ctx context.Context, tid string, provider Provider, r DeploymentCreateRequest) (Deployment, error) {
	if e := s.validateDeployment(provider, &r); e != nil {
		return Deployment{}, e
	}
	if r.Status == "" {
		r.Status = enabled
	}
	if r.Config == nil {
		r.Config = map[string]any{}
	}
	if _, ok := r.Config["metadata_source"]; !ok {
		r.Config["metadata_source"] = aimodel.MetadataManual
	}
	source, ok := r.Config["metadata_source"].(string)
	if !ok || (source != aimodel.MetadataManual && source != aimodel.MetadataOpenRouter && source != aimodel.MetadataLiteLLM) {
		return Deployment{}, errs.Validation("invalid metadata source")
	}
	v := Deployment{ID: uuid.NewString(), TenantID: tid, ProviderID: r.ProviderID, Protocol: r.Protocol, Code: r.Code, RemoteModelID: r.RemoteModelID, DisplayName: r.DisplayName, ModelType: string(r.ModelType), CapabilitiesJSON: marshal(r.Capabilities), LimitsJSON: marshal(r.Limits), Status: r.Status, ConfigJSON: marshal(r.Config)}
	e := s.db.WithContext(ctx).Create(&v).Error
	return v, dbError(e, "deployment")
}
func (s *Service) CreateDeployment(ctx context.Context, r DeploymentCreateRequest) (any, error) {
	tid, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	if e := s.validateDeploymentShape(&r); e != nil {
		return nil, e
	}
	var deployment Deployment
	err := s.withProviders(ctx, []string{r.ProviderID}, func(scoped *Service, providers map[string]Provider) error {
		var err error
		deployment, err = scoped.createDeployment(ctx, tid, providers[r.ProviderID], r)
		return err
	})
	if err == nil {
		auth.MustFromContext(ctx).SetAuditResource("ai_model_deployment", deployment.ID)
	}
	return deployment, err
}
func (s *Service) ImportDeployments(ctx context.Context, r ImportRequest) (any, error) {
	tid, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	out := make([]Deployment, 0, len(r.Items))
	ids := make([]string, 0, len(r.Items))
	for _, item := range r.Items {
		ids = append(ids, item.ProviderID)
	}
	e = s.withProviders(ctx, ids, func(scoped *Service, providers map[string]Provider) error {
		for _, item := range r.Items {
			v, e := scoped.createDeployment(ctx, tid, providers[item.ProviderID], item)
			if e != nil {
				return e
			}
			out = append(out, v)
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	return out, nil
}
func (s *Service) ListDeployments(ctx context.Context, r ListRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	q := s.db.WithContext(ctx)
	if r.Keyword != "" {
		q = q.Where("code ILIKE ? OR display_name ILIKE ? OR remote_model_id ILIKE ?", "%"+r.Keyword+"%", "%"+r.Keyword+"%", "%"+r.Keyword+"%")
	}
	if r.Status != "" {
		q = q.Where("status=?", r.Status)
	}
	var n int64
	q.Model(&Deployment{}).Count(&n)
	var rows []Deployment
	e = q.Order("created_at desc").Offset(r.Offset()).Limit(r.PageSize).Find(&rows).Error
	return pagination.NewResult(rows, n, r.Request), dbError(e, "list deployments")
}
func (s *Service) GetDeployment(ctx context.Context, r IDRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	var v Deployment
	e = s.db.WithContext(ctx).Where("id=?", r.ID).First(&v).Error
	if e == gorm.ErrRecordNotFound {
		return nil, errs.New(errs.CodeNotFound, "deployment not found")
	}
	return v, dbError(e, "get deployment")
}
func (s *Service) UpdateDeployment(ctx context.Context, r DeploymentUpdateRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	e = s.withDeployment(ctx, r.ID, func(scoped *Service, provider Provider, current Deployment) error {
		if r.Protocol == "" {
			r.Protocol = current.Protocol
		}
		if r.Revision == 0 {
			r.Revision = current.Revision
		}
		tmp := DeploymentCreateRequest{ProviderID: current.ProviderID, Protocol: r.Protocol, Code: current.Code, ModelType: r.ModelType, Capabilities: r.Capabilities, Limits: r.Limits, Status: current.Status}
		if err := s.validateDeployment(provider, &tmp); err != nil {
			return err
		}
		return updateCatalogRow(scoped.db.WithContext(ctx).Model(&Deployment{}), r.ID, r.Revision, map[string]any{
			"display_name": r.DisplayName, "model_type": r.ModelType, "protocol": tmp.Protocol,
			"capabilities_json": marshal(r.Capabilities), "limits_json": marshal(r.Limits), "config_json": marshal(r.Config),
		}, "deployment")
	})
	if e != nil {
		return nil, e
	}
	auth.MustFromContext(ctx).SetAuditResource("ai_model_deployment", r.ID)
	return s.GetDeployment(ctx, IDRequest{ID: r.ID})
}
func (s *Service) UpdateDeploymentStatus(ctx context.Context, r StatusRequest) (any, error) {
	if !statusOK(r.Status) {
		return nil, errs.Validation("invalid status")
	}
	if _, err := tenant(ctx); err != nil {
		return nil, err
	}
	err := s.withDeployment(ctx, r.ID, func(scoped *Service, provider Provider, current Deployment) error {
		if r.Status == enabled {
			if err := s.validateStoredDeployment(provider, current); err != nil {
				return err
			}
		}
		return updateCatalogRow(scoped.db.WithContext(ctx).Model(&Deployment{}), r.ID, current.Revision, map[string]any{"status": r.Status}, "deployment")
	})
	if err != nil {
		return nil, err
	}
	auth.MustFromContext(ctx).SetAuditResource("ai_model_deployment", r.ID)
	return s.GetDeployment(ctx, IDRequest{ID: r.ID})
}
func (s *Service) DeleteDeployment(ctx context.Context, r IDRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	var aliases int64
	if e = s.db.WithContext(ctx).Model(&Alias{}).Where("deployment_id=?", r.ID).Count(&aliases).Error; e != nil {
		return nil, dbError(e, "check deployment aliases")
	}
	if aliases > 0 {
		return nil, errs.New(errs.CodeConflict, "deployment is referenced by aliases")
	}
	res := s.db.WithContext(ctx).Where("id=?", r.ID).Delete(&Deployment{})
	if res.Error != nil {
		return nil, dbError(res.Error, "delete deployment")
	}
	if res.RowsAffected == 0 {
		return nil, errs.New(errs.CodeNotFound, "deployment not found")
	}
	return map[string]any{"deleted": true}, nil
}

type AliasListRequest struct {
	ModelType string `json:"model_type"`
}

type AvailableChatModel struct {
	Code              string   `json:"code"`
	DisplayName       string   `json:"display_name"`
	ContextWindow     int64    `json:"context_window"`
	SupportsReasoning bool     `json:"supports_reasoning"`
	AvailableEfforts  []string `json:"available_efforts"`
}

// ListAvailableChatModels exposes only tenant-scoped, enabled aliases and
// effective capabilities. It omits provider configuration and credentials.
func (s *Service) ListAvailableChatModels(ctx context.Context, _ struct{}) (any, error) {
	if _, err := tenant(ctx); err != nil {
		return nil, err
	}
	var aliases []Alias
	if err := s.db.WithContext(ctx).Order("code").Find(&aliases).Error; err != nil {
		return nil, err
	}
	result := make([]AvailableChatModel, 0, len(aliases))
	for _, alias := range aliases {
		var deployment Deployment
		if err := s.db.WithContext(ctx).Where("id=? AND status=? AND model_type=?", alias.DeploymentID, enabled, aimodel.ModelTypeChat).First(&deployment).Error; err != nil {
			continue
		}
		var provider Provider
		if err := s.db.WithContext(ctx).Where("id=? AND status=?", deployment.ProviderID, enabled).First(&provider).Error; err != nil {
			continue
		}
		providerType, ok := s.types.Get(deployment.Protocol)
		if !ok || !slices.Contains(provider.Protocols, deployment.Protocol) {
			continue
		}
		var declared aimodel.Capabilities
		if json.Unmarshal(deployment.CapabilitiesJSON, &declared) != nil {
			continue
		}
		var limits aimodel.Limits
		if json.Unmarshal(deployment.LimitsJSON, &limits) != nil || aimodel.ValidateDeploymentLimits(aimodel.ModelTypeChat, deployment.Status, limits) != nil {
			continue
		}
		effective := aimodel.Intersect(providerType.Capabilities, declared)
		if !aimodel.Satisfies(effective, aimodel.CapabilityRequirements{ModelType: aimodel.ModelTypeChat, Features: []aimodel.Feature{aimodel.FeatureStreaming, aimodel.FeatureToolCalling}}) {
			continue
		}
		model := AvailableChatModel{Code: alias.Code, DisplayName: deployment.DisplayName, ContextWindow: limits.ContextWindow, SupportsReasoning: containsFeature(effective.Features, aimodel.FeatureReasoning), AvailableEfforts: []string{}}
		if model.SupportsReasoning {
			if deployment.Protocol != aimodel.ProtocolOpenAI {
				model.AvailableEfforts = append(model.AvailableEfforts, "off")
			}
			for _, option := range []struct {
				name   string
				budget int64
			}{{"low", 1024}, {"medium", 2048}, {"high", 4096}} {
				if deployment.Protocol != aimodel.ProtocolAnthropic || option.budget < limits.MaxOutputTokens {
					model.AvailableEfforts = append(model.AvailableEfforts, option.name)
				}
			}
		}
		result = append(result, model)
	}
	return result, nil
}

func (s *Service) ListAliases(ctx context.Context, r AliasListRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	if r.ModelType != "" && !aimodel.ModelType(r.ModelType).Valid() {
		return nil, errs.ValidationKey("common.validation_failed", "invalid model type", errs.FieldError{Field: "model_type", MessageKey: "validation.invalid"})
	}
	var rows []Alias
	query := s.db.WithContext(ctx).Model(&Alias{})
	if r.ModelType != "" {
		var deploymentIDs []string
		if e = s.db.WithContext(ctx).Model(&Deployment{}).
			Where("model_type = ? AND status = ?", r.ModelType, "enabled").
			Pluck("id", &deploymentIDs).Error; e != nil {
			return nil, dbError(e, "list alias deployments")
		}
		if len(deploymentIDs) == 0 {
			return []Alias{}, nil
		}
		query = query.Where("deployment_id IN ?", deploymentIDs)
	}
	e = query.Order("code").Find(&rows).Error
	return rows, dbError(e, "list aliases")
}
func (s *Service) UpsertAlias(ctx context.Context, r AliasUpsertRequest) (any, error) {
	tid, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	if !aliasCodePattern.MatchString(r.Code) {
		return nil, errs.ValidationKey("validation.alias_code_format", "must start with a letter and contain only letters, digits, dots, underscores or hyphens (1–64 characters)", errs.FieldError{Field: "code", Message: "must start with a letter and contain only letters, digits, dots, underscores or hyphens (1–64 characters)", MessageKey: "validation.alias_code_format"})
	}
	var deployment Deployment
	if e = s.db.WithContext(ctx).Where("id=? AND status=?", r.DeploymentID, enabled).First(&deployment).Error; e != nil && e != gorm.ErrRecordNotFound {
		return nil, dbError(e, "check alias deployment")
	}
	if e == gorm.ErrRecordNotFound {
		return nil, errs.Validation("enabled deployment not found")
	}
	var provider Provider
	if err := s.db.WithContext(ctx).Where("id=?", deployment.ProviderID).First(&provider).Error; err != nil {
		return nil, catalogReadError(err, "provider")
	}
	if err := s.validateStoredDeployment(provider, deployment); err != nil {
		return nil, err
	}
	var v Alias
	e = s.db.WithContext(ctx).Where("code=?", r.Code).First(&v).Error
	if e == gorm.ErrRecordNotFound {
		v = Alias{ID: uuid.NewString(), TenantID: tid, Code: r.Code, DeploymentID: r.DeploymentID}
		e = s.db.WithContext(ctx).Create(&v).Error
	} else if e == nil {
		e = s.db.WithContext(ctx).Model(&v).Update("deployment_id", r.DeploymentID).Error
	}
	if e == nil {
		auth.MustFromContext(ctx).SetAuditResource("ai_model_alias", v.ID)
	}
	return v, dbError(e, "alias")
}
func (s *Service) DeleteAlias(ctx context.Context, r AliasDeleteRequest) (any, error) {
	_, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	res := s.db.WithContext(ctx).Where("code=?", r.Code).Delete(&Alias{})
	if res.RowsAffected == 0 {
		return nil, errs.New(errs.CodeNotFound, "alias not found")
	}
	return map[string]any{"deleted": true}, dbError(res.Error, "delete alias")
}

func (s *Service) Resolve(ctx context.Context, code string, req aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	tid, e := tenant(ctx)
	if e != nil {
		return nil, e
	}
	if e = req.Validate(); e != nil {
		return nil, errs.Validation(e.Error())
	}
	var a Alias
	if e = s.db.WithContext(ctx).Where("code=?", code).First(&a).Error; e != nil {
		return nil, errs.New(errs.CodeNotFound, "alias not found")
	}
	var d Deployment
	if e = s.db.WithContext(ctx).Where("id=? AND status=?", a.DeploymentID, enabled).First(&d).Error; e != nil {
		return nil, errs.New(errs.CodeNotFound, "enabled deployment not found")
	}
	var p Provider
	if e = s.db.WithContext(ctx).Where("id=? AND status=?", d.ProviderID, enabled).First(&p).Error; e != nil {
		return nil, errs.New(errs.CodeNotFound, "enabled provider not found")
	}
	return s.resolveDeployment(ctx, tid, d, p, req)
}

func (s *Service) resolveDeployment(ctx context.Context, tid string, d Deployment, p Provider, req aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	pt, ok := s.types.Get(d.Protocol)
	if !ok || !slices.Contains(p.Protocols, d.Protocol) {
		return nil, errs.New(errs.CodeValidation, "provider protocol is unavailable")
	}
	if aimodel.ModelType(d.ModelType) != req.ModelType {
		return nil, errs.New(errs.CodeValidation, "model type requirement is not satisfied")
	}
	var declared aimodel.Capabilities
	var limits aimodel.Limits
	var config map[string]any
	if json.Unmarshal(d.CapabilitiesJSON, &declared) != nil || json.Unmarshal(d.LimitsJSON, &limits) != nil {
		return nil, errs.New(errs.CodeValidation, "deployment metadata is invalid")
	}
	if e := aimodel.ValidateDeploymentLimits(aimodel.ModelType(d.ModelType), d.Status, limits); e != nil {
		return nil, deploymentLimitsError(e)
	}
	effective := aimodel.Intersect(pt.Capabilities, declared)
	if req.ModelType == aimodel.ModelTypeSpeech || req.ModelType == aimodel.ModelTypeAudio {
		if !slices.Contains(pt.ModelTypes, req.ModelType) {
			return nil, deploymentProtocolError(req.ModelType, p.Protocols, d.Protocol)
		}
		required := aimodel.SpeechRequirements()
		if req.ModelType == aimodel.ModelTypeAudio {
			required = aimodel.AudioRequirements()
		}
		if !aimodel.Satisfies(effective, required) {
			return nil, modelCapabilityError(effective, required)
		}
	}
	if !aimodel.Satisfies(effective, req) {
		return nil, modelCapabilityError(effective, req)
	}
	credential, err := s.credentials.Decrypt(ctx, p.CredentialCiphertext, credentialAAD(tid, p.ID))
	if err != nil {
		return nil, errs.New(errs.CodeValidation, "provider credential cannot be decrypted")
	}
	_ = json.Unmarshal(d.ConfigJSON, &config)
	return &aimodel.ResolvedModel{ProviderID: p.ID, Protocol: d.Protocol, BaseURL: p.BaseURL, Credential: credential, DeploymentID: d.ID, RemoteModelID: d.RemoteModelID, ModelType: aimodel.ModelType(d.ModelType), Capabilities: effective, Limits: limits, Config: config}, nil
}

func modelCapabilityError(have aimodel.Capabilities, req aimodel.CapabilityRequirements) error {
	if containsFeature(req.Features, aimodel.FeatureStreaming) && !containsFeature(have.Features, aimodel.FeatureStreaming) {
		return errs.ValidationKey("ai.model.streaming_not_supported", "model does not support streaming")
	}
	if containsFeature(req.Features, aimodel.FeatureVision) && !containsFeature(have.Features, aimodel.FeatureVision) {
		return errs.ValidationKey("ai.model.vision_not_supported", "model does not support vision")
	}
	return errs.ValidationKey("ai.model.capability_not_supported", "model capability requirement is not satisfied")
}

func containsFeature(items []aimodel.Feature, target aimodel.Feature) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

var _ aimodel.Resolver = (*Service)(nil)
