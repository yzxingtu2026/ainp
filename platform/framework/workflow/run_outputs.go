package workflow

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
)

// Ancestors returns the transitive predecessors of each node. Drafts may still contain cycles.
func (g Graph) Ancestors() map[string]map[string]bool {
	incoming := make(map[string][]string)
	for _, edge := range g.Edges {
		incoming[edge.Target] = append(incoming[edge.Target], edge.Source)
	}
	result := make(map[string]map[string]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		seen := map[string]bool{}
		work := slices.Clone(incoming[n.ID])
		for len(work) > 0 {
			id := work[len(work)-1]
			work = work[:len(work)-1]
			if id == n.ID || seen[id] {
				continue
			}
			seen[id] = true
			work = append(work, incoming[id]...)
		}
		result[n.ID] = seen
	}
	return result
}

// RunOutputs is owned by one worker attempt. Only successful top-level node runs seed it.
type RunOutputs struct {
	ancestors map[string]map[string]bool
	mu        sync.RWMutex
	completed Outputs
}

func NewRunOutputs(g Graph) *RunOutputs {
	return &RunOutputs{ancestors: g.Ancestors(), completed: Outputs{}}
}

func (r *RunOutputs) Record(id, output string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.completed[id] = output
}

// NodeBindings tracks which references actually read a skipped source during one invocation.
// A nil receiver is the direct-input resolver used by isolated previews and iteration bodies.
type NodeBindings struct {
	run        *RunOutputs
	node, lang string
	skipped    map[string]bool
}

func (r *RunOutputs) Bindings(node, lang string) *NodeBindings {
	return &NodeBindings{run: r, node: node, lang: lang}
}

func (b *NodeBindings) SkippedSources() []string {
	if b == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(b.skipped))
}

func (b *NodeBindings) pathError(path, reason string) error {
	if b == nil {
		return fmt.Errorf("%s (%s)", reason, path)
	}
	return MappingPathError(b.lang, b.node, path)
}

func (b *NodeBindings) source(path, source string, parents Outputs, missingAsNull bool) (output string, skipped bool, err error) {
	if value, ok := parents[source]; ok {
		return value, false, nil
	}
	if b != nil && b.run != nil && b.run.ancestors[b.node][source] {
		b.run.mu.RLock()
		value, ok := b.run.completed[source]
		b.run.mu.RUnlock()
		if ok {
			return value, false, nil
		}
		if b.skipped == nil {
			b.skipped = map[string]bool{}
		}
		b.skipped[path] = true
		return "", true, nil
	}
	// Preserve the legacy condition evaluator in previews and iteration bodies.
	if b == nil && missingAsNull {
		return "", true, nil
	}
	return "", false, b.pathError(path, "找不到映射所需的上游节点")
}

func MappingPathError(lang, node, path string) error {
	key := "workflow.mapping.path"
	format := i18n.T(lang, key)
	if format == key {
		format = "节点 %s 的映射路径 %s 无效或来源不可达"
	}
	return fmt.Errorf(format, node, path)
}
