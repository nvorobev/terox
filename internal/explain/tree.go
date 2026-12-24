package explain

import (
	"fmt"
	"strings"
)

// PlanNode is one plan node prepared for a graphical frontend: the numbers a
// person looks at first (self time or self cost share, estimated vs actual
// rows) are precomputed with the same helpers the rule engine uses.
type PlanNode struct {
	ID       int    `json:"id"`
	Label    string `json:"label"` // same identity Finding.Node uses
	Type     string `json:"type"`
	Detail   string `json:"detail,omitempty"`
	Relation string `json:"relation,omitempty"`
	Index    string `json:"index,omitempty"`

	Cost     float64 `json:"cost"`
	SelfCost float64 `json:"selfCost"`
	PlanRows float64 `json:"planRows"`

	Analyzed    bool    `json:"analyzed"`
	ActualRows  float64 `json:"actualRows"` // rows × loops
	Loops       float64 `json:"loops"`
	TotalMS     float64 `json:"totalMs"`
	SelfMS      float64 `json:"selfMs"`
	Share       float64 `json:"share"`       // 0..1 of execution time, or of total cost for estimates
	Misestimate float64 `json:"misestimate"` // ≥1, how many times the row estimate is off
	Under       bool    `json:"under"`       // true: planner expected fewer rows than it got
	RowsRemoved float64 `json:"rowsRemoved"`

	Conditions []string   `json:"conditions,omitempty"`
	Notes      []string   `json:"notes,omitempty"`
	Children   []PlanNode `json:"children,omitempty"`
}

// Tree converts a parsed plan into PlanNode form.
func Tree(root *Root) PlanNode {
	analyzed := root.Plan.ActualTotalTime != nil
	total := root.Plan.TotalCost
	if analyzed {
		total = root.ExecMS()
	}
	next := 0
	var build func(n *Node) PlanNode
	build = func(n *Node) PlanNode {
		next++
		out := PlanNode{
			ID: next, Label: nodeLabel(n), Type: n.NodeType, Relation: n.RelationName, Index: n.IndexName,
			Cost: n.TotalCost, PlanRows: n.PlanRows, Analyzed: n.ActualTotalTime != nil, Loops: loops(n),
		}
		if n.Schema != "" && n.RelationName != "" {
			out.Relation = n.Schema + "." + n.RelationName
		}
		var detail []string
		for _, part := range []string{n.JoinType, n.Strategy, n.ParentRelationship, n.SubplanName} {
			if part != "" && part != "Outer" && part != "Plain" {
				detail = append(detail, part)
			}
		}
		out.Detail = strings.Join(detail, " · ")

		out.SelfCost = exclusiveCost(n)
		if n.ActualRows != nil {
			out.ActualRows = *n.ActualRows * loops(n)
			out.Misestimate = misestimateRatio(n.PlanRows*loops(n), out.ActualRows)
			out.Under = n.PlanRows*loops(n) < out.ActualRows
		}
		if out.Analyzed {
			out.TotalMS, out.SelfMS = nodeTotalTime(n), exclusiveTime(n)
		}
		if total > 0 {
			if analyzed {
				out.Share = out.SelfMS / total
			} else {
				out.Share = out.SelfCost / total
			}
			if out.Share > 1 {
				out.Share = 1
			}
		}
		for _, removed := range []*float64{n.RowsRemovedByFilter, n.RowsRemovedByJoin, n.RowsRemovedByRecheck} {
			if removed != nil {
				out.RowsRemoved += *removed * loops(n)
			}
		}

		cond := func(name, value string) {
			if value != "" {
				out.Conditions = append(out.Conditions, name+": "+value)
			}
		}
		cond("Index Cond", n.IndexCond)
		cond("Filter", n.Filter)
		cond("Hash Cond", n.HashCond)
		cond("Merge Cond", n.MergeCond)
		cond("Join Filter", n.JoinFilter)
		cond("Sort Key", strings.Join(n.SortKey, ", "))
		cond("Group Key", strings.Join(n.GroupKey, ", "))

		note := func(format string, args ...any) { out.Notes = append(out.Notes, fmt.Sprintf(format, args...)) }
		if n.SortMethod != "" {
			text := "sort: " + n.SortMethod
			if n.SortSpaceUsed != nil {
				text += fmt.Sprintf(", %.0f kB %s", *n.SortSpaceUsed, strings.ToLower(n.SortSpaceType))
			}
			note("%s", text)
		}
		if n.HashBatches != nil && *n.HashBatches > 1 {
			note("hash spilled to disk: %d batches", *n.HashBatches)
		}
		if n.HeapFetches != nil && *n.HeapFetches > 0 {
			note("heap fetches: %.0f", *n.HeapFetches)
		}
		if n.SharedReadBlocks != nil && *n.SharedReadBlocks > 0 {
			note("read from disk: %.1f MB", *n.SharedReadBlocks*blockMB)
		}
		if n.TempWrittenBlocks != nil && *n.TempWrittenBlocks > 0 {
			note("temp files: %.1f MB", *n.TempWrittenBlocks*blockMB)
		}
		if n.WorkersPlanned != nil {
			launched := 0
			if n.WorkersLaunched != nil {
				launched = *n.WorkersLaunched
			}
			note("parallel workers: %d of %d planned", launched, *n.WorkersPlanned)
		}
		if n.CacheHits != nil && n.CacheMisses != nil {
			note("memoize: %.0f hits / %.0f misses", *n.CacheHits, *n.CacheMisses)
		}

		for i := range n.Plans {
			out.Children = append(out.Children, build(&n.Plans[i]))
		}
		return out
	}
	return build(&root.Plan)
}
