package middleware

import (
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/diagnostic"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/response"
)

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := c.GetHeader("X-Request-ID")
		if rid == "" {
			rid = uuid.NewString()
		}
		c.Set("request_id", rid)
		c.Writer.Header().Set("X-Request-ID", rid)

		ac := &auth.Context{
			RequestID: rid,
			TraceID:   rid,
			Client:    "web",
			Realm:     auth.RealmTenant,
		}
		if existing, ok := auth.FromContext(c.Request.Context()); ok && existing != nil {
			*ac = *existing
			ac.RequestID = rid
			if ac.TraceID == "" {
				ac.TraceID = rid
			}
		}
		ctx := auth.WithContext(c.Request.Context(), ac)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func Recover() gin.HandlerFunc {
	return gin.CustomRecovery(func(c *gin.Context, recovered any) {
		err := diagnostic.New(diagnostic.Panic, "http.panic", "request panicked", fmt.Errorf("%v", recovered), nil)
		logging.Error(c.Request.Context(), "http request panic", err,
			"method", c.Request.Method, "route", c.FullPath(), "error_category", diagnostic.Panic,
			"error_stage", "http.panic", "safe_summary", "request panicked", "stack", string(debug.Stack()))
		response.Fail(c, errs.Wrap(errs.CodeInternal, "panic", err))
		c.Abort()
	})
}

func RequestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		attrs := []any{"method", c.Request.Method, "route", c.FullPath(), "status", c.Writer.Status(), "duration_ms", time.Since(started).Milliseconds()}
		attrs = append(attrs, "ok", len(c.Errors) == 0 && c.Writer.Status() < http.StatusInternalServerError)
		logging.Info(c.Request.Context(), "http request finished", attrs...)
	}
}

func CORS(surfaces *auth.ClientSurfaceRegistry) gin.HandlerFunc {
	return func(c *gin.Context) {
		if surfaces == nil {
			c.Next()
			return
		}
		surface, ok := surfaces.ResolvePath(c.Request.URL.Path)
		if !ok || surface.RefreshTransport != auth.RefreshTransportCookie {
			c.Next()
			return
		}
		origin := strings.TrimSpace(c.GetHeader("Origin"))
		if origin == "" {
			c.Next()
			return
		}
		if !surface.AllowsOrigin(origin) {
			response.Fail(c, errs.NewKey(errs.CodeForbidden, "auth.cookie_origin_invalid", "untrusted request origin"))
			c.Abort()
			return
		}
		header := c.Writer.Header()
		header.Set("Access-Control-Allow-Origin", origin)
		header.Set("Access-Control-Allow-Credentials", "true")
		header.Add("Vary", "Origin")
		if c.Request.Method == http.MethodOptions {
			header.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept-Language, Idempotency-Key, X-CSRF-Token, X-Request-ID")
			header.Set("Access-Control-Max-Age", "600")
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// AcceptLanguage 解析 Accept-Language 请求头，将协商后的语言写入 AuthContext.Language。
// 支持值：zh-CN、zh、en；其他值回退到 i18n.DefaultLang()。
func AcceptLanguage() gin.HandlerFunc {
	return func(c *gin.Context) {
		lang := negotiateLang(c.GetHeader("Accept-Language"))
		ac := auth.MustFromContext(c.Request.Context())
		ac.Language = lang
		ctx := auth.WithContext(c.Request.Context(), ac)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// negotiateLang 从 Accept-Language 头中协商出支持的语言。
// 目前仅支持 zh-CN / zh → zh-CN，其他均回退为默认语言。
func negotiateLang(header string) string {
	if header == "" {
		return i18n.DefaultLang()
	}
	// 解析形如 "zh-CN,zh;q=0.9,en;q=0.8"
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		tag = strings.ToLower(tag)
		switch tag {
		case "zh-cn", "zh":
			return i18n.LangZhCN
		case "en", "en-us", "en-gb":
			return i18n.LangEn
		}
	}
	return i18n.DefaultLang()
}

// SetupGate 未安装时仅放行 setup / healthz 路径，其他请求返回 503。
// 已安装后透传所有请求。传入 *bool 指针以便安装完成后动态感知状态变化。
func SetupGate(installed *bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if installed != nil && *installed {
			c.Next()
			return
		}
		path := c.Request.URL.Path
		// 白名单：healthz 和 setup 系列接口
		if path == "/healthz" || strings.HasPrefix(path, "/api/v1/setup/") {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"code":    errs.CodeSetupRequired,
			"message": "system not installed, please complete setup wizard",
		})
	}
}

// IdempotencyKey 从 Idempotency-Key 请求头提取幂等键并写入 AuthContext。
func IdempotencyKey() gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader("Idempotency-Key")
		if key != "" {
			ac := auth.MustFromContext(c.Request.Context())
			ac.IdempotencyKey = key
			ctx := auth.WithContext(c.Request.Context(), ac)
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
}

type AuthOptions struct {
	Tokens               *auth.TokenService
	Authorization        auth.AuthorizationProvider
	ClientSurfaces       *auth.ClientSurfaceRegistry
	DedicatedBearerPaths []string
	DevTokenEnabled      bool
}

// Auth 解析 Authorization：正式 JWT 优先；dev: 桩仅在开关开启时可用。
func Auth(opts AuthOptions) gin.HandlerFunc {
	return func(c *gin.Context) {
		for _, path := range opts.DedicatedBearerPaths {
			if c.Request.URL.Path == path {
				c.Next()
				return
			}
		}

		ac := auth.MustFromContext(c.Request.Context())
		var surface auth.ClientSurface
		surfaceOK := false
		if opts.ClientSurfaces != nil {
			surface, surfaceOK = opts.ClientSurfaces.ResolvePath(c.Request.URL.Path)
		} else {
			surface, surfaceOK = auth.BuiltinTenantConsoleSurface(), true
		}
		if surfaceOK {
			ac.Audience, ac.ClientSurface = surface.Audience, surface.ID
			c.Request = c.Request.WithContext(auth.WithContext(c.Request.Context(), ac))
		}
		header := c.GetHeader("Authorization")
		if header == "" || !strings.HasPrefix(header, "Bearer ") {
			c.Next()
			return
		}
		token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
		if token == "" {
			c.Next()
			return
		}

		if !surfaceOK {
			response.Fail(c, errs.NewKey(errs.CodeUnauthorized, "common.unauthorized", "unknown client surface"))
			c.Abort()
			return
		}

		// 正式 JWT（非 dev: 前缀）
		if !strings.HasPrefix(token, "dev:") {
			if opts.Tokens == nil || opts.Authorization == nil {
				c.Next()
				return
			}
			claims, err := opts.Tokens.ParseFor(token, surface.Audience)
			if err != nil {
				// 解析失败可能是附件 transfer token（不同 audience），交由后续专用校验。
				if opts.Tokens.LooksLikeSessionToken(token) {
					response.Fail(c, errs.NewKey(errs.CodeUnauthorized, "common.unauthorized", "invalid session token"))
					c.Abort()
					return
				}
				c.Next()
				return
			}
			if claims.ClientSurface != surface.ID || !surface.AllowsKind(claims.PrincipalKind) {
				response.Fail(c, errs.NewKey(errs.CodeUnauthorized, "common.unauthorized", "token client surface mismatch"))
				c.Abort()
				return
			}
			if claims.UsedLegacyID {
				logging.Warn(c.Request.Context(), "identity compatibility token used", "compatibility_kind", "jwt_uid", "tenant_id", claims.TenantID)
			}
			snapshot, err := opts.Authorization.LoadAuthorization(c.Request.Context(), auth.AuthorizationRequest{
				Run: claims.Run, TenantID: claims.TenantID, Principal: auth.PrincipalRef{Kind: claims.PrincipalKind, ID: claims.PrincipalID}, PrincipalID: claims.PrincipalID, SessionID: claims.SessionID, Realm: claims.Realm, AuthVersion: claims.AuthVersion, Audience: surface.Audience, ClientSurface: surface.ID,
			})
			if err != nil || snapshot == nil ||
				snapshot.TenantID != claims.TenantID || snapshot.PrincipalID != claims.PrincipalID || snapshot.SessionID != claims.SessionID || snapshot.AuthVersion != claims.AuthVersion {
				// A signed, live job whose trigger lost authorization is forbidden.
				// Session credentials and inactive jobs retain their 401 semantics.
				if claims.PrincipalKind == auth.PrincipalKindRun && err == auth.ErrAuthorizationStale {
					response.Fail(c, errs.New(errs.CodeForbidden, "run authorization changed"))
					c.Abort()
					return
				}
				if sessionPolicyError, ok := publicSessionPolicyError(err); ok {
					response.Fail(c, sessionPolicyError)
					c.Abort()
					return
				}
				// 会话 JWT 已验签但授权版本失效/不匹配：直接 401，避免匿名继续打到受保护 Action。
				response.Fail(c, errs.NewKey(errs.CodeUnauthorized, "common.unauthorized", "unauthorized"))
				c.Abort()
				return
			}
			if !snapshot.Principal.Valid() {
				snapshot.Principal = auth.PrincipalRef{Kind: claims.PrincipalKind, ID: snapshot.PrincipalID}
			}
			if snapshot.Principal != (auth.PrincipalRef{Kind: claims.PrincipalKind, ID: claims.PrincipalID}) ||
				(snapshot.Audience != "" && snapshot.Audience != surface.Audience) ||
				(snapshot.ClientSurface != "" && snapshot.ClientSurface != surface.ID) {
				response.Fail(c, errs.NewKey(errs.CodeUnauthorized, "common.unauthorized", "authorization surface mismatch"))
				c.Abort()
				return
			}
			ac.TenantID = snapshot.TenantID
			ac.Realm = claims.Realm
			ac.PrincipalID = snapshot.PrincipalID
			ac.Principal = snapshot.Principal
			ac.Audience = surface.Audience
			ac.ClientSurface = surface.ID
			ac.SessionID = snapshot.SessionID
			ac.AuthVersion = snapshot.AuthVersion
			ac.OrgID = snapshot.OrgID
			ac.DeptID = snapshot.DeptID
			ac.Roles = append([]string(nil), snapshot.Roles...)
			ac.Permissions = append([]string(nil), snapshot.Permissions...)
			ac.Authenticated = true
			ac.Client = "web"
			if claims.PrincipalKind == auth.PrincipalKindRun {
				ac.ActionScope = snapshot.ActionScope
				ac.OnBehalfOf = claims.Run.Owner.ID
				ac.Client = claims.Run.Type
				if ac.Client == auth.WorkflowRun {
					ac.WorkflowRunID, ac.WorkflowDepth = claims.Subject, snapshot.WorkflowDepth
				} else {
					ac.AgentRunID, ac.ToolInvocationID = claims.Subject, claims.Run.StepID
				}
			}
			ctx := auth.WithContext(c.Request.Context(), ac)
			c.Request = c.Request.WithContext(ctx)
			c.Next()
			return
		}

		// 开发桩：Bearer dev:<tenant_id>:<principal_id>:<perm1,perm2>
		if !opts.DevTokenEnabled {
			c.Next()
			return
		}
		if !surface.AllowsKind(auth.PrincipalKindAccount) {
			response.Fail(c, errs.NewKey(errs.CodeUnauthorized, "common.unauthorized", "dev token principal kind mismatch"))
			c.Abort()
			return
		}
		parts := strings.Split(token, ":")
		if len(parts) < 3 {
			c.Next()
			return
		}
		tenantID := parts[1]
		userID := parts[2]
		var perms []string
		if len(parts) >= 4 && parts[3] != "" {
			perms = strings.Split(parts[3], ",")
		}
		ac.TenantID = tenantID
		ac.Realm = auth.RealmTenant
		ac.PrincipalID = userID
		ac.Principal = auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: userID}
		ac.Audience = surface.Audience
		ac.ClientSurface = surface.ID
		ac.Permissions = perms
		ac.Authenticated = true
		ac.Client = "web"
		ctx := auth.WithContext(c.Request.Context(), ac)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func publicSessionPolicyError(err error) (*errs.AppError, bool) {
	ae, ok := errs.AsAppError(err)
	if !ok || ae.Code != errs.CodeUnauthorized {
		return nil, false
	}
	switch ae.Key() {
	case "auth.session_idle_expired", "auth.session_absolute_expired", "auth.session_overflow_revoked":
		return ae, true
	default:
		return nil, false
	}
}
