package einoadapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// ResponsesPoCModel is a small, temporary Responses API bridge. The eino-ext
// openai ChatModel uses chat/completions; this model exercises /v1/responses.
type ResponsesPoCModel struct {
	BaseURL, Model, APIKey string
	Client                 *http.Client
}

func NewResponsesPoCModel(baseURL, modelName, apiKey string) *ResponsesPoCModel {
	return &ResponsesPoCModel{BaseURL: baseURL, Model: modelName, APIKey: apiKey, Client: &http.Client{Timeout: 60 * time.Second}}
}

func (m *ResponsesPoCModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	sr, err := m.Stream(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.ConcatMessageStream(sr)
}
func (m *ResponsesPoCModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if m.BaseURL == "" || m.Model == "" || m.APIKey == "" {
		return nil, fmt.Errorf("Responses PoC configuration is incomplete")
	}
	items := make([]map[string]any, 0, len(in))
	for _, msg := range in {
		switch msg.Role {
		case schema.System, schema.User:
			items = append(items, map[string]any{"role": string(msg.Role), "content": msg.Content})
		case schema.Assistant:
			if msg.Content != "" {
				items = append(items, map[string]any{"role": "assistant", "content": msg.Content})
			}
			for _, tc := range msg.ToolCalls {
				items = append(items, map[string]any{"type": "function_call", "call_id": tc.ID, "name": tc.Function.Name, "arguments": tc.Function.Arguments})
			}
		case schema.Tool:
			items = append(items, map[string]any{"type": "function_call_output", "call_id": msg.ToolCallID, "output": msg.Content})
		default:
			return nil, fmt.Errorf("unsupported Responses role %q", msg.Role)
		}
	}
	common := model.GetCommonOptions(nil, opts...)
	functions := make([]map[string]any, 0, len(common.Tools))
	for _, t := range common.Tools {
		functions = append(functions, map[string]any{"type": "function", "name": t.Name, "description": t.Desc, "parameters": map[string]any{"type": "object", "additionalProperties": true}})
	}
	payload := map[string]any{"model": m.Model, "input": items, "stream": true}
	if len(functions) > 0 {
		payload["tools"] = functions
	}
	if common.MaxTokens != nil {
		payload["max_output_tokens"] = *common.MaxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.BaseURL, "/")+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+m.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	client := m.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		return nil, fmt.Errorf("Responses API returned HTTP %d", resp.StatusCode)
	}
	reader, writer := schema.Pipe[*schema.Message](8)
	go func() {
		defer writer.Close()
		defer resp.Body.Close()
		completed := false
		scan := bufio.NewScanner(resp.Body)
		scan.Buffer(make([]byte, 4096), 2<<20)
		for scan.Scan() {
			line := strings.TrimSpace(scan.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				if !completed {
					writer.Send(nil, fmt.Errorf("Responses stream ended before completion"))
				}
				return
			}
			var event struct {
				Type  string `json:"type"`
				Delta string `json:"delta"`
				Item  struct {
					Type      string `json:"type"`
					CallID    string `json:"call_id"`
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"item"`
			}
			if err := json.Unmarshal([]byte(data), &event); err != nil {
				writer.Send(nil, fmt.Errorf("invalid Responses event"))
				return
			}
			switch event.Type {
			case "response.output_text.delta":
				if event.Delta != "" {
					writer.Send(schema.AssistantMessage(event.Delta, nil), nil)
				}
			case "response.output_item.done":
				if event.Item.Type == "function_call" {
					writer.Send(schema.AssistantMessage("", []schema.ToolCall{{ID: event.Item.CallID, Type: "function", Function: schema.FunctionCall{Name: event.Item.Name, Arguments: event.Item.Arguments}}}), nil)
				}
			case "response.failed":
				writer.Send(nil, fmt.Errorf("Responses API failed"))
				return
			case "response.completed":
				completed = true
			}
		}
		if err := scan.Err(); err != nil {
			writer.Send(nil, err)
		} else if !completed {
			writer.Send(nil, fmt.Errorf("Responses stream ended before completion"))
		}
	}()
	return reader, nil
}
