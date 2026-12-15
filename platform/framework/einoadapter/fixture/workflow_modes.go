package fixture

import (
	"context"
	"errors"

	"github.com/cloudwego/eino/compose"
)

// LocalSeries shares a compiled graph across calls. Each invocation owns its
// slots. Arrival order must not decide the order of the result.
func LocalSeries(ctx context.Context) (func(context.Context, int) ([]int, error), error) {
	type slots [3]int
	g := compose.NewGraph[int, []int](compose.WithGenLocalState(func(context.Context) *slots { return new(slots) }))
	join := compose.InvokableLambda(func(ctx context.Context, _ map[string]int) ([]int, error) {
		var out []int
		err := compose.ProcessState(ctx, func(_ context.Context, s *slots) error {
			out = append(out, s[:]...)
			return nil
		})
		return out, err
	})
	if err := g.AddLambdaNode("join", join); err != nil {
		return nil, err
	}
	for index, key := range []string{"a", "b", "c"} {
		branch := compose.InvokableLambda(func(ctx context.Context, seed int) (map[string]int, error) {
			err := compose.ProcessState(ctx, func(_ context.Context, s *slots) error {
				if s[index] != 0 {
					return errors.New("slot already written by another invocation")
				}
				s[index] = seed + index + 1
				return nil
			})
			return map[string]int{key: index}, err
		})
		if err := g.AddLambdaNode(key, branch); err != nil {
			return nil, err
		}
		if err := g.AddEdge(compose.START, key); err != nil {
			return nil, err
		}
		if err := g.AddEdge(key, "join"); err != nil {
			return nil, err
		}
	}
	if err := g.AddEdge("join", compose.END); err != nil {
		return nil, err
	}
	r, err := g.Compile(ctx, compose.WithNodeTriggerMode(compose.AllPredecessor), compose.WithEagerExecutionDisabled())
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, seed int) ([]int, error) { return r.Invoke(ctx, seed) }, nil
}

// LoopSeries nests a one-node Pregel loop in a DAG. Keep the actual visit
// count even when the subgraph fails before publishing its output.
func LoopSeries(ctx context.Context, seed, limit int, forever bool) (values []int, visits int, capped bool, err error) {
	body := compose.NewGraph[[]int, []int]()
	step := compose.InvokableLambda(func(_ context.Context, in []int) ([]int, error) {
		visits++
		return append(in, seed+len(in)+1), nil
	})
	if err = body.AddLambdaNode("step", step); err != nil {
		return
	}
	if err = body.AddEdge(compose.START, "step"); err != nil {
		return
	}
	next := compose.NewGraphBranch(func(_ context.Context, in []int) (string, error) {
		if forever || len(in) < 3 {
			return "step", nil
		}
		return compose.END, nil
	}, map[string]bool{"step": true, compose.END: true})
	if err = body.AddBranch("step", next); err != nil {
		return
	}
	parent := compose.NewGraph[[]int, []int]()
	if err = parent.AddGraphNode("loop", body, compose.WithGraphCompileOptions(
		compose.WithNodeTriggerMode(compose.AnyPredecessor), compose.WithMaxRunSteps(limit))); err != nil {
		return
	}
	if err = parent.AddEdge(compose.START, "loop"); err != nil {
		return
	}
	if err = parent.AddEdge("loop", compose.END); err != nil {
		return
	}
	r, err := parent.Compile(ctx, compose.WithNodeTriggerMode(compose.AllPredecessor), compose.WithEagerExecutionDisabled())
	if err != nil {
		return
	}
	values, err = r.Invoke(ctx, []int{})
	return values, visits, errors.Is(err, compose.ErrExceedMaxSteps), err
}
