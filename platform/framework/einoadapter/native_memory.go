package einoadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/middlewares/automemory"
	"github.com/cloudwego/eino/adk/middlewares/automemory/dream"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
)

// NativeMemoryConfig keeps the model SDK inside einoadapter. The caller must
// supply a trusted namespace and a durable store; no local backend fallback.
type NativeMemoryConfig struct {
	Backend     aimemory.Backend
	Store       aimemory.NativeCoordinationStore
	Namespace   aimemory.Namespace
	SessionID   string
	RunID       string
	Model       model.BaseChatModel
	OnError     func(context.Context, automemory.ErrorStage, error)
	WritePolicy func(context.Context) (string, error)
}

type NativeMemoryMessage struct {
	Role string
	Text string
}

func ExtractNativeMemoryMessages(ctx context.Context, c NativeMemoryConfig, messages []NativeMemoryMessage) error {
	converted := make([]*schema.Message, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case "user":
			converted = append(converted, schema.UserMessage(m.Text))
		case "assistant":
			converted = append(converted, schema.AssistantMessage(m.Text, nil))
		default:
			return aimemory.ErrInvalidMemory
		}
	}
	return ExtractNativeMemory(ctx, c, converted, nil)
}

func (c NativeMemoryConfig) validate() error {
	if c.Backend == nil || c.Store == nil || c.Model == nil || c.SessionID == "" {
		return fmt.Errorf("native memory requires backend, durable store, model and session")
	}
	return c.Namespace.Validate()
}
func (c NativeMemoryConfig) directory() string {
	return "/ainp-memory/" + aimemory.ContentHash(c.Namespace.Key())
}
func (c NativeMemoryConfig) backend() *nativeFileBackend {
	return &nativeFileBackend{root: c.directory(), namespace: c.Namespace, backend: c.Backend}
}

// NativeAutoMemory loads topic files and delegates extraction to Eino's native
// middleware. A production caller can invoke ExtractNativeMemory at Run end.
func NativeAutoMemory(ctx context.Context, c NativeMemoryConfig, write bool) (adk.ChatModelAgentMiddleware, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	mode := automemory.WriteModeDisabled
	if write {
		mode = automemory.WriteModeSync
	}
	return automemory.New[*schema.Message](ctx, &automemory.Config[*schema.Message]{
		MemoryDirectory: c.directory(), MemoryBackend: c.backend(), Model: c.Model,
		Write:        &automemory.WriteConfig[*schema.Message]{Mode: mode, MaxTurns: 8, GenInstruction: c.WritePolicy},
		Coordination: &automemory.CoordinationConfig[*schema.Message]{SessionID: c.SessionID, Coordinator: nativeCoordinator{config: c}, LockTTL: time.Minute},
		OnError:      c.OnError,
	})
}

// ExtractNativeMemory invokes native AutoMemory once for a committed Run.
// The caller must provide canonical messages after the Run reaches terminal
// completed state. The durable run marker suppresses duplicate extraction.
func ExtractNativeMemory(ctx context.Context, c NativeMemoryConfig, messages []*schema.Message, tools []*schema.ToolInfo) error {
	if len(messages) == 0 {
		return nil
	}
	if c.RunID != "" {
		if trusted, ok := runtimecontext.FromContext(ctx); !ok || trusted.RunID != c.RunID {
			return aimemory.ErrUnauthorized
		}
	}
	if c.RunID != "" {
		if raw, ok, err := c.Store.Get(ctx, c.Namespace, "native-run:"+c.RunID); err != nil {
			return err
		} else if ok && string(raw) == "completed" {
			return nil
		}
	}
	unlock, ok, err := c.Store.AcquireLock(ctx, c.Namespace, "native-run-lock:"+c.RunID, time.Minute)
	if err != nil {
		return err
	}
	if !ok {
		return aimemory.ErrLeaseUnavailable
	}
	defer func() { _ = unlock(ctx) }()
	if c.RunID != "" {
		if raw, ok, err := c.Store.Get(ctx, c.Namespace, "native-run:"+c.RunID); err != nil {
			return err
		} else if ok && string(raw) == "completed" {
			return nil
		}
	}
	var extractionErr error
	c.OnError = func(_ context.Context, stage automemory.ErrorStage, err error) {
		extractionErr = errors.Join(extractionErr, fmt.Errorf("native memory %s: %w", stage, err))
	}
	h, err := NativeAutoMemory(ctx, c, true)
	if err != nil {
		return err
	}
	_, err = h.AfterAgent(ctx, &adk.ChatModelAgentState{Messages: messages, ToolInfos: tools})
	if joined := errors.Join(err, extractionErr); joined != nil {
		return joined
	}
	return nil
}

func RunNativeDream(ctx context.Context, c NativeMemoryConfig) error {
	if err := c.validate(); err != nil {
		return err
	}
	return dream.Run[*schema.Message](ctx, &dream.Config[*schema.Message]{MemoryDirectory: c.directory(), MemoryBackend: c.backend(), Model: c.Model, SessionID: c.SessionID}, &dream.RunRequest{SessionID: c.SessionID})
}

func NativeDreamMiddleware(ctx context.Context, c NativeMemoryConfig) (adk.ChatModelAgentMiddleware, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	return dream.New[*schema.Message](ctx, &dream.Config[*schema.Message]{MemoryDirectory: c.directory(), MemoryBackend: c.backend(), Model: c.Model, SessionID: c.SessionID, Schedule: &dream.ScheduleConfig{Store: nativeDreamStore{config: c}}})
}

// RunScheduledNativeDream uses the durable Dream Store to gate consolidation
// across workers. The caller may enqueue it on the existing memory job queue.
func RunScheduledNativeDream(ctx context.Context, c NativeMemoryConfig, minInterval time.Duration) (bool, error) {
	if err := c.validate(); err != nil {
		return false, err
	}
	if minInterval <= 0 {
		minInterval = 24 * time.Hour
	}
	store := nativeDreamStore{config: c}
	state, err := store.GetScheduleState(ctx, c.directory())
	if err != nil {
		return false, err
	}
	now := time.Now().UTC()
	if state != nil && !state.LastConsolidatedAt.IsZero() && now.Sub(state.LastConsolidatedAt) < minInterval {
		return false, nil
	}
	unlock, ok, err := store.AcquireRunLock(ctx, c.directory(), time.Hour)
	if err != nil || !ok {
		return false, err
	}
	defer func() { _ = unlock(ctx) }()
	state, err = store.GetScheduleState(ctx, c.directory())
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
	if err := RunNativeDream(ctx, c); err != nil {
		return false, err
	}
	return true, store.SetScheduleState(ctx, c.directory(), &dream.ScheduleState{LastConsolidatedAt: now, NextCheckAt: now.Add(minInterval)})
}

type nativeFileBackend struct {
	root      string
	namespace aimemory.Namespace
	backend   aimemory.Backend
	selection *topicSelection
}

var _ automemory.Backend = (*nativeFileBackend)(nil)

func (b *nativeFileBackend) relative(p string) (string, error) {
	if p == "" || strings.Contains(p, "\\") {
		return "", aimemory.ErrInvalidMemory
	}
	name := p
	if filepath.IsAbs(p) {
		if !strings.HasPrefix(p, b.root+string(filepath.Separator)) {
			return "", aimemory.ErrInvalidMemory
		}
		name = strings.TrimPrefix(p, b.root+string(filepath.Separator))
	}
	if err := aimemory.ValidatePath(name); err != nil {
		return "", err
	}
	return name, nil
}
func (b *nativeFileBackend) Read(ctx context.Context, req *automemory.ReadRequest) (*automemory.FileContent, error) {
	if req == nil {
		return nil, aimemory.ErrInvalidMemory
	}
	name, err := b.relative(req.FilePath)
	if err != nil {
		return nil, err
	}
	if b.selection != nil && req.Limit > 0 && name != "MEMORY.md" {
		preview, ok := b.selection.previews[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		return &automemory.FileContent{Content: preview.Content}, nil
	}
	f, err := b.backend.Read(ctx, b.namespace, name)
	if errors.Is(err, aimemory.ErrPathNotFound) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	if b.selection != nil && name != "MEMORY.md" && req.Limit <= 0 {
		prev, ok := b.selection.previews[name]
		if !ok || prev.Revision != f.Revision || prev.ContentHash != f.ContentHash || prev.ItemID != f.ItemID || prev.ItemRevision != f.ItemRevision {
			return nil, aimemory.ErrRevisionConflict
		}
		ref := f
		ref.Content = ""
		b.selection.files = append(b.selection.files, ref)
	}
	if req.Offset <= 1 && req.Limit <= 0 {
		return &automemory.FileContent{Content: f.Content}, nil
	}
	lines := strings.SplitAfter(f.Content, "\n")
	start := req.Offset - 1
	if start < 0 {
		start = 0
	}
	if start >= len(lines) {
		return &automemory.FileContent{}, nil
	}
	end := len(lines)
	if req.Limit > 0 && start+req.Limit < end {
		end = start + req.Limit
	}
	return &automemory.FileContent{Content: strings.Join(lines[start:end], "")}, nil
}
func (b *nativeFileBackend) GlobInfo(ctx context.Context, req *automemory.GlobInfoRequest) ([]automemory.FileInfo, error) {
	if req == nil || req.Pattern == "" {
		return nil, aimemory.ErrInvalidMemory
	}
	base := req.Path
	if base == "" {
		base = b.root
	}
	if base != b.root {
		return nil, aimemory.ErrInvalidMemory
	}
	files, err := b.backend.List(ctx, b.namespace, "")
	if err != nil {
		return nil, err
	}
	if b.selection != nil {
		for _, f := range files {
			b.selection.previews[f.Path] = f
		}
	}
	index, err := b.backend.Read(ctx, b.namespace, "MEMORY.md")
	if err == nil {
		files = append(files, index)
	}
	out := make([]automemory.FileInfo, 0, len(files))
	for _, f := range files {
		match := req.Pattern == "**/*.md" || req.Pattern == "*.md" && !strings.Contains(f.Path, "/")
		if !match {
			match, _ = path.Match(req.Pattern, f.Path)
		}
		if match {
			out = append(out, automemory.FileInfo{Path: filepath.Join(b.root, f.Path), Size: int64(len(f.Content)), ModifiedAt: f.ModifiedAt.UTC().Format(time.RFC3339)})
		}
	}
	return out, nil
}
func (b *nativeFileBackend) Write(ctx context.Context, req *automemory.WriteRequest) error {
	if req == nil {
		return aimemory.ErrInvalidMemory
	}
	name, err := b.relative(req.FilePath)
	if err != nil {
		return err
	}
	if name == "MEMORY.md" {
		return nil
	} // generated projection; Dream may request a rewrite
	if err := aimemory.ValidateTopicPath(name); err != nil {
		return err
	}
	var rev uint64
	old, err := b.backend.Read(ctx, b.namespace, name)
	if err == nil {
		rev = old.Revision
	} else if !errors.Is(err, aimemory.ErrPathNotFound) {
		return err
	}
	_, _, err = b.backend.Write(ctx, b.namespace, aimemory.TopicWriteRequest{Path: name, Name: path.Base(name), Kind: "fact", Content: req.Content, ExpectedRevision: rev, IdempotencyKey: "eino:" + aimemory.ContentHash(name+"\x00"+req.Content)})
	return err
}
func (b *nativeFileBackend) Edit(ctx context.Context, req *automemory.EditRequest) error {
	if req == nil {
		return aimemory.ErrInvalidMemory
	}
	name, err := b.relative(req.FilePath)
	if err != nil {
		return err
	}
	if name == "MEMORY.md" {
		return nil
	}
	if err := aimemory.ValidateTopicPath(name); err != nil {
		return err
	}
	old, err := b.backend.Read(ctx, b.namespace, name)
	if err != nil {
		return err
	}
	_, _, err = b.backend.Edit(ctx, b.namespace, aimemory.EditRequest{Path: name, OldString: req.OldString, NewString: req.NewString, ReplaceAll: req.ReplaceAll, ExpectedRevision: old.Revision, IdempotencyKey: "eino-edit:" + aimemory.ContentHash(name+"\x00"+req.OldString+"\x00"+req.NewString)})
	return err
}

type nativeCoordinator struct{ config NativeMemoryConfig }

var _ automemory.Coordinator = nativeCoordinator{}

func (c nativeCoordinator) AcquireLock(ctx context.Context, key string, ttl time.Duration) (func(context.Context) error, bool, error) {
	return c.config.Store.AcquireLock(ctx, c.config.Namespace, "automemory:"+key, ttl)
}
func (c nativeCoordinator) Get(ctx context.Context, key string) ([]byte, bool, error) {
	return c.config.Store.Get(ctx, c.config.Namespace, "automemory:"+key)
}
func (c nativeCoordinator) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return c.config.Store.Set(ctx, c.config.Namespace, "automemory:"+key, value, ttl)
}
func (c nativeCoordinator) GetAndDelete(ctx context.Context, key string) ([]byte, bool, error) {
	return c.config.Store.GetAndDelete(ctx, c.config.Namespace, "automemory:"+key)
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

type topicSelection struct {
	previews map[string]aimemory.File
	files    []aimemory.File
}

// SelectMemoryTopics runs AutoMemory BeforeAgent outside the conversation ADK
// session. Discard its instruction, index and reminder messages. Only the
// validated full-file reads can nominate an item for scoped SQL hydration.
func SelectMemoryTopics(ctx context.Context, c NativeMemoryConfig, query string, limit int) ([]aimemory.File, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	backend := c.backend()
	selection := &topicSelection{previews: map[string]aimemory.File{}}
	backend.selection = selection
	var selectionErr error
	handler, err := automemory.New[*schema.Message](ctx, &automemory.Config[*schema.Message]{
		MemoryDirectory: c.directory(), MemoryBackend: backend, Model: c.Model,
		Read:         &automemory.ReadConfig[*schema.Message]{Mode: automemory.ReadModeSync, Index: &automemory.IndexConfig{FileName: "MEMORY.md"}, TopicSelection: &automemory.TopicSelectionConfig{TopK: min(limit, 5), CandidateGlob: "**/*.md"}},
		Write:        &automemory.WriteConfig[*schema.Message]{Mode: automemory.WriteModeDisabled},
		Coordination: &automemory.CoordinationConfig[*schema.Message]{SessionID: c.SessionID, Coordinator: nativeCoordinator{config: c}, LockTTL: time.Minute},
		OnError: func(_ context.Context, stage automemory.ErrorStage, err error) {
			// No Session is intentionally attached to this disposable input.
			if stage != automemory.OnErrorStageSendSessionEvent {
				selectionErr = err
			}
		},
	})
	if err != nil {
		return nil, err
	}
	_, _, err = handler.BeforeAgent(ctx, &adk.ChatModelAgentContext[*schema.Message]{AgentInput: &adk.AgentInput{Messages: []*schema.Message{schema.UserMessage(query)}}})
	return selection.files, errors.Join(err, selectionErr)
}
