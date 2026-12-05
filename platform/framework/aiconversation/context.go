package aiconversation

import (
	"context"
	"encoding/json"
)

// Tokenizer estimates the size of a canonical conversation projection.
type Tokenizer interface {
	Count(context.Context, any) (int, error)
}

type JSONTokenizer struct{}

func (JSONTokenizer) Count(_ context.Context, value any) (int, error) {
	b, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	return (len(b) + 3) / 4, nil
}

// DurableMemoryFlushHook runs before Eino records a completed summary.
type DurableMemoryFlushHook interface {
	FlushBeforeCompaction(context.Context, string, uint64, uint64) error
}

type NoopMemoryFlushHook struct{}

func (NoopMemoryFlushHook) FlushBeforeCompaction(context.Context, string, uint64, uint64) error {
	return nil
}
