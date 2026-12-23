package workflow

import (
	"encoding/json"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
)

type actionConfig struct {
	Mapping           map[string]string `json:"mapping,omitempty" title:"字段映射"`
	WaiveConfirmation bool              `json:"waive_confirmation,omitempty" title:"工作流内免确认"`
	TimeoutSeconds    int               `json:"timeout_seconds,omitempty" validate:"omitempty,min=1,max=600" title:"节点超时秒数"`
	Retries           int               `json:"retries,omitempty" validate:"omitempty,min=0,max=5" title:"节点重试次数"`
	ActionID          string            `json:"action_id" validate:"required" title:"动作标识"`
	Arguments         map[string]any    `json:"arguments,omitempty" title:"输入参数"`
}
type connectorConfig struct {
	ConnectorCode     string            `json:"connector_code" validate:"required" title:"连接器编码"`
	Capability        string            `json:"capability" validate:"required" title:"能力名称"`
	Fingerprint       string            `json:"fingerprint" validate:"required" title:"能力签名"`
	Arguments         map[string]any    `json:"arguments,omitempty" title:"输入参数"`
	Mapping           map[string]string `json:"mapping,omitempty" title:"字段映射"`
	WaiveConfirmation bool              `json:"waive_confirmation,omitempty" title:"允许工作流执行外部调用"`
}
type ActionEventConfig struct {
	Filters       map[string]json.RawMessage `json:"filters,omitempty" validate:"omitempty,max=32" title:"字段相等条件"`
	Mapping       map[string]string          `json:"mapping,omitempty" validate:"omitempty,max=64" title:"运行输入映射"`
	AllowWorkflow bool                       `json:"allow_workflow,omitempty" validate:"omitempty" title:"允许工作流内动作触发"`
	ActionID      string                     `json:"action_id" validate:"required" title:"来源动作标识"`
}
type scriptConfig struct {
	Language       string            `json:"language" validate:"required,oneof=node python" title:"脚本语言"`
	Source         string            `json:"source" validate:"required,max=65536" title:"脚本源码"`
	RunnerName     string            `json:"runner_name,omitempty" title:"运行器名称" titleKey:"workflow.node.script.runner_name"`
	Labels         []string          `json:"labels,omitempty" validate:"max=32,dive,required,max=64" title:"运行器标签" titleKey:"workflow.node.script.labels" description:"同一在线运行器须满足全部标签，区分大小写。留空不限标签。" descriptionKey:"workflow.node.script.labels_hint"`
	Arguments      map[string]any    `json:"arguments,omitempty" title:"脚本入参" titleKey:"workflow.node.script.arguments" description:"支持字面值和工作流模板，同名映射优先。" descriptionKey:"workflow.node.script.arguments_hint"`
	OutputSchema   map[string]any    `json:"output_schema,omitempty" title:"输出结构" titleKey:"workflow.node.script.output_schema" description:"可选的对象 JSON Schema。" descriptionKey:"workflow.node.script.output_hint"`
	Mapping        map[string]string `json:"mapping,omitempty" title:"字段映射"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty" validate:"omitempty,min=1,max=3600" title:"执行超时秒数"`
}

const endConfigSchema = `{
	"type":"object",
	"properties":{"mapping":{"title":"输出字段映射","type":"object","additionalProperties":{"type":"string"}}},
	"additionalProperties":false
}`

// The catalog exposes both representations so published versions remain executable.
const branchConfigSchema = `{
  "type":"object","additionalProperties":false,
  "oneOf":[{"required":["condition"],"not":{"anyOf":[{"required":["rules"]},{"required":["match"]}]}},{"required":["rules"],"not":{"required":["condition"]}}],
  "properties":{
    "condition":{"title":"布尔条件路径","type":"string"},
    "match":{"title":"组合方式","type":"string","enum":["all","any"],"default":"all"},
    "rules":{"title":"条件列表","type":"array","minItems":1,"maxItems":16,"items":{
      "type":"object","additionalProperties":false,"required":["left","operator"],
      "properties":{
        "left":{"title":"变量路径","type":"string"},
        "operator":{"title":"运算符","enum":["eq","ne","empty","not_empty","gt","gte","lt","lte","contains","not_contains","starts_with","ends_with","is_true","is_false"]},
        "right":{"title":"比较值","oneOf":[{"type":["null","string","boolean","number"]},{"type":"object","properties":{"path":{"title":"引用路径","type":"string"}},"required":["path"],"additionalProperties":false}]}
      },
      "if":{"properties":{"operator":{"title":"运算符","enum":["empty","not_empty","is_true","is_false"]}}},
      "then":{"not":{"required":["right"]}},"else":{"required":["right"]}
    }}
  }
}`

func RegisterBuiltins(r *Registry) error {
	nodes := []NodeType{
		{ID: "connector.call", Title: "调用连接器", Category: "connector", ConfigSchema: action.SchemaFor[connectorConfig]()},
		{ID: "agent", Title: "智能体", Category: "action", ConfigSchema: agentConfigSchema(), OutputSchema: action.SchemaFor[AgentOutput]()},
		{ID: "script", Title: "沙箱脚本", Description: "Python 用 from ainp_io import arguments, input, emit，Node 用 const { arguments: args, input, emit } = require('ainp_io')。arguments 和 input 均为 AINP_INPUT_JSON 解析的入参对象。arguments 支持 ${$input/a}、${$nodes/id/b} 和文本插值，同名 mapping 优先。emit(obj) 向 stdout 写一次 JSON，回执上限 8 KiB。可选 output_schema 声明对象结构，校验失败则节点失败，下游直接取 $nodes/id/字段。", Category: "action", ConfigSchema: sandboxrunner.WithLabelLimits(action.SchemaFor[scriptConfig]())},
		{ID: "action", Title: "执行动作", Category: "action", ConfigSchema: action.SchemaFor[actionConfig]()},
		{ID: "trigger.manual", Title: "手动触发", Category: "trigger", ConfigSchema: action.SchemaFor[manualConfig]()},
		{ID: "trigger.action_event", Title: "动作事件", Category: "trigger", ConfigSchema: action.SchemaFor[ActionEventConfig]()},
		{ID: "aggregate", Title: "变量聚合", Category: "control", ConfigSchema: json.RawMessage(aggregateSchema)},
		{ID: "iteration", Title: "逐项迭代", Category: "control", ConfigSchema: json.RawMessage(iterationSchema)},
		{ID: "iteration.break", Title: "终止循环", Category: "control", ConfigSchema: action.SchemaFor[struct{}]()},
		{ID: "iteration.continue", Title: "继续循环", Category: "control", ConfigSchema: action.SchemaFor[struct{}]()},
		{ID: "iteration.set_variable", Title: "设置变量", Category: "control", ConfigSchema: json.RawMessage(setVariableSchema), OutputSchema: json.RawMessage(`{"type":"object","properties":{"value":{},"before_summary":{"type":"string"},"after_summary":{"type":"string"}}}`)},
		{ID: "end", Title: "结束输出", Category: "control", ConfigSchema: json.RawMessage(endConfigSchema)},
		{ID: "branch", Title: "条件分支", Category: "control", ConfigSchema: json.RawMessage(branchConfigSchema)},
	}
	for _, k := range mediaKinds {
		nodes = append(nodes, NodeType{ID: k.NodeType, Title: k.Title, Category: "action", MediaKind: string(k.ID), ConfigSchema: k.ConfigSchema(), OutputSchema: k.OutputSchema()})
	}
	for _, n := range nodes {
		n.TitleKey = "workflow.node." + n.ID + ".title"
		n.DescriptionKey = "workflow.node." + n.ID + ".description"
		n.ExecutorRef = n.ID
		if n.OutputSchema == nil {
			n.OutputSchema = action.SchemaFor[map[string]any]()
		}
		if err := r.register(n, Extension{}); err != nil {
			return err
		}
	}
	return r.register(httpType(), Extension{})
}
