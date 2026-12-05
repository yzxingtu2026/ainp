package einoadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
)

// MetaToolGateway keeps discovery and activation inside the governed ToolScope.
// A search result is only a candidate; Load is the sole activation path.
type MetaToolGateway interface {
	Search(context.Context, aitool.MetaSearchInput) (any, error)
	Load(context.Context, aitool.MetaLoadInput) (any, error)
}

// MetaTool exposes the existing discovery contract to Eino without copying its
// catalog or search algorithm into the adapter.
type MetaTool struct {
	ID          string
	ModelName   string
	Description string
	InputSchema json.RawMessage
	Gateway     MetaToolGateway
}

var _ tool.InvokableTool = (*MetaTool)(nil)

func (t *MetaTool) Info(context.Context) (*schema.ToolInfo, error) {
	if t == nil || t.Gateway == nil || (t.ID != "meta:tool.search" && t.ID != "meta:tool.load") || t.ModelName == "" {
		return nil, fmt.Errorf("governed meta tool is not configured")
	}
	var parameters jsonschema.Schema
	if err := json.Unmarshal(t.InputSchema, &parameters); err != nil {
		return nil, fmt.Errorf("invalid meta tool schema: %w", err)
	}
	return &schema.ToolInfo{Name: t.ModelName, Desc: t.Description, ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&parameters)}, nil
}

func (t *MetaTool) InvokableRun(ctx context.Context, arguments string, _ ...tool.Option) (string, error) {
	if _, err := t.Info(ctx); err != nil {
		return "", err
	}
	if len(arguments) == 0 || arguments[0] != '{' || !json.Valid([]byte(arguments)) {
		return "", fmt.Errorf("meta tool arguments must be a JSON object")
	}
	var value any
	var err error
	switch t.ID {
	case "meta:tool.search":
		var input aitool.MetaSearchInput
		if err = json.Unmarshal([]byte(arguments), &input); err == nil {
			if strings.TrimSpace(input.Query) == "" {
				return "", fmt.Errorf("search query is required")
			}
			value, err = t.Gateway.Search(ctx, input)
		}
	case "meta:tool.load":
		var input aitool.MetaLoadInput
		if err = json.Unmarshal([]byte(arguments), &input); err == nil {
			if len(input.ToolIDs) == 0 || len(input.ToolIDs) > 3 {
				return "", fmt.Errorf("tool load requires 1 to 3 IDs")
			}
			value, err = t.Gateway.Load(ctx, input)
		}
	}
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
