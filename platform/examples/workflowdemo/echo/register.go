package echo

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type echoInput struct {
	Text string `json:"text" validate:"required" title:"输入文本" description:"Text to echo."`
}
type echoOutput struct {
	Message string `json:"message" title:"回显内容" description:"Echoed text."`
}
type transformConfig struct {
	Prefix  string            `json:"prefix" title:"文本前缀"`
	Mapping map[string]string `json:"mapping,omitempty" title:"输入映射"`
}

func Register(a *app.App, owner string) error {
	if err := a.RegisterCapability(capability.Capability{ID: owner, Name: "文本演示", Module: owner}); err != nil {
		return err
	}
	const echo = "demo.echo_text"
	if err := a.RegisterAction(action.Action{
		ID: echo, Meta: action.Metadata{Capability: owner, Name: "回显文本", AI: &action.AIMeta{
			ExclusionReason: action.AIExcludePendingSafetyReview, Risk: "low", SideEffect: "read",
			InputSchema: action.InputSchemaFor[echoInput](), OutputSchema: action.SchemaFor[echoOutput](),
		}},
		Handler: action.JSON(func(_ context.Context, in echoInput) (any, error) { return echoOutput{Message: in.Text}, nil }),
	}); err != nil {
		return err
	}
	return a.WorkflowNodes.RegisterExtension(owner, workflow.NodeType{
		ID: "demo.echo_transform", Title: "前缀变换", ConfigSchema: action.SchemaFor[transformConfig](), OutputSchema: action.SchemaFor[echoOutput](),
	}, workflow.Extension{ActionID: echo, Execute: transform})
}

func transform(_ context.Context, n workflow.Node, input json.RawMessage, invoke workflow.InvokeAction) (json.RawMessage, error) {
	var in echoInput
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	prefix, _ := n.Config["prefix"].(string)
	in.Text = prefix + strings.TrimSpace(in.Text)
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	return invoke(raw)
}
