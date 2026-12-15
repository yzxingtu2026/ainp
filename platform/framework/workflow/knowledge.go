package workflow

import (
	"context"
	"errors"
	"slices"

	"github.com/yzxingtu2026/ainp/platform/framework/aiknowledge"
)

const KnowledgeInput = "knowledge_codes"

var (
	ErrKnowledgeUnavailable = errors.New("knowledge_codes：知识库已失效、未启用或索引未就绪")
	ErrKnowledgeDenied      = errors.New("knowledge_codes：知识库权限已撤销或超出引用版本授权范围")
)

type KnowledgeOption struct {
	Code           string `json:"code" title:"知识库编码"`
	Name           string `json:"name" title:"知识库名称"`
	ID             string `json:"-"`
	IndexVersionID string `json:"-"`
}

type KnowledgeSummary struct {
	Status  string   `json:"status" title:"召回状态"`
	Sources []string `json:"sources,omitempty" title:"来源片段"`
}

// An empty agentID selects the custom node catalog. Non-empty codes require
// an exact match. A partial result must never broaden a search.
type KnowledgeResolver interface {
	WorkflowKnowledge(context.Context, string, []string) ([]KnowledgeOption, error)
}

type knowledgeKey struct{}
type knowledgeScope struct {
	run       string
	codes     []string
	citations map[string]aiknowledge.Citation
}

func WithKnowledgeScope(ctx context.Context, run string, codes []string) context.Context {
	return context.WithValue(ctx, knowledgeKey{}, &knowledgeScope{run: run, codes: slices.Clone(codes), citations: map[string]aiknowledge.Citation{}})
}

func KnowledgeCodes(ctx context.Context, run string) []string {
	scope, _ := ctx.Value(knowledgeKey{}).(*knowledgeScope)
	if scope == nil || scope.run != run || run == "" {
		return nil
	}
	return slices.Clone(scope.codes)
}

// Tool execution is sequential within a node. Retain only citation identity
// in this run's context so a later model turn can reauthorize prior evidence.
func RememberKnowledge(ctx context.Context, run string, citations []aiknowledge.Citation) {
	scope, _ := ctx.Value(knowledgeKey{}).(*knowledgeScope)
	if scope == nil || scope.run != run {
		return
	}
	for _, c := range citations {
		scope.citations[c.ChunkID] = aiknowledge.Citation{KnowledgeBaseID: c.KnowledgeBaseID, DocumentID: c.DocumentID, ChunkID: c.ChunkID, IndexVersionID: c.IndexVersionID, SourceRevision: c.SourceRevision}
	}
}

func CheckKnowledgeSources(ctx context.Context, run string, resolver aiknowledge.CitationResolver) error {
	scope, _ := ctx.Value(knowledgeKey{}).(*knowledgeScope)
	if scope == nil || scope.run != run {
		return ErrKnowledgeDenied
	}
	for _, c := range scope.citations {
		if resolver == nil {
			return ErrKnowledgeUnavailable
		}
		lookup, err := resolver.ResolveCitation(ctx, c)
		if err != nil || !lookup.Available || lookup.Stale {
			return ErrKnowledgeDenied
		}
	}
	return nil
}
