package auth

import "context"

type Realm string

const (
	RealmTenant   Realm = "tenant"
	RealmPlatform Realm = "platform"
)

func (r Realm) Valid() bool { return r == RealmTenant || r == RealmPlatform }

func NormalizeRealm(r Realm) Realm {
	if r == "" {
		return RealmTenant
	}
	return r
}

type contextKey struct{}

type Context struct {
	ActionScope       []string // Server-resolved Action IDs, nil for unscoped legacy callers.
	OnBehalfOf        string
	RequestID         string
	TraceID           string
	TenantID          string
	Realm             Realm
	PrincipalID       string
	Principal         PrincipalRef
	Audience          string
	ClientSurface     string
	OrgID             string
	DeptID            string
	Roles             []string
	Permissions       []string
	SessionID         string
	AuthVersion       uint64
	Client            string
	MCPClientID       string // 可信 MCP OAuth 适配器注入；仅用于授权关联与审计。
	MCPGrantID        string // 可信 MCP OAuth 适配器注入；仅用于授权关联与审计。
	WorkflowRunID     string // Trusted workflow execution marker. TraceID links node audits to this run.
	WorkflowNodeRunID string // Trusted node execution that may dispatch its own sandbox job.
	WorkflowDepth     int
	AgentRunID        string // 可信 Agent Runtime 注入；用于审计关联，不参与授权。
	ToolInvocationID  string // 可信 Tool Runtime 注入；用于审计关联，不参与授权。
	Language          string // 由 Accept-Language 中间件协商；空表示未设置
	IsSystemOperator  bool
	Authenticated     bool
	IdempotencyKey    string // 从 Idempotency-Key 请求头提取
	AuditResourceType string
	AuditResourceID   string
	AuditSummary      string
}

// SetAuditResource identifies the business resource handled by this invocation.
func (c *Context) SetAuditResource(resourceType, id string) {
	c.AuditResourceType, c.AuditResourceID = resourceType, id
}

func WithContext(ctx context.Context, ac *Context) context.Context {
	return context.WithValue(ctx, contextKey{}, ac)
}

func FromContext(ctx context.Context) (*Context, bool) {
	ac, ok := ctx.Value(contextKey{}).(*Context)
	return ac, ok
}

func MustFromContext(ctx context.Context) *Context {
	ac, ok := FromContext(ctx)
	if !ok || ac == nil {
		return &Context{}
	}
	return ac
}

func (c *Context) HasPermission(code string) bool {
	if c == nil {
		return false
	}
	for _, p := range c.Permissions {
		if p == code || p == "*" {
			return true
		}
	}
	return false
}
