package orchestrator

import (
	"github.com/cabrera-evil/drover-cli/internal/config"
	"github.com/cabrera-evil/drover-cli/internal/mux"
)

const (
	layoutColumns = "columns"
	layoutRows    = "rows"
)

// SplitOp splits pane Pane (0 is the workspace root pane) towards Dir; op i creates pane i+1.
type SplitOp struct {
	Pane int
	Dir  mux.Direction
}

// PlanLayout returns the n-1 splits that lay out n panes. Named layouts: "" and default (first pane left,
// the rest stacked on the right), main-vertical (same), columns and rows. A split tree is planned outer
// splits first, so panes are numbered breadth-first; it is padded with downward splits or truncated to n.
func PlanLayout(l config.Layout, n int) []SplitOp {
	if n < 2 {
		return []SplitOp{}
	}
	if l.Tree != nil {
		return fitTree(planTree(*l.Tree), n)
	}
	ops := make([]SplitOp, 0, n-1)
	for k := range n - 1 {
		switch l.Name {
		case layoutColumns:
			ops = append(ops, SplitOp{k, mux.Right})
		case layoutRows:
			ops = append(ops, SplitOp{k, mux.Down})
		default:
			if k == 0 {
				ops = append(ops, SplitOp{0, mux.Right})
			} else {
				ops = append(ops, SplitOp{k, mux.Down})
			}
		}
	}

	return ops
}

// planTree creates every child anchor of a node by splitting the previous sibling's anchor, then recurses
// into each child with its anchor pane.
func planTree(root config.Split) []SplitOp {
	var ops []SplitOp
	var walk func(node config.Split, anchor int)
	walk = func(node config.Split, anchor int) {
		dir := mux.Right
		if node.Dir == layoutRows {
			dir = mux.Down
		}
		anchors := []int{anchor}
		for range node.Children[min(1, len(node.Children)):] {
			ops = append(ops, SplitOp{anchors[len(anchors)-1], dir})
			anchors = append(anchors, len(ops))
		}
		for i, c := range node.Children {
			if len(c.Children) > 0 {
				walk(c, anchors[i])
			}
		}
	}
	walk(root, 0)

	return ops
}

func fitTree(ops []SplitOp, n int) []SplitOp {
	if len(ops) >= n-1 {
		return ops[:n-1]
	}
	for len(ops) < n-1 {
		ops = append(ops, SplitOp{len(ops), mux.Down})
	}

	return ops
}
