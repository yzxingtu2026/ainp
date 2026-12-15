package fixture

import (
	"context"
	"errors"
	"strconv"

	"github.com/cloudwego/eino/compose"
	wf "github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

// ApprovalStore publishes the checkpoint together with its interrupt metadata.
// The opaque target is private to the server. An empty target is a boundary.
type ApprovalStore interface {
	Get(context.Context, string) ([]byte, bool, error)
	Commit(context.Context, string, []byte, string, string) error
}

// Eino calls Set before returning InterruptInfo. Buffer just this Invoke so
// the caller can commit a complete pause without holding a DB transaction.
type stagedCheckpoint struct {
	ApprovalStore
	id   string
	data []byte
}

func (s *stagedCheckpoint) Set(_ context.Context, id string, data []byte) error {
	s.id, s.data = id, data
	return nil
}

const approvalReason = "account.review.v1"

// ApprovalResume is built by the worker from the committed decision and
// successful upstream fact, never from a client-supplied checkpoint.
type ApprovalResume struct {
	Target   string
	Approved bool
	Accounts string
}

func approvalGate(ctx context.Context, in wf.Outputs) (wf.Outputs, error) {
	interrupted, saved, original := compose.GetInterruptState[string](ctx)
	if !interrupted {
		return nil, compose.StatefulInterrupt(ctx, approvalReason, in["accounts"])
	}
	// v0.9.23 supplies a synthetic zero input for this rerun. Check the
	// original state against the restored fact instead of reading parents.
	resumed, supplied, data := compose.GetResumeContext[ApprovalResume](ctx)
	if !saved || original == "" || !resumed || !supplied || original != data.Accounts {
		return nil, errors.New("approval state or targeted decision missing")
	}
	if len(in) != 0 {
		return nil, errors.New("rerun input semantics changed: revisit the v0.9.23 baseline")
	}
	return wf.Outputs{"gate": strconv.FormatBool(data.Approved)}, nil
}

// ApprovalResult distinguishes a committed wait from a completed graph.
type ApprovalResult struct {
	Waiting bool
	Output  wf.Outputs
}

// RunApproval exercises a single gate in the account fan-in fixture. Only the
// test graph substitutes a stateful gate for the ordinary boolean branch.
func RunApproval(ctx context.Context, spec wf.Graph, exec wf.NodeExecutor, store ApprovalStore, id string, resume ApprovalResume) (ApprovalResult, error) {
	g := compose.NewGraph[wf.Outputs, wf.Outputs]()
	var boundaries []string
	for _, n := range spec.Nodes {
		node := compose.InvokableLambda(func(ctx context.Context, in wf.Outputs) (wf.Outputs, error) {
			if n.ID == "gate" {
				return approvalGate(ctx, in)
			}
			raw, err := exec.ExecuteNode(ctx, n, in)
			return wf.Outputs{n.ID: string(raw)}, err
		})
		if err := g.AddLambdaNode("node:"+n.ID, node); err != nil {
			return ApprovalResult{}, err
		}
		if n.ID != "end" {
			boundaries = append(boundaries, "node:"+n.ID)
		}
	}
	if err := g.AddEdge(compose.START, "node:start"); err != nil {
		return ApprovalResult{}, err
	}
	routes := make(map[string]string)
	ends := make(map[string]bool)
	for _, edge := range spec.Edges {
		if edge.Source == "gate" {
			routes[edge.SourceHandle], ends["node:"+edge.Target] = "node:"+edge.Target, true
		} else if err := g.AddEdge("node:"+edge.Source, "node:"+edge.Target); err != nil {
			return ApprovalResult{}, err
		}
	}
	if err := g.AddBranch("node:gate", compose.NewGraphBranch(func(_ context.Context, in wf.Outputs) (string, error) {
		return routes[in["gate"]], nil
	}, ends)); err != nil {
		return ApprovalResult{}, err
	}
	if err := g.AddEdge("node:end", compose.END); err != nil {
		return ApprovalResult{}, err
	}
	buffer := &stagedCheckpoint{ApprovalStore: store}
	r, err := g.Compile(ctx, compose.WithNodeTriggerMode(compose.AllPredecessor), compose.WithEagerExecutionDisabled(),
		compose.WithCheckPointStore(buffer), compose.WithInterruptAfterNodes(boundaries))
	if err != nil {
		return ApprovalResult{}, err
	}
	for range len(spec.Nodes) + 1 {
		call := ctx
		if resume.Target != "" {
			call = compose.ResumeWithData(ctx, resume.Target, resume)
			resume = ApprovalResume{}
		}
		buffer.data = nil
		out, err := r.Invoke(call, wf.Outputs{}, compose.WithCheckPointID(id))
		info, interrupted := compose.ExtractInterruptInfo(err)
		if !interrupted {
			return ApprovalResult{Output: out}, err
		}
		if buffer.id != id || len(buffer.data) == 0 {
			return ApprovalResult{}, errors.New("interrupt without checkpoint")
		}
		if len(info.RerunNodes) == 1 && info.RerunNodes[0] == "node:gate" && len(info.InterruptContexts) == 1 {
			wait := info.InterruptContexts[0]
			if wait.IsRootCause && wait.Info == approvalReason && wait.ID != "" {
				if err := store.Commit(ctx, id, buffer.data, wait.ID, approvalReason); err != nil {
					return ApprovalResult{}, err
				}
				return ApprovalResult{Waiting: true}, nil
			}
		}
		if len(info.AfterNodes) == 0 || len(info.RerunNodes)+len(info.BeforeNodes)+len(info.SubGraphs) != 0 {
			return ApprovalResult{}, errors.New("unexpected interrupt in approval fixture")
		}
		if err := store.Commit(ctx, id, buffer.data, "", ""); err != nil {
			return ApprovalResult{}, err
		}
	}
	return ApprovalResult{}, errors.New("approval DAG failed to make progress")
}

// UnsupportedState tries to checkpoint a process-local channel.
func UnsupportedState(ctx context.Context, store compose.CheckPointStore) error {
	g := compose.NewGraph[string, string]()
	if err := g.AddLambdaNode("bad", compose.InvokableLambda(func(ctx context.Context, in string) (string, error) {
		return "", compose.StatefulInterrupt(ctx, "unsupported", make(chan int))
	})); err != nil {
		return err
	}
	if err := g.AddEdge(compose.START, "bad"); err != nil {
		return err
	}
	if err := g.AddEdge("bad", compose.END); err != nil {
		return err
	}
	r, err := g.Compile(ctx, compose.WithNodeTriggerMode(compose.AllPredecessor), compose.WithCheckPointStore(store))
	if err != nil {
		return err
	}
	_, err = r.Invoke(ctx, "input", compose.WithCheckPointID("bad"))
	return err
}
