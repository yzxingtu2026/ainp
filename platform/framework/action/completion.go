package action

import (
	"context"
	"encoding/json"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
)

type CompletionFields struct {
	// Resource promises a top-level audit resource ID and type on every successful invocation.
	Resource bool     `json:"resource" title:"产出资源引用"`
	Input    []string `json:"input,omitempty" title:"输入摘要字段"`
	Output   []string `json:"output,omitempty" title:"输出引用字段"`
}

type Completion struct {
	Input        map[string]json.RawMessage `json:"input"`
	Output       map[string]json.RawMessage `json:"output"`
	ResourceID   string                     `json:"resource_id,omitempty"`
	ResourceType string                     `json:"resource_type,omitempty"`
}

type CompletionHandler func(context.Context, string, Completion) error

func (m Metadata) EmitsCompletion() bool {
	return m.AI != nil && (m.AI.SideEffect == "write" || m.AI.SideEffect == "destructive")
}

// SetCompletionHandler is called during assembly, before serving invocations.
func (r *Registry) SetCompletionHandler(h CompletionHandler) { r.onCompleted = h }

func (r *Registry) completed(ctx context.Context, a Action, input json.RawMessage, output any) {
	ac := auth.MustFromContext(ctx)
	if r.onCompleted == nil || !a.Meta.EmitsCompletion() || !ac.Authenticated || ac.TenantID == "" || auth.NormalizeRealm(ac.Realm) != auth.RealmTenant {
		return
	}
	defer func() {
		if recover() != nil {
			logging.Warn(ctx, "action completion observer panicked", "action_id", a.ID)
		}
	}()
	fields := a.Meta.CompletionFields
	var outputJSON json.RawMessage
	if len(fields.Output) > 0 {
		var err error
		outputJSON, err = json.Marshal(output)
		if err != nil {
			logging.Warn(ctx, "action completion output unavailable", "action_id", a.ID)
		}
	}
	event := Completion{Input: completionScalars(input, fields.Input), Output: completionScalars(outputJSON, fields.Output), ResourceID: ac.AuditResourceID, ResourceType: ac.AuditResourceType}
	if err := r.onCompleted(ctx, a.ID, event); err != nil {
		logging.Warn(ctx, "action completion append failed", "action_id", a.ID)
	}
}

func completionScalars(raw json.RawMessage, fields []string) map[string]json.RawMessage {
	result := map[string]json.RawMessage{}
	if len(fields) == 0 {
		return result
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return result
	}
	for _, key := range fields {
		v := obj[key]
		if len(v) > 0 && len(v) <= 1024 && v[0] != '{' && v[0] != '[' {
			result[key] = v
		}
	}
	return result
}
