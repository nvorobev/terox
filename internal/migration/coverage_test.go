package migration

import (
	"strings"
	"testing"
)

func TestCoveragePlanBody(t *testing.T) {
	for _, tc := range []struct{ sql, want string }{
		{"-- empty", "empty"}, {"drop database bad", "forbidden"}, {"vacuum;select 1", "mixed"}, {"begin;select 1;commit", "BEGIN"}, {"set search_path = public", ""}, {"vacuum", "time bound"},
	} {
		if _, err := PlanBody(tc.sql, true); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Error(tc.sql, err)
		}
	}
	for _, sql := range []string{"vacuum", "create index concurrently x on t(id)", "create table t(id int)"} {
		p, err := PlanBody(sql, false)
		if err != nil || len(p.Statements) != 1 {
			t.Error(sql, p, err)
		}
	}
}
