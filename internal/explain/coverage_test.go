package explain

import (
	"strings"
	"testing"
)

func TestCoverageAnalyzedTree(t *testing.T) {
	root, err := Parse(`[{
 "Plan":{"Node Type":"Nested Loop","Join Type":"Inner","Total Cost":12,"Actual Total Time":100,"Actual Rows":1,"Actual Loops":1,
 "Rows Removed by Join Filter":20001,"Join Filter":"a.id = b.id","Shared Read Blocks":256,"Temp Written Blocks":10,"I/O Read Time":120,
 "WAL Records":20000,"WAL Bytes":19000000,"WAL FPI":25,
 "Plans":[
 {"Node Type":"Seq Scan","Schema":"public","Relation Name":"a","Parent Relationship":"Outer","Actual Rows":1,"Plan Rows":2000,"Actual Total Time":60,"Rows Removed by Filter":3000,"Filter":"lower(name) = 'a'"},
 {"Node Type":"Index Only Scan","Index Name":"ix","Relation Name":"b","Actual Loops":1500,"Actual Total Time":0.04,"Plan Rows":1,"Actual Rows":25,"Heap Fetches":4000,"Index Cond":"id = a.id"}
 ]},"Planning Time":350,"Execution Time":100,"Settings":{"enable_seqscan":"off"},
 "JIT":{"Timing":{"Total":40}},"Triggers":[{"Trigger Name":"slow","Time":30,"Calls":3}]}]`)
	if err != nil {
		t.Fatal(err)
	}
	tree := Tree(root)
	if tree.ID != 1 || tree.RowsRemoved != 20001 || len(tree.Children) != 2 || tree.Children[0].Relation != "public.a" || tree.Children[1].ID != 3 || tree.Children[1].ActualRows != 37500 || !tree.Children[1].Under || len(tree.Children[1].Notes) == 0 || tree.SelfMS < 0 || root.ExecMS() != 100 {
		t.Fatal(tree)
	}
	analysis := AnalyzeVersion(root, 150000)
	got := map[string]bool{}
	for _, f := range analysis.Findings {
		got[f.RuleID] = true
	}
	for _, id := range []string{"late-join-filter", "nested-loop-many", "seqscan-high-filter", "row-misestimate", "ios-heap-fetches", "wal-heavy", "io-time-dominant", "planning-dominates", "jit-overhead", "trigger-overhead", "planner-overrides"} {
		if !got[id] {
			t.Errorf("missing %s: %v", id, got)
		}
	}
	root.ExecutionTime = 0
	if root.ExecMS() != 100 {
		t.Error(root.ExecMS())
	}
}
func TestCoverageExplainDetails(t *testing.T) {
	root, err := Parse(`[{"Plan":{"Node Type":"Append","Actual Total Time":5,"Total Cost":10,"Plans":[
 {"Node Type":"Sort","Sort Method":"external merge","Sort Space Type":"Disk","Sort Space Used":128,"Sort Key":["x"],"Total Cost":20},
 {"Node Type":"Hash","Hash Batches":4},
 {"Node Type":"Aggregate","Strategy":"Hashed","HashAgg Batches":3,"Disk Usage":512,"Group Key":["a"]},
 {"Node Type":"Memoize","Cache Hits":1,"Cache Misses":4000},
 {"Node Type":"Gather","Workers Planned":8,"Workers Launched":1},
 {"Node Type":"Bitmap Heap Scan","Rows Removed by Index Recheck":3000,"Plan Width":4096},
 {"Node Type":"Seq Scan","Parent Relationship":"SubPlan","Subplan Name":"SubPlan 1","Actual Loops":250,"Actual Total Time":1},
 {"Node Type":"Gather","Workers Planned":2}
 ]}}]`)
	if err != nil {
		t.Fatal(err)
	}
	tree := Tree(root)
	if tree.SelfCost != 0 || tree.Children[6].Share != 1 {
		t.Error(tree)
	}
	for i, needle := range []string{"external merge", "batches", "", "misses", "1 of 8", "", "", "0 of 2"} {
		if !strings.Contains(strings.Join(tree.Children[i].Notes, " "), needle) {
			t.Error(i, tree.Children[i])
		}
	}
	a := AnalyzeVersion(root, 150000)
	got := map[string]bool{}
	for _, f := range a.Findings {
		got[f.RuleID] = true
	}
	for _, id := range []string{"sort-spill", "hash-spill", "hashagg-spill", "memoize-miss", "parallel-undersubscribed", "bitmap-recheck", "wide-rows", "no-partition-pruning", "correlated-subplan"} {
		if !got[id] {
			t.Errorf("missing %s: %v", id, got)
		}
	}
	root.Plan.ActualTotalTime = nil
	if got := Tree(root); got.Analyzed || got.Children[0].Share != 1 {
		t.Error(got)
	}
	if len(AnalyzeVersion(root, 120000).NotEvaluated) == 0 {
		t.Error("missing capability notes")
	}
}
