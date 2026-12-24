package explain

import (
	"strings"
	"testing"
)

func TestFourteenthPlanCost(t *testing.T) {
	scan := Node{NodeType: "Seq Scan", RelationName: "accounts", TotalCost: 2.5}
	root := &Root{Plan: Node{NodeType: "Aggregate", TotalCost: 2.88, Plans: []Node{scan}}}
	tree := Tree(root)
	if got := Analyze(root).MainProblem; !strings.Contains(got, "accounts") || tree.Children[0].Share <= tree.Share {
		t.Fatal(got, tree)
	}
	root.Plan.TotalCost = 7
	if got := Analyze(root).MainProblem; got != "Aggregate" {
		t.Fatal(got)
	}
	root.Plan.TotalCost = 0
	if Tree(root).SelfCost < 0 {
		t.Error("negative cost")
	}
}
func TestFourteenthPlanIdentifiers(t *testing.T) {
	fp := func(schema, table, index string) string {
		return Fingerprint(&Root{Plan: Node{NodeType: "Hash Join", JoinType: "Inner", Plans: []Node{
			{NodeType: "Index Scan", Schema: schema, RelationName: table, IndexName: index},
			{NodeType: "Aggregate", Strategy: "Hashed"},
		}}})
	}
	if fp("a.b", "c", "ix") == fp("a", "b.c", "ix") {
		t.Error("schema merged with table")
	}
	if fp("a", "b idx:c", "d") == fp("a", "b", "c idx:d") {
		t.Error("table merged with index")
	}
}
