package webreader

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

const (
	SettingKey      = "ai.web_search"
	ReadProviderKey = "read_provider"
	ProviderBuiltin = "builtin"
	ProviderAliyun  = "aliyun"
)

// MeteredService lets a caller bind its authorization to the same settings
// snapshot that selects the provider. A plain Service is always local.
type MeteredService interface {
	Service
	RequiresPayment(context.Context) bool
	ReadAuthorized(context.Context, Request, bool) (Result, error)
}

type Router struct {
	settings *setting.Provider
	builtin  Service
	aliyun   *AliyunReader
}

func NewRouter(settings *setting.Provider, builtin Service) *Router {
	return NewRouterWithAliyun(settings, builtin, NewAliyunReader(nil))
}

func NewRouterWithAliyun(settings *setting.Provider, builtin Service, aliyun *AliyunReader) *Router {
	if builtin == nil {
		builtin = New()
	}
	return &Router{settings: settings, builtin: builtin, aliyun: aliyun}
}

func (r *Router) config(ctx context.Context) (paid bool, key string, limit int64) {
	ac := auth.MustFromContext(ctx)
	if r.settings == nil || ac.TenantID == "" {
		return false, "", MaxResponseBytes
	}
	eff, err := r.settings.GetFresh(ctx, ac.TenantID, SettingKey)
	if err != nil {
		return false, "", MaxResponseBytes
	}
	limit = MaxResponseBytes
	if n, ok := eff.Values[ReadMaxResponseMiBKey].(float64); ok && n >= ReadMinMiB && n <= ReadMaxMiB {
		limit = int64(n) << 20
	}
	if eff.Values[ReadProviderKey] != ProviderAliyun {
		return false, "", limit
	}
	for _, field := range eff.Definition.Fields {
		if field.Key == "aliyun_api_key" && field.Type == setting.FieldSecret {
			key, _ = eff.Values[field.Key].(string)
			break
		}
	}
	return true, strings.TrimSpace(key), limit
}

func (r *Router) RequiresPayment(ctx context.Context) bool {
	if r.settings == nil {
		return false
	}
	provider, err := r.settings.FreshSelect(ctx, auth.MustFromContext(ctx).TenantID, SettingKey, ReadProviderKey)
	return err == nil && provider == ProviderAliyun
}

// Read is for trusted callers such as an already authorized paid search.
func (r *Router) Read(ctx context.Context, req Request) (Result, error) {
	return r.ReadAuthorized(ctx, req, true)
}

func (r *Router) ReadAuthorized(ctx context.Context, req Request, authorized bool) (Result, error) {
	ac := auth.MustFromContext(ctx)
	if !ac.Authenticated || ac.Realm != auth.RealmTenant || ac.PrincipalID == "" || ac.TenantID == "" {
		return Result{}, failure("authorization_changed")
	}
	paid, key, limit := r.config(ctx)
	ctx = WithResponseLimit(ctx, limit)
	if !paid {
		return r.builtin.Read(ctx, req)
	}
	if !authorized {
		return Result{}, failure("authorization_changed")
	}
	var upstream *Error
	if key != "" && r.aliyun != nil {
		start := time.Now()
		page, err := r.aliyun.Read(ctx, req, key)
		category := ""
		if errors.As(err, &upstream) {
			category = upstream.Category
		}
		fallback := err != nil && ctx.Err() == nil && !localRejection(err)
		logging.Info(ctx, "web reading provider finished", "provider", ProviderAliyun, "duration_ms", time.Since(start).Milliseconds(), "error_category", category, "fallback", page.Fallback || fallback)
		if !fallback {
			return page, err
		}
	}
	page, err := r.builtin.Read(ctx, req)
	if err != nil {
		if upstream != nil {
			return Result{}, upstream
		}
		return Result{}, err
	}
	page.Fallback = true
	page.Warning += " Alibaba Cloud ReadPage unavailable; used the built-in reader."
	return page, nil
}

var _ MeteredService = (*Router)(nil)
