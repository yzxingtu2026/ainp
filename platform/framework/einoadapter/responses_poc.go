package einoadapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

// ResponsesPoCModel bridges the Responses API, which eino-ext's OpenAI
// ChatModel does not support. The historical name is kept for PoC callers.
type ResponsesPoCModel struct {
	BaseURL, Model, APIKey string
	Client                 *http.Client
}

func NewResponsesPoCModel(baseURL, modelName, apiKey string) *ResponsesPoCModel {
	return &ResponsesPoCModel{BaseURL: baseURL, Model: modelName, APIKey: apiKey, Client: &http.Client{Timeout: 0}}
}

func NewResponsesModel(baseURL, modelName, apiKey string) *ResponsesPoCModel {
	return NewResponsesPoCModel(baseURL, modelName, apiKey)
}

type responsesOptions struct{ ExtraFields map[string]any }

// responsesInputContent projects multimodal user input into Responses content
// parts; plain text keeps the string form accepted by all providers.
func responsesInputContent(msg *schema.Message) any {
	if len(msg.UserInputMultiContent) == 0 {
		return msg.Content
	}
	parts := make([]map[string]any, 0, len(msg.UserInputMultiContent))
	for _, part := range msg.UserInputMultiContent {
		switch part.Type {
		case schema.ChatMessagePartTypeText:
			parts = append(parts, map[string]any{"type": "input_text", "text": part.Text})
		case schema.ChatMessagePartTypeImageURL:
			if part.Image == nil {
				continue
			}
			url := ""
			if part.Image.URL != nil {
				url = *part.Image.URL
			} else if part.Image.Base64Data != nil {
				url = "data:" + part.Image.MIMEType + ";base64," + *part.Image.Base64Data
			}
			if url != "" {
				parts = append(parts, map[string]any{"type": "input_image", "image_url": url})
			}
		}
	}
	return parts
}

// WithResponsesExtraFields carries protocol-specific request fields without
// exposing provider configuration to callers of the tenant model facade.
func WithResponsesExtraFields(fields map[string]any) model.Option {
	return model.WrapImplSpecificOptFn(func(o *responsesOptions) { o.ExtraFields = fields })
}

func (m *ResponsesPoCModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	sr, err := m.Stream(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.ConcatMessageStream(sr)
}
func (m *ResponsesPoCModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if m.Model == "" || m.APIKey == "" {
		return nil, fmt.Errorf("Responses model configuration is incomplete")
	}
	items := make([]map[string]any, 0, len(in))
	for _, msg := range in {
		switch msg.Role {
		case schema.System, schema.User, schema.RoleType("developer"):
			items = append(items, map[string]any{"role": string(msg.Role), "content": responsesInputContent(msg)})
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
		parameters, err := t.ToJSONSchema()
		if err != nil {
			return nil, fmt.Errorf("invalid Responses tool schema for %s: %w", t.Name, err)
		}
		functions = append(functions, map[string]any{"type": "function", "name": t.Name, "description": t.Desc, "parameters": parameters})
	}
	payload := map[string]any{"model": m.Model, "input": items, "stream": true}
	for key, value := range model.GetImplSpecificOptions[responsesOptions](nil, opts...).ExtraFields {
		payload[key] = value
	}
	if len(functions) > 0 {
		payload["tools"] = functions
	}
	if common.ToolChoice != nil {
		switch *common.ToolChoice {
		case schema.ToolChoiceForbidden:
			payload["tool_choice"] = "none"
		case schema.ToolChoiceForced:
			payload["tool_choice"] = "required"
		case schema.ToolChoiceAllowed:
			payload["tool_choice"] = "auto"
		}
	}
	if common.TopP != nil {
		payload["top_p"] = *common.TopP
	}
	if common.Temperature != nil {
		payload["temperature"] = *common.Temperature
	}
	if common.MaxTokens != nil {
		payload["max_output_tokens"] = *common.MaxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	base := aimodel.NormalizeEndpoint(m.BaseURL)
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/responses", bytes.NewReader(body))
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
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		var failure struct {
			Error responsesFailure `json:"error"`
		}
		_ = json.Unmarshal(body, &failure)
		failureErr := responsesRuntimeError(resp.StatusCode, failure.Error)
		failureErr.HTTPStatus = resp.StatusCode
		failureErr.ProviderRequestID = resp.Header.Get("X-Request-ID")
		return nil, failureErr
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
				Type     string `json:"type"`
				Delta    string `json:"delta"`
				Response struct {
					Status string           `json:"status"`
					Error  responsesFailure `json:"error"`
					Usage  struct {
						InputTokens         int `json:"input_tokens"`
						OutputTokens        int `json:"output_tokens"`
						TotalTokens         int `json:"total_tokens"`
						OutputTokensDetails struct {
							ReasoningTokens int `json:"reasoning_tokens"`
						} `json:"output_tokens_details"`
					} `json:"usage"`
				} `json:"response"`
				Item struct {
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
			case "response.reasoning_summary_text.delta", "response.reasoning.summary_text.delta":
				if event.Delta != "" {
					writer.Send(&schema.Message{Role: schema.Assistant, ReasoningContent: event.Delta}, nil)
				}
			case "response.output_text.delta":
				if event.Delta != "" {
					writer.Send(schema.AssistantMessage(event.Delta, nil), nil)
				}
			case "response.output_item.done":
				if event.Item.Type == "function_call" {
					writer.Send(schema.AssistantMessage("", []schema.ToolCall{{ID: event.Item.CallID, Type: "function", Function: schema.FunctionCall{Name: event.Item.Name, Arguments: event.Item.Arguments}}}), nil)
				}
			case "response.failed":
				failureErr := responsesRuntimeError(0, event.Response.Error)
				failureErr.HTTPStatus = resp.StatusCode
				failureErr.ProviderRequestID = resp.Header.Get("X-Request-ID")
				writer.Send(nil, failureErr)
				return
			case "response.completed":
				completed = true
				usage := event.Response.Usage
				writer.Send(&schema.Message{Role: schema.Assistant, ResponseMeta: &schema.ResponseMeta{FinishReason: "stop", Usage: &schema.TokenUsage{PromptTokens: usage.InputTokens, CompletionTokens: usage.OutputTokens, TotalTokens: usage.TotalTokens, CompletionTokensDetails: schema.CompletionTokensDetails{ReasoningTokens: usage.OutputTokensDetails.ReasoningTokens}}}}, nil)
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
