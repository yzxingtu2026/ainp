package workflowgraph

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/compose"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type Program struct {
	graph compose.Runnable[workflow.Outputs, workflow.Outputs]
}

func (p *Program) Run(ctx context.Context, checkpointID string) (map[string]json.RawMessage, error) {
	for ctx.Err() == nil {
		var opts []compose.Option
		if checkpointID != "" {
			opts = append(opts, compose.WithCheckPointID(checkpointID))
		}
		out, err := p.graph.Invoke(ctx, workflow.Outputs{}, opts...)
		if _, interrupted := compose.ExtractInterruptInfo(err); interrupted && checkpointID != "" {
			continue
		}
		if err != nil {
			return nil, err
		}
		results := make(map[string]json.RawMessage, len(out))
		for key, value := range out {
			results[key] = json.RawMessage(value)
		}
		return results, nil
	}
	return nil, ctx.Err()
}

// nodeKey separates user node IDs (including "start" and "end") from Eino sentinels.
func nodeKey(id string) string { return "node:" + id }

func Compile(ctx context.Context, spec workflow.Graph, types *workflow.Registry, executor workflow.NodeExecutor, store compose.CheckPointStore, actionSchemas ...workflow.ActionSchema) (*Program, error) {
	var actions workflow.ActionSchema
	if len(actionSchemas) > 0 {
		actions = actionSchemas[0]
	}
	if err := spec.ValidateLanguage(types, i18n.FromCtx(ctx)); err != nil {
		return nil, err
	}
	return compileGraph(ctx, spec, types, executor, store, nil, actions)
}

func compileGraph(ctx context.Context, spec workflow.Graph, types *workflow.Registry, executor workflow.NodeExecutor, store compose.CheckPointStore, scope *workflow.ItemScope, actions workflow.ActionSchema) (*Program, error) {
	lang := i18n.FromCtx(ctx)
	g := compose.NewGraph[workflow.Outputs, workflow.Outputs]()
	outgoing := map[string][]workflow.Edge{}
	parents := map[string]map[string]bool{}
	for _, edge := range spec.Edges {
		outgoing[edge.Source] = append(outgoing[edge.Source], edge)
		if parents[edge.Target] == nil {
			parents[edge.Target] = map[string]bool{}
		}
		parents[edge.Target][edge.Source] = true
	}
	upstream := parents
	if scope == nil {
		upstream = spec.Ancestors()
	}
	start := ""
	hasEnd := false
	var boundaries []string
	for _, n := range spec.Nodes {
		// An empty set distinguishes a body entry from offline schema validation
		// (nil parents), where incoming edges are unknown.
		if parents[n.ID] == nil {
			parents[n.ID] = map[string]bool{}
		}
		if scope != nil && len(parents[n.ID]) == 0 {
			if start != "" {
				return nil, workflow.IterationError(lang, "entry", n.ID)
			}
			start = n.ID
		}
		switch n.Type {
		case "trigger.manual", "trigger.action_event":
			if start != "" || len(parents[n.ID]) != 0 {
				return nil, fmt.Errorf("工作流只能有一个无入边的触发器")
			}
			start = n.ID
		case "end":
			if hasEnd {
				return nil, fmt.Errorf("工作流至多包含一个结束输出节点")
			}
			if len(outgoing[n.ID]) > 0 {
				return nil, fmt.Errorf("结束输出节点不能有出边")
			}
			hasEnd = true
		case "iteration.break", "iteration.continue":
			if len(outgoing[n.ID]) != 0 {
				return nil, workflow.IterationError(lang, "terminal", n.ID)
			}
		case "aggregate":
			if err := types.ValidateAggregate(spec, n, upstream[n.ID], actions, lang); err != nil {
				return nil, err
			}
		case "iteration", "branch", "action", "http", "connector.call", "script", "agent", "image.generate", "video.generate":
		default:
			if _, ok := types.Extension(n.Type); !ok {
				return nil, fmt.Errorf("节点 %s 的执行器尚未注册", n.ID)
			}
		}
		if n.ID != start && len(parents[n.ID]) == 0 {
			return nil, fmt.Errorf("节点 %s 无法从触发器到达", n.ID)
		}
		if mapping, ok := n.Config["mapping"].(map[string]any); ok {
			for field, value := range mapping {
				path, ok := value.(string)
				if field == "" || !ok || !workflow.ValidPath(path, scope) {
					return nil, workflow.MappingPathError(lang, n.ID, fmt.Sprint(value))
				}
				if source, mapped := workflow.PathSource(path); (mapped && !upstream[n.ID][source]) || (scope == nil && !types.ValidOutputPath(spec, path, actions)) {
					return nil, workflow.MappingPathError(lang, n.ID, path)
				}
			}
		}
		if err := types.ValidateMediaPaths(spec, n, upstream[n.ID], scope, actions); err != nil {
			return nil, err
		}
		if err := workflow.ValidateTemplatePaths(n, upstream[n.ID], scope, true, lang); err != nil {
			return nil, err
		}
		var loop workflow.IterationFunc
		if n.Type == "iteration" {
			var err error
			loop, err = CompileIteration(ctx, spec, n, types, executor, actions)
			if err != nil {
				return nil, err
			}
		}
		lambda := compose.InvokableLambda(func(ctx context.Context, in workflow.Outputs) (workflow.Outputs, error) {
			var value json.RawMessage
			var err error
			if loop != nil {
				runner, ok := executor.(workflow.IterationExecutor)
				if !ok {
					return nil, workflow.IterationError(lang, "executor", n.ID)
				}
				value, err = runner.ExecuteIteration(ctx, n, in, loop)
			} else {
				value, err = executor.ExecuteNode(ctx, n, in)
			}
			if err != nil {
				return nil, err
			}
			if scope != nil {
				recordItemOutput(ctx, n.ID, value)
			}
			return workflow.Outputs{n.ID: string(value)}, nil
		})
		if err := g.AddLambdaNode(nodeKey(n.ID), lambda); err != nil {
			return nil, fmt.Errorf("节点 %s 编译失败：%w", n.ID, err)
		}
		if len(outgoing[n.ID]) > 0 {
			boundaries = append(boundaries, nodeKey(n.ID))
		}
	}
	if start == "" && scope != nil {
		return nil, workflow.IterationError(lang, "entry", "")
	}
	if start == "" {
		return nil, fmt.Errorf("工作流缺少触发器")
	}
	if err := g.AddEdge(compose.START, nodeKey(start)); err != nil {
		return nil, fmt.Errorf("触发器连线无效：%w", err)
	}
	for _, n := range spec.Nodes {
		edges := outgoing[n.ID]
		if n.Type == "branch" {
			if err := workflow.ValidateBranchPaths(n, upstream[n.ID], lang, scope); err != nil {
				return nil, err
			}
			targets := map[string]string{}
			ends := map[string]bool{}
			for _, e := range edges {
				targets[e.SourceHandle] = nodeKey(e.Target)
				ends[nodeKey(e.Target)] = true
			}
			if len(edges) != 2 || len(ends) != 2 || targets["true"] == "" || targets["false"] == "" {
				return nil, branchError(ctx, "edges", n.ID)
			}
			b := compose.NewGraphBranch(func(ctx context.Context, out workflow.Outputs) (string, error) {
				target, ok := targets[out[n.ID]]
				if !ok {
					return "", branchError(ctx, "output", n.ID)
				}
				return target, nil
			}, ends)
			if err := g.AddBranch(nodeKey(n.ID), b); err != nil {
				return nil, fmt.Errorf("分支连线无效：%w", err)
			}
			continue
		}
		if len(edges) == 0 {
			if err := g.AddEdge(nodeKey(n.ID), compose.END); err != nil {
				return nil, fmt.Errorf("结束连线无效：%w", err)
			}
			continue
		}
		for _, e := range edges {
			if e.SourceHandle != "" && e.SourceHandle != "default" {
				return nil, fmt.Errorf("节点 %s 的连线出口无效", n.ID)
			}
			if err := g.AddEdge(nodeKey(n.ID), nodeKey(e.Target)); err != nil {
				return nil, fmt.Errorf("节点连线无效：%w", err)
			}
		}
	}
	opts := []compose.GraphCompileOption{compose.WithNodeTriggerMode(compose.AllPredecessor), compose.WithEagerExecutionDisabled()}
	if store != nil {
		opts = append(opts, compose.WithCheckPointStore(store), compose.WithInterruptAfterNodes(boundaries))
	}
	r, err := g.Compile(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("工作流拓扑无效（检查环路与连线）：%w", err)
	}
	return &Program{r}, nil
}

func branchError(ctx context.Context, reason, node string) error {
	key := "workflow.branch." + reason
	format := i18n.T(i18n.FromCtx(ctx), key)
	if format == key {
		return fmt.Errorf("%s (%s)", key, node)
	}
	return fmt.Errorf(format, node)
}
