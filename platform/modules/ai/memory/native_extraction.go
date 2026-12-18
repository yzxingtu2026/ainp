package memory

import (
	"context"
	"fmt"
	"sync"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
)

// Only the current delta can supply evidence. File tools propose one
// typed batch; they never edit an existing user fact or publish partial work.
type proposalBackend struct {
	mu      sync.Mutex
	body    string
	invalid bool
}

func (*proposalBackend) Read(context.Context, aimemory.Namespace, string) (aimemory.File, error) {
	return aimemory.File{}, aimemory.ErrPathNotFound
}
func (*proposalBackend) List(context.Context, aimemory.Namespace, string) ([]aimemory.File, error) {
	return nil, nil
}
func (p *proposalBackend) Write(_ context.Context, _ aimemory.Namespace, r aimemory.TopicWriteRequest) (aimemory.File, aimemory.Change, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Path != "delta.md" || len(r.Content) > maxNativeTopicBytes || r.Content == "" || p.body != "" && p.body != r.Content {
		p.invalid = true
		return aimemory.File{}, aimemory.Change{}, aimemory.ErrInvalidMemory
	}
	p.body = r.Content
	return aimemory.File{Path: r.Path, Content: r.Content, Revision: 1}, aimemory.Change{}, nil
}
func (p *proposalBackend) Edit(context.Context, aimemory.Namespace, aimemory.EditRequest) (aimemory.File, aimemory.Change, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalid = true
	return aimemory.File{}, aimemory.Change{}, aimemory.ErrInvalidMemory
}

func (s *MemoryExtractionService) nativeProposal(ctx context.Context, run AgentRun, n aimemory.Namespace, e MemoryEvaluation, policy aimemory.Policy, body []byte) (any, error) {
	resolved, err := s.nativeModelResolver(ctx, policy.ExtractionModelAlias)
	if err != nil {
		return nil, err
	}
	ctx = runtimecontext.WithTrusted(ctx, &runtimecontext.TrustedRuntimeContext{TenantID: run.TenantID, PrincipalID: run.UserID, AgentID: *n.AgentID, AgentVersionID: run.AgentVersionID, RunID: run.ID, ConversationID: run.ConversationID, AutoMemoryEnabled: true, MemoryProjectID: n.ProjectID})
	stage := &proposalBackend{}
	// Eino cursors are offsets into the supplied slice, not conversation
	// sequence numbers. A retried attempt gets a fresh slice and cursor.
	cfg := einoadapter.NativeMemoryConfig{Backend: stage, Store: s.nativeStore, Namespace: n, SessionID: fmt.Sprintf("%s:%d", e.ID, e.Attempts), RunID: run.ID, Model: resolved.EinoModel()}
	cfg.WritePolicy = func(context.Context) (string, error) {
		return prompt.MustGet("ai/memory-extraction") + "\n" + prompt.Render("ai/memory-native-write", map[string]any{"Schema": string(memoryCandidateSchema())}), nil
	}
	if err := einoadapter.ExtractNativeMemoryMessages(ctx, cfg, []einoadapter.NativeMemoryMessage{{Role: "user", Text: string(body)}}); err != nil {
		return nil, fmt.Errorf("native extraction failed")
	}
	stage.mu.Lock()
	defer stage.mu.Unlock()
	if stage.invalid || stage.body == "" {
		return nil, fmt.Errorf("invalid native extraction batch")
	}
	return aimodelruntime.GenerateResponse{FinishReason: aimodelruntime.FinishCompleted, Output: []aimodelruntime.OutputItem{{Type: aimodelruntime.PartOutputText, Text: stage.body}}}, nil
}
