package studio

import (
	"fmt"
	"math"

	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
)

type canvasRect struct{ x, y, w, h float64 }

func (a canvasRect) overlaps(b canvasRect) bool {
	return a.x < b.x+b.w && b.x < a.x+a.w && a.y < b.y+b.h && b.y < a.y+a.h
}
func nodeRect(n workflow.Node) canvasRect {
	rect := canvasRect{w: 360, h: 260}
	if p := n.Position; p != nil && p.X != nil && p.Y != nil {
		rect.x = *p.X
		rect.y = *p.Y
	}
	if n.Type == "iteration" {
		cfg, err := workflow.ReadIteration(n)
		if err == nil {
			var left, top, right, bottom float64
			for _, child := range cfg.Graph.Nodes {
				if p := child.Position; p != nil && p.X != nil && p.Y != nil {
					left = math.Min(left, *p.X)
					top = math.Min(top, *p.Y)
					right = math.Max(right, *p.X+360)
					bottom = math.Max(bottom, *p.Y+260)
				}
			}
			rect.w = math.Max(rect.w, right-left+128)
			rect.h = math.Max(rect.h, bottom-top+240)
		}
	}
	return rect
}

// Stable Kahn traversal uses persisted node/edge order for ties. Measure body
// bounds first and treat manual positions as occupied rectangles.
func layoutDraft(g workflow.Graph, fresh map[string]bool, all bool) error {
	queue, children, err := draftOrder(g)
	if err != nil {
		return err
	}
	occupied := []canvasRect{}
	minX := make([]float64, len(g.Nodes))
	for _, n := range g.Nodes {
		if !all && !fresh[n.ID] {
			occupied = append(occupied, nodeRect(n))
		}
	}
	for _, idx := range queue {
		n := &g.Nodes[idx]
		rect := nodeRect(*n)
		if all || fresh[n.ID] {
			rect.x = minX[idx]
			rect.y = 0
			for {
				next := rect.y
				for _, prior := range occupied {
					if rect.overlaps(prior) {
						next = math.Max(next, prior.y+prior.h)
					}
				}
				if next == rect.y {
					break
				}
				rect.y = next
			}
			occupied = append(occupied, rect)
			x, y := rect.x, rect.y
			n.Position = &workflow.Position{X: &x, Y: &y}
		}
		for _, j := range children[idx] {
			minX[j] = math.Max(minX[j], rect.x+rect.w)
		}
	}

	return nil
}

func draftOrder(g workflow.Graph) ([]int, [][]int, error) {
	index := map[string]int{}
	degree := make([]int, len(g.Nodes))
	children := make([][]int, len(g.Nodes))
	for i, n := range g.Nodes {
		index[n.ID] = i
	}
	for _, edge := range g.Edges {
		i, ok := index[edge.Source]
		j, found := index[edge.Target]
		if !ok || !found {
			return nil, nil, fmt.Errorf("edge endpoint missing")
		}
		degree[j]++
		children[i] = append(children[i], j)
	}
	queue := []int{}
	for i := range g.Nodes {
		if degree[i] == 0 {
			queue = append(queue, i)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, child := range children[queue[i]] {
			degree[child]--
			if degree[child] == 0 {
				queue = append(queue, child)
			}
		}
	}
	if len(queue) != len(g.Nodes) {
		for i, pending := range degree {
			if pending > 0 {
				return nil, nil, locatedError(g.Nodes[i].ID, "edges", fmt.Errorf("cycle in graph"))
			}
		}
	}
	return queue, children, nil
}
