package studio

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/pagecontext"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

const editorPageType = "workflow.editor"

type editorResolver struct{ service *Service }

func (r editorResolver) Resolve(ctx context.Context, envelope pagecontext.Envelope) (pagecontext.Snapshot, error) {
	unavailable := errors.New("page context unavailable")
	get, ok := r.service.app.Actions.Get("workflow.get")
	actor := auth.MustFromContext(ctx)
	if !ok || !actor.Authenticated || !action.AllowsActor(actor, get.Meta, get.ID) ||
		envelope.Mode != "edit" || envelope.RouteName != "ai_workflow-editor" || len(envelope.ResourceRefs) != 1 {
		return pagecontext.Snapshot{}, unavailable
	}
	ref := envelope.ResourceRefs[0]
	if ref.ResourceType != "workflow" || !workflowCode.MatchString(ref.ResourceID) {
		return pagecontext.Snapshot{}, unavailable
	}
	out, err := r.service.Get(ctx, CodeRequest{Code: ref.ResourceID})
	if err != nil {
		return pagecontext.Snapshot{}, unavailable
	}
	detail := out.(Detail)
	state := envelope.UIState
	if ref.Revision != strconv.FormatInt(detail.Revision, 10) || state["workflow_id"] != detail.ID || state["save_state"] != "saved" {
		return pagecontext.Snapshot{}, unavailable
	}
	selection, err := editorSelection(detail.Version.GraphJSON, state)
	if err != nil {
		return pagecontext.Snapshot{}, unavailable
	}
	snapshot := pagecontext.Snapshot{
		TrustedRefs: []pagecontext.ResourceRef{ref},
		SafeSummary: fmt.Sprintf("Workflow %q revision %d (%s, enabled=%t). %s", detail.Code, detail.Revision, detail.Version.Status, detail.Enabled, selection),
		ToolHints:   pagecontext.ToolHints{Capabilities: []string{"workflow"}, Queries: []string{"检查工作流草稿", "局部编辑节点"}},
	}
	if list, ok := r.service.app.Actions.Get("workflow.list"); ok && action.AllowsActor(actor, list.Meta, list.ID) {
		snapshot.ToolHints.Queries = append(snapshot.ToolHints.Queries, "navigation.help ai.workflows 创建与编辑工作流草稿")
	}
	if id, _ := state["run_id"].(string); id != "" {
		getRun, ok := r.service.app.Actions.Get("workflow.run_get")
		if ok && action.AllowsActor(actor, getRun.Meta, getRun.ID) {
			run, err := r.service.getRun(ctx, id)
			if err == nil && run.WorkflowID == detail.ID {
				snapshot.TrustedRefs = append(snapshot.TrustedRefs, pagecontext.ResourceRef{ResourceType: "workflow.run", ResourceID: run.ID})
			}
		}
	}
	return snapshot, nil
}

func editorSelection(graph workflow.Graph, state map[string]any) (string, error) {
	scope, _ := state["scope"].(string)
	if scope != "" {
		found := false
		for _, n := range graph.Nodes {
			if n.ID == scope && n.Type == "iteration" {
				body, err := workflow.ReadIteration(n)
				if err != nil {
					return "", err
				}
				graph = body.Graph
				found = true
				break
			}
		}
		if !found {
			return "", inspectMissing()
		}
	}
	switch state["selection"] {
	case "none":
		return fmt.Sprintf("No selection. Loop scope %q.", scope), nil
	case "multiple":
		return "Multiple items selected. Clarify the target before editing.", nil
	case "node":
		for _, n := range graph.Nodes {
			if n.ID == state["node"] {
				return fmt.Sprintf("Selected node %q in scope %q.", n.ID, scope), nil
			}
		}
	case "entry":
		if scope == "" || state["source"] != scope || state["handle"] != "body-entry" {
			return "", inspectMissing()
		}
		incoming := make(map[string]bool, len(graph.Edges))
		for _, edge := range graph.Edges {
			incoming[edge.Target] = true
		}
		var roots []string
		for _, n := range graph.Nodes {
			if !incoming[n.ID] {
				roots = append(roots, n.ID)
			}
		}
		if len(roots) == 1 && roots[0] == state["target"] {
			return fmt.Sprintf("Selected iteration entry edge of %q to %q.", scope, roots[0]), nil
		}
	case "edge":
		for _, e := range graph.Edges {
			if e.Source == state["source"] && e.Target == state["target"] && e.SourceHandle == state["handle"] {
				return fmt.Sprintf("Selected edge from %q (%q) to %q in scope %q.", e.Source, e.SourceHandle, e.Target, scope), nil
			}
		}
	}
	return "", inspectMissing()
}
