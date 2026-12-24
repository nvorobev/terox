package advisor

import (
	"strings"
	"testing"
)

func TestCoverageAdvisorSQL(t *testing.T) {
	p := Proposal{Table: "users", Cols: []string{"id", "name"}}
	if p.IndexName() != "idx_users_id_name" || QuoteIdentDDL(`X"Y`) != `"X""Y"` || QuoteIdentDDL("simple") != "simple" {
		t.Fatal(p.IndexName())
	}
	if !SharesLeadingColumn(p.Cols, [][]string{nil, {"ID"}}) || SharesLeadingColumn(nil, [][]string{{"id"}}) || SharesLeadingColumn(p.Cols, [][]string{{"name"}}) {
		t.Fatal("wrong leading column")
	}
	if q := TableStatsSQL("p'ub", "it'em"); !strings.Contains(q, "p''ub") || !strings.Contains(q, "it''em") {
		t.Error(q)
	}
	if q := TableStatsSQL("", "items"); strings.Contains(q, "n.nspname =") {
		t.Error(q)
	}
}
