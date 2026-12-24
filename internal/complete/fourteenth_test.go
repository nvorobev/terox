package complete

import (
	"reflect"
	"testing"
)

func TestFourteenthCompletion(t *testing.T) {
	cat := &Catalog{Schemas: []string{"public"}, SearchPath: []string{"public"}, Relations: []Relation{{"public", "t", "r"}}}
	const sql = "select * from t a join t b on a.id=b.id where "
	for _, pos := range []int{-5, 999} {
		expected := sql
		if pos < 0 {
			expected = ""
		}
		if !reflect.DeepEqual(CompleteAt(sql, pos, nil), Complete(expected, nil)) {
			t.Fatal(pos)
		}
		if refs := NeededColumnsAt(sql, pos, nil); len(refs) > 0 {
			t.Error(refs)
		}
	}
	refs := NeededColumnsAt(sql, 999, cat)
	if len(refs) != 1 || refs[0].Name != "t" {
		t.Fatal(refs)
	}
	for _, q := range []string{"with cte as (select 1) select * from cte where ", "select * from unknown_table where ", "select * from (select 1) d where "} {
		if refs := NeededColumns(q, cat); len(refs) != 0 {
			t.Error(q, refs)
		}
	}
}
func TestFourteenthObjectOrder(t *testing.T) {
	c := []Candidate{{Kind: KFunction, Display: "function"}, {Kind: KSchema, Display: "schema"}, {Display: "other"}}
	for _, k := range []string{"S", "p", "r", "f", "m", "v", "i", "?"} {
		c = append(c, Candidate{Kind: KRelation, Detail: relKindName(k) + " public", Display: relKindName(k)})
	}
	c = append(c, Candidate{Kind: KRelation, Detail: "table public", Display: "A"})
	sortByTypeName(c)
	for i, want := range []string{"A", "table", "partitioned", "view", "matview", "foreign", "sequence", "index", "relation", "function", "schema", "other"} {
		if c[i].Display != want {
			t.Fatal(i, c)
		}
	}
}
