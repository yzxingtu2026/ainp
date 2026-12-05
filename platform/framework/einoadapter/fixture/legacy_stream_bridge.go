// Package fixture supplies test-only bridges for runtime migration tests.
package fixture

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
)

type LegacySource interface {
	Stream(context.Context, aimodelruntime.GenerateRequest) (any, error)
	Generate(context.Context, aimodelruntime.GenerateRequest) (any, error)
}

type Bridge struct {
	source  LegacySource
	mu      sync.Mutex
	request aimodelruntime.GenerateRequest
}

var _ einoadapter.RuntimeModel = (*Bridge)(nil)

func NewLegacyStreamBridge(source LegacySource) *Bridge { return &Bridge{source: source} }

func (b *Bridge) EinoInput(request aimodelruntime.GenerateRequest) ([]*schema.Message, error) {
	b.mu.Lock()
	b.request = request
	b.mu.Unlock()
	return []*schema.Message{schema.UserMessage("fixture")}, nil
}

func (b *Bridge) EinoModel() model.BaseChatModel { return &nativeBridge{bridge: b} }

type nativeBridge struct{ bridge *Bridge }

func (b *Bridge) Generate(ctx context.Context, request aimodelruntime.GenerateRequest) (*aimodelruntime.GenerateResponse, error) {
	value, err := b.source.Generate(ctx, request)
	if err != nil {
		return nil, err
	}
	response, ok := value.(aimodelruntime.GenerateResponse)
	if !ok {
		if ptr, valid := value.(*aimodelruntime.GenerateResponse); valid && ptr != nil {
			return ptr, nil
		}
		return nil, fmt.Errorf("fixture generated an invalid response")
	}
	return &response, nil
}

func (b *Bridge) Stream(ctx context.Context, request aimodelruntime.GenerateRequest) (aimodelruntime.EventStream, error) {
	value, err := b.source.Stream(ctx, request)
	if err != nil {
		return nil, err
	}
	result, ok := value.(aimodelruntime.ResultStream)
	if !ok {
		return nil, fmt.Errorf("fixture generated an invalid result stream")
	}
	stream := &fixtureEventStream{result: result}
	return stream, nil
}

type fixtureEventStream struct{ result aimodelruntime.ResultStream }

func (s *fixtureEventStream) Recv(ctx context.Context) (aimodelruntime.StreamEvent, error) {
	select {
	case <-ctx.Done():
		return aimodelruntime.StreamEvent{}, ctx.Err()
	case event, ok := <-s.result.Events:
		if !ok {
			return aimodelruntime.StreamEvent{}, io.EOF
		}
		return event, nil
	}
}
func (s *fixtureEventStream) Close() error {
	if s.result.Cancel != nil {
		s.result.Cancel()
	}
	return nil
}

func (b *Bridge) nativeRequest() aimodelruntime.GenerateRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.request
}

func (n *nativeBridge) Generate(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	response, err := n.bridge.Generate(ctx, n.bridge.nativeRequest())
	if err != nil {
		return nil, err
	}
	return schemaResponse(response), nil
}

func (n *nativeBridge) Stream(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	value, err := n.bridge.source.Stream(ctx, n.bridge.nativeRequest())
	if err != nil {
		return nil, err
	}
	stream, ok := value.(aimodelruntime.ResultStream)
	if !ok {
		return nil, fmt.Errorf("fixture generated an invalid result stream")
	}
	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		response, err := aimodelruntime.CollectStream(stream, nil)
		if err != nil {
			writer.Send(nil, err)
			return
		}
		writer.Send(schemaResponse(&response), nil)
	}()
	return reader, nil
}

func schemaResponse(response *aimodelruntime.GenerateResponse) *schema.Message {
	message := &schema.Message{Role: schema.Assistant}
	if response == nil {
		return message
	}
	for _, item := range response.Output {
		switch item.Type {
		case aimodelruntime.PartOutputText:
			message.Content += item.Text
		case aimodelruntime.PartToolCall:
			message.ToolCalls = append(message.ToolCalls, schema.ToolCall{ID: item.ToolCallID, Type: "function",
				Function: schema.FunctionCall{Name: item.ToolName, Arguments: string(item.Arguments)}})
		}
	}
	return message
}
