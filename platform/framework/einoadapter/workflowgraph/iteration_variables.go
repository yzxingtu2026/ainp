package workflowgraph

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

var variableTemplateReference = regexp.MustCompile(`\$\{\$vars/([A-Za-z_][A-Za-z0-9_]*)(?:/[^{}]*)?\}`)

// Parallel branches cannot observe or update the same variable in a stable order.
func validateVariableOrder(body workflow.Graph) error {
	forward := map[string][]string{}
	for _, edge := range body.Edges {
		forward[edge.Source] = append(forward[edge.Source], edge.Target)
	}
	reaches := func(source, target string) bool {
		seen := map[string]bool{source: true}
		queue := append([]string{}, forward[source]...)
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if id == target {
				return true
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			queue = append(queue, forward[id]...)
		}
		return false
	}
	type access struct {
		node        string
		read, write bool
	}
	accesses := map[string][]access{}
	for _, node := range body.Nodes {
		reads := map[string]bool{}
		var scan func(any)
		scan = func(value any) {
			switch v := value.(type) {
			case string:
				if rest, ok := strings.CutPrefix(v, "$vars/"); ok {
					name, _, _ := strings.Cut(rest, "/")
					reads[name] = true
				}
				for _, match := range variableTemplateReference.FindAllStringSubmatch(v, -1) {
					reads[match[1]] = true
				}
			case map[string]any:
				for _, child := range v {
					scan(child)
				}
			case []any:
				for _, child := range v {
					scan(child)
				}
			}
		}
		scan(node.Config)
		for name := range reads {
			accesses[name] = append(accesses[name], access{node: node.ID, read: true})
		}
		if node.Type == "iteration.set_variable" {
			cfg, err := workflow.ReadSetVariable(node)
			if err != nil {
				return err
			}
			accesses[cfg.Target] = append(accesses[cfg.Target], access{node: node.ID, write: true})
		}
	}
	for name, list := range accesses {
		for i := range list {
			for j := i + 1; j < len(list); j++ {
				a, b := list[i], list[j]
				if a.node == b.node || !(a.write || b.write) {
					continue
				}
				if !reaches(a.node, b.node) && !reaches(b.node, a.node) {
					return fmt.Errorf("循环变量 %s 在节点 %s 与 %s 间存在无序读写冲突", name, a.node, b.node)
				}
			}
		}
	}
	return nil
}
