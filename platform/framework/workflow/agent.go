package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
)

const AgentCustom = "custom"
const AgentReference = "reference"

// ErrRunCancelled is returned by Refresh when the parent workflow has persisted cancellation.
var ErrRunCancelled = errors.New("工作流已取消")

var ErrAgentReferences = errors.New("references：素材不可用、格式不符或超出解析限制，请检查版本并减少素材")

type AgentCatalog struct {
	Knowledge []KnowledgeOption                `json:"knowledge,omitempty" title:"可用知识库"`
	Models    []aimodelruntime.ChatModelOption `json:"models" title:"语言模型"`
	Releases  []AgentRelease                   `json:"releases" title:"可见发布版本"`
	Tools     []AgentTool                      `json:"tools" title:"可用工具"`
}
type AgentRelease struct {
	AgentID    string            `json:"-"`
	ModelAlias string            `json:"-"`
	MaxImages  int               `json:"max_images" title:"可用图片数"`
	Knowledge  []KnowledgeOption `json:"knowledge,omitempty" title:"可用知识库"`
	Code       string            `json:"code" title:"智能体编码"`
	Name       string            `json:"name" title:"名称"`
	Version    int               `json:"version" title:"版本号"`
}
type AgentTool struct {
	Key   string `json:"key" title:"工具名称"`
	Title string `json:"title" title:"显示名称"`
}

// Only Message, References and ModelAlias can come from the untrusted binding layer.
// Refresh reloads the workflow principals before a tool is projected or used.
type AgentRequest struct {
	Config     AgentConfig
	References []MediaRef `json:"-"`
	Message    string
	ModelAlias string
	Refresh    func(context.Context) (*auth.Context, error)
}

func ReadAgent(n Node) (AgentConfig, error) {
	var c AgentConfig
	raw, err := json.Marshal(n.Config)
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return c, errors.New("智能体配置字段类型无效")
	}
	seenCodes := map[string]bool{}
	for _, code := range c.KnowledgeCodes {
		if !logicalID.MatchString(code) || seenCodes[code] || uuidValue.MatchString(code) {
			return c, errors.New("knowledge_codes：请重新选择有效且不重复的知识库")
		}
		seenCodes[code] = true
	}
	if err := c.validateOutput(); err != nil {
		return c, &BindingError{Field: "output_schema", Cause: err}
	}
	if c.Arguments == nil {
		c.Arguments = &agentArguments{}
	}
	if expression.MatchString(c.SystemPrompt) {
		return c, errors.New("system_prompt：系统提示词只能填写固定文本，请在用户消息中绑定变量")
	}
	if c.Mode != "" && c.Mode != AgentCustom && c.Mode != AgentReference {
		return c, errors.New("mode：智能体模式无效")
	}
	if c.TimeoutSeconds < 0 || int64(c.TimeoutSeconds) > int64((1<<63-1)/time.Second) || c.Mode == "" && c.TimeoutSeconds > 600 {
		return c, errors.New("timeout_seconds：超时设置无效")
	}
	if _, set := n.Config["timeout_seconds"]; set && c.TimeoutSeconds == 0 {
		return c, errors.New("timeout_seconds：请填写正整数或清空")
	}
	if c.Mode == "" && c.TimeoutSeconds == 0 {
		c.TimeoutSeconds = 120
	}
	for key, path := range c.Mapping {
		if (key != "references" && key != "message" && (key != "model_alias" || c.Mode != AgentCustom)) || path == "" {
			return c, &BindingError{Field: "mapping." + key, Cause: fmt.Errorf("mapping：当前 mode=%q；仅允许非空 references、message 绑定，model_alias 仅 mode=custom 允许；自定义模式可在 arguments.model_alias 设置固定别名", c.Mode)}
		}
	}
	if c.Mode == AgentCustom {
		for _, key := range []string{"agent_code", "agent_version", "message_template", "reference_tools"} {
			if _, exists := n.Config[key]; exists {
				return c, errors.New("自定义智能体不能包含引用版本字段")
			}
		}
		alias := c.Arguments.ModelAlias
		if c.Mapping["model_alias"] == "" && expression.MatchString(alias) && expression.FindString(alias) != alias {
			return c, errors.New("model_alias：请绑定完整模型别名，不能拼接文本")
		}
	} else {
		if c.AgentCode == "" || c.AgentVersion < 1 {
			return c, errors.New("agent_version：请选择已发布的智能体版本")
		}
		for _, key := range []string{"tools", "temperature", "top_p", "max_output_tokens", "reasoning_effort"} {
			if _, exists := n.Config[key]; exists {
				return c, errors.New("引用智能体不允许覆盖模型参数和工具")
			}
		}
		args, _ := n.Config["arguments"].(map[string]any)
		if _, exists := args["model_alias"]; exists {
			return c, errors.New("model_alias：引用智能体继承发布版本的模型")
		}
	}
	return c, nil
}

func (c AgentConfig) DynamicAlias() bool {
	return c.Mapping["model_alias"] != "" || c.Arguments != nil && expression.MatchString(c.Arguments.ModelAlias)
}

// Context inherits cancellation and infrastructure deadlines even when the node has no business deadline.
func (c AgentConfig) Context(ctx context.Context, started time.Time) (context.Context, context.CancelFunc) {
	if c.TimeoutSeconds == 0 {
		return context.WithCancel(ctx)
	}
	return context.WithDeadline(ctx, started.Add(time.Duration(c.TimeoutSeconds)*time.Second))
}

func (c AgentConfig) Request(raw json.RawMessage) (AgentRequest, error) {
	req := AgentRequest{Config: c}
	var args struct {
		References []MediaRef      `json:"references"`
		Message    json.RawMessage `json:"message"`
		Alias      string          `json:"model_alias"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return req, errors.New("model_alias：需要字符串类型的模型别名")
	}
	if len(args.References) > MaxAgentAttachments {
		return req, errors.New("references：图片与文档合计最多 4 个，请减少素材")
	}
	for _, ref := range args.References {
		if !uuidValue.MatchString(ref.AttachmentID) || !sha256Value.MatchString(ref.Revision) || !validAgentFormat(ref.MediaType, ref.MIME) {
			return req, errors.New("references：素材版本或格式无效")
		}
	}
	req.References = args.References
	if c.Mode == AgentCustom {
		if strings.TrimSpace(args.Alias) == "" || strings.TrimSpace(args.Alias) != args.Alias || (!c.DynamicAlias() && args.Alias != c.Arguments.ModelAlias) {
			return req, errors.New("model_alias：请选择或绑定有效的语言模型")
		}
		req.ModelAlias = args.Alias
	}
	if len(args.Message) > 0 && string(args.Message) != "null" {
		if args.Message[0] == '"' {
			if err := json.Unmarshal(args.Message, &req.Message); err != nil {
				return req, err
			}
		} else {
			req.Message = string(args.Message)
		}
	}
	if strings.TrimSpace(req.Message) == "" {
		return req, errors.New("message：智能体节点缺少用户消息")
	}
	if c.MessageTemplate != "" {
		req.Message = strings.ReplaceAll(c.MessageTemplate, "{{message}}", req.Message)
	}
	return req, nil
}

// ToolExpiry bounds grants independently of the optional business deadline.
// Refresh on every projection/load. The workflow Job is still authoritative.
func ToolExpiry(ctx context.Context, now time.Time) time.Time {
	expiry := now.Add(30 * time.Minute)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(expiry) {
		return deadline
	}
	return expiry
}

func (r AgentRequest) ModelRequest(base, alias string, options aimodelruntime.ChatOptions, maxOutput int64, runID string) aimodelruntime.GenerateRequest {
	if r.Config.SystemPrompt != "" {
		if base != "" {
			base += "\n\n"
		}
		base += r.Config.SystemPrompt
	}
	if options.MaxOutputTokens != nil {
		maxOutput = *options.MaxOutputTokens
	}
	req := aimodelruntime.GenerateRequest{ModelAlias: alias, Instructions: base, Temperature: options.Temperature, TopP: options.TopP, ReasoningEffort: options.ReasoningEffort, MaxOutputTokens: &maxOutput, TimeoutMS: 300000,
		Messages: []aimodelruntime.Message{agentText(r.Message)}, Metadata: map[string]string{"agent_run_id": runID}}
	for _, ref := range r.References {
		part := aimodelruntime.ContentPart{AttachmentRevision: ref.Revision}
		if ref.MediaType == "image" {
			part.Type, part.ImageAttachmentID, part.ImageDetail = aimodelruntime.PartInputImage, ref.AttachmentID, aimodelruntime.ImageDetailAuto
		} else {
			part.Type, part.FileAttachmentID = aimodelruntime.PartInputFile, ref.AttachmentID
		}
		req.Messages[0].Content = append(req.Messages[0].Content, part)
	}
	if r.Config.OutputMode == AgentStructured {
		raw, _ := json.Marshal(r.Config.OutputSchema)
		req.StructuredOutput = &aimodelruntime.StructuredOutput{Name: "workflow_result", Schema: raw, Strict: true}
		req.Instructions += "\n\n最终回答只返回符合以下 JSON Schema 的 JSON 对象，不要解释或使用代码围栏。所有字段必填，不允许额外字段或 null。\n" + string(raw)
	}
	return req
}

func agentText(text string) aimodelruntime.Message {
	return aimodelruntime.Message{Role: aimodelruntime.RoleUser, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: text}}}
}

// Keep the original task and Eino's last condensed working state. Both are
// user data. Never put a model-generated summary in the instruction prefix.
func ApplyAgentSummary(req *aimodelruntime.GenerateRequest, summary string) error {
	if len(req.Messages) == 0 || strings.TrimSpace(summary) == "" {
		return errors.New("智能体上下文压缩结果为空")
	}
	req.Messages = []aimodelruntime.Message{req.Messages[0], agentText(summary)}
	return nil
}
