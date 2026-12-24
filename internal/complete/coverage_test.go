package complete

import (
	"slices"
	"strings"
	"testing"
)

func TestCoverageCatalogCommands(t *testing.T) {
	c := &Catalog{Schemas: []string{"public", "pg_catalog"}, SearchPath: []string{"public"}, Relations: []Relation{{"public", "My Table", "r"}, {"pg_catalog", "pg_class", "r"}, {"public", "ignore_idx", "i"}, {"other", "only_here", "v"}}}
	c.Index()
	names := RelationArgCandidates(c)
	if !c.HasSchema("public") || !slices.Contains(names, `public."My Table"`) || !slices.Contains(names, `"My Table"`) || slices.Contains(names, "only_here") || slices.Contains(names, "pg_catalog") || slices.Contains(names, "ignore_idx") {
		t.Fatal(names)
	}
	c.IncludeSystem = true
	if !slices.Contains(RelationArgCandidates(c), "pg_class") {
		t.Fatal("system table absent")
	}
	const sql = `select a. from public."My Table" a`
	if refs := NeededColumnsAt(sql, len("select a."), c); len(refs) == 0 || refs[0].Name != "My Table" {
		t.Error(refs)
	}
	c.SetColumnsWithCoverage("public", "My Table", []Column{{Schema: "public", Relation: "My Table", Name: "id"}}, map[string]int{"id": 1})
	if !c.ColumnsLoaded("public", "My Table") {
		t.Fatal("columns not loaded")
	}
}
func TestCoverageRelationSpans(t *testing.T) {
	sql := `select 'имя', t.missing, missing from "Bad".missing join absent on true`
	spans := RelationIssueSpans(sql, []RelationIssue{{Schema: "Bad", Name: "missing"}, {Name: "absent"}})
	if len(spans) != 2 || sql[spans[0][0]:spans[0][1]] != `"Bad".missing` || sql[spans[1][0]:spans[1][1]] != "absent" {
		t.Fatal(spans)
	}
	if RelationIssueSpans(sql, nil) != nil || len(RelationIssueSpans("select a.b", []RelationIssue{{Name: "b"}})) > 0 {
		t.Fatal("false span")
	}
}

func TestCoverageSQLContexts(t *testing.T) {
	c := &Catalog{Schemas: []string{"public"}, SearchPath: []string{"public"}, Relations: []Relation{{"public", "orders", "r"}, {"public", "users", "r"}}}
	c.Index()
	for _, table := range []string{"orders", "users"} {
		c.SetColumnsWithCoverage("public", table, []Column{{Schema: "public", Relation: table, Name: "owner_id"}}, nil)
	}
	for _, tc := range []struct{ sql, want string }{
		{"select 1 order by 1 nulls f", "first"}, {"select 1 union a", "all"}, {"insert i", "into"}, {"delete f", "from"},
		{"select * from orders left o", "outer join"}, {"select * from orders cross j", "join"}, {"create table t (id int primary k", "key"},
		{"select x is not n", "null"}, {"create mat", "materialized view"}, {"explain ana", "analyze"},
		{"insert into ord", "orders"}, {"truncate ord", "orders"}, {"table ord", "orders"}, {"select * from users join ord", "orders"},
		{"create table t (id int references ord", "orders"}, {"select * from orders group by own", "owner_id"}, {"select * from orders order by own", "owner_id"},
		{"select * from orders having own", "owner_id"}, {"select * from orders join users on own", "owner_id"},
		{"insert into public.orders (own", "owner_id"}, {"insert into orders (owner_id) values (1) on conflict (own", "owner_id"},
		{"select * from (select distinct on (id) id as thing from users) as grouped where grouped.thi", "thing"},
		{"select * from (select 1, 2) as t(a,b) where t.b", "b"},
	} {
		t.Run(tc.sql, func(t *testing.T) {
			result := Complete(tc.sql, c)
			for _, candidate := range result.Candidates {
				if candidate.Display == tc.want || candidate.Insert == tc.want {
					if !strings.HasPrefix(tc.want, tc.sql[result.ReplaceStart:]) {
						t.Fatal(result.ReplaceStart)
					}
					return
				}
			}
			t.Errorf("want %q, got %v", tc.want, result.Candidates)
		})
	}
}
