package einoadapter

import (
	"context"
	"fmt"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// ExerciseNativeMemoryFixture runs a scripted native extraction and Dream in
// one call so the public test package does not need SDK types.
func ExtractNativeMemoryFixture(ctx context.Context, c NativeMemoryConfig) error {
	c.Model = &nativeMemoryScriptModel{file: "native.md"}
	return ExtractNativeMemory(ctx, c, []*schema.Message{schema.UserMessage("remember the quarterly plan"), schema.AssistantMessage("ack", nil)}, nil)
}
func RunNativeDreamFixture(ctx context.Context, c NativeMemoryConfig) error {
	c.Model = &nativeMemoryScriptModel{file: "dream.md"}
	return RunNativeDream(ctx, c)
}

func RunScheduledNativeDreamFixture(ctx context.Context, c NativeMemoryConfig) (bool, error) {
	c.Model = &nativeMemoryScriptModel{file: "dream.md"}
	return RunScheduledNativeDream(ctx, c, time.Hour)
}

type nativeMemoryScriptModel struct{ file string }

func (m *nativeMemoryScriptModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	for _, msg := range input {
		if msg != nil && msg.Role == schema.Tool {
			return schema.AssistantMessage("done", nil), nil
		}
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: "native-write", Type: "function", Function: schema.FunctionCall{Name: "write_file", Arguments: fmt.Sprintf(`{"file_path":%q,"content":"native fact"}`, m.file)}}, {ID: "native-index", Type: "function", Function: schema.FunctionCall{Name: "write_file", Arguments: `{"file_path":"MEMORY.md","content":"- native"}`}}}), nil
}
func (m *nativeMemoryScriptModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}
func (m *nativeMemoryScriptModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}
