package workflow

import "github.com/yzxingtu2026/ainp/platform/framework/action"

type actionConfig struct {
	ActionID  string         `json:"action_id" validate:"required" title:"动作标识"`
	Arguments map[string]any `json:"arguments,omitempty" title:"输入参数"`
}
type eventConfig struct {
	ActionID string `json:"action_id" validate:"required" title:"来源动作标识"`
}
type branchConfig struct {
	Condition string `json:"condition" validate:"required" title:"分支条件"`
}

func RegisterBuiltins(r *Registry) error {
	for _, n := range []NodeType{
		{ID: "action", Title: "执行动作", Category: "action", ConfigSchema: action.SchemaFor[actionConfig]()},
		{ID: "trigger.manual", Title: "手动触发", Category: "trigger", ConfigSchema: action.SchemaFor[struct{}]()},
		{ID: "trigger.action_event", Title: "动作事件", Category: "trigger", ConfigSchema: action.SchemaFor[eventConfig]()},
		{ID: "branch", Title: "条件分支", Category: "control", ConfigSchema: action.SchemaFor[branchConfig]()},
	} {
		n.TitleKey = "workflow.node." + n.ID + ".title"
		n.ExecutorRef = n.ID
		n.OutputSchema = action.SchemaFor[map[string]any]()
		if err := r.Register(n); err != nil {
			return err
		}
	}
	return nil
}
