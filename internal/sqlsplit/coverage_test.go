package sqlsplit

import "testing"

func TestCoverageTermination(t *testing.T) {
	for sql, want := range map[string]bool{"-- ;": false, "select ';'": false, "select 1; /* unfinished": false, "select 1; /* closed */ -- ok": true, "select 1;select $$;$$": false, "select 1;\n": true} {
		if Terminated(sql) != want {
			t.Error(sql)
		}
	}
}
