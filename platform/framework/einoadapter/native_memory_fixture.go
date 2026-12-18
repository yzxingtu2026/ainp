package einoadapter

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/cloudwego/eino/adk/middlewares/automemory/dream"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// Exercise the SDK with scripted messages without leaking SDK types into tests.
func ExtractNativeMemoryFixture(ctx context.Context, c NativeMemoryConfig) error {
	c.Model = &nativeMemoryScriptModel{file: "native.md"}
	return ExtractNativeMemory(ctx, c, []*schema.Message{schema.UserMessage("remember the quarterly plan"), schema.AssistantMessage("ack", nil)}, nil)
}
func RunNativeDreamFixture(ctx context.Context, c NativeMemoryConfig) error {
	c.Model = &nativeMemoryScriptModel{file: "dream.md"}
	return runFixtureDream(ctx, c)
}

func RunScheduledNativeDreamFixture(ctx context.Context, c NativeMemoryConfig) (bool, error) {
	c.Model = &nativeMemoryScriptModel{file: "dream.md"}
	return runFixtureSchedule(ctx, c)
}

// NativeProposalFixture exercises the real AutoMemory file-tool loop with
// deterministic output and without importing the SDK from business tests.
func NativeProposalFixture(batch string) RuntimeModel {
	return &nativeProposalFixture{script: &nativeMemoryScriptModel{file: "delta.md", body: batch}}
}

type nativeProposalFixture struct {
	RuntimeModel
	script *nativeMemoryScriptModel
}

func (m *nativeProposalFixture) EinoModel() model.BaseChatModel { return m.script }

type nativeMemoryScriptModel struct{ file, body string }

func (m *nativeMemoryScriptModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	for _, msg := range input {
		if msg != nil && msg.Role == schema.Tool {
			return schema.AssistantMessage("done", nil), nil
		}
	}
	if m.body != "" {
		args, _ := json.Marshal(map[string]string{"file_path": m.file, "content": m.body})
		return schema.AssistantMessage("", []schema.ToolCall{{ID: "proposal", Type: "function", Function: schema.FunctionCall{Name: "write_file", Arguments: string(args)}}}), nil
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

// SDK schedule compatibility fixture only. Production scheduling is owned by Outbox.
func runFixtureDream(ctx context.Context, c NativeMemoryConfig) error {
	if err := c.validate(); err != nil {
		return err
	}
	return dream.Run[*schema.Message](ctx, &dream.Config[*schema.Message]{MemoryDirectory: c.directory(), MemoryBackend: c.backend(), Model: c.Model, SessionID: c.SessionID}, &dream.RunRequest{SessionID: c.SessionID})
}

func runFixtureSchedule(ctx context.Context, c NativeMemoryConfig) (bool, error) {
	if err := c.validate(); err != nil {
		return false, err
	}
	const minInterval = time.Hour
	store := nativeDreamStore{config: c}
	unlock, ok, err := store.AcquireRunLock(ctx, c.directory(), time.Hour)
	if err != nil || !ok {
		return false, err
	}
	defer func() { _ = unlock(ctx) }()
	now := time.Now().UTC()
	state, err := store.GetScheduleState(ctx, c.directory())
	if err != nil {
		return false, err
	}
	if state != nil && !state.LastConsolidatedAt.IsZero() && now.Sub(state.LastConsolidatedAt) < minInterval {
		return false, nil
	}
	since := time.Time{}
	if state != nil {
		since = state.LastConsolidatedAt
	}
	sessions, err := store.ListSessionsTouchedSince(ctx, c.directory(), since)
	if err != nil {
		return false, err
	}
	if len(sessions) < 5 {
		return false, nil
	}
	if err := runFixtureDream(ctx, c); err != nil {
		return false, err
	}
	return true, store.SetScheduleState(ctx, c.directory(), &dream.ScheduleState{LastConsolidatedAt: now, NextCheckAt: now.Add(minInterval)})
}

type nativeDreamStore struct{ config NativeMemoryConfig }

var _ dream.Store = nativeDreamStore{}

func (s nativeDreamStore) RecordSessionTouch(ctx context.Context, dir, session string, at time.Time) error {
	return s.config.Store.RecordSessionTouch(ctx, s.config.Namespace, session, at)
}
func (s nativeDreamStore) ListSessionsTouchedSince(ctx context.Context, dir string, since time.Time) ([]string, error) {
	return s.config.Store.ListSessionsTouchedSince(ctx, s.config.Namespace, since)
}
func (s nativeDreamStore) GetScheduleState(ctx context.Context, dir string) (*dream.ScheduleState, error) {
	raw, ok, err := s.config.Store.Get(ctx, s.config.Namespace, "dream:schedule")
	if err != nil || !ok {
		return &dream.ScheduleState{}, err
	}
	var state dream.ScheduleState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	return &state, nil
}
func (s nativeDreamStore) SetScheduleState(ctx context.Context, dir string, state *dream.ScheduleState) error {
	if state == nil {
		_, _, err := s.config.Store.GetAndDelete(ctx, s.config.Namespace, "dream:schedule")
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.config.Store.Set(ctx, s.config.Namespace, "dream:schedule", raw, 0)
}
func (s nativeDreamStore) AcquireRunLock(ctx context.Context, dir string, ttl time.Duration) (func(context.Context) error, bool, error) {
	return s.config.Store.AcquireLock(ctx, s.config.Namespace, "dream:run", ttl)
}
