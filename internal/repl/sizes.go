package repl

import (
	"fmt"
	"strconv"
	"strings"
)

var sizesHeaders = []string{"table", "total_size", "indexes_size", "dead_pct"}

func sizesSQL(limit int) string {
	return fmt.Sprintf(`SELECT n.nspname || '.' || c.relname AS "table",
       pg_size_pretty(pg_total_relation_size(c.oid)) AS total_size,
       pg_size_pretty(pg_indexes_size(c.oid)) AS indexes_size,
       CASE WHEN COALESCE(s.n_live_tup,0) + COALESCE(s.n_dead_tup,0) = 0 THEN '0%%'
            ELSE round(100.0 * COALESCE(s.n_dead_tup,0) / (COALESCE(s.n_live_tup,0) + COALESCE(s.n_dead_tup,0)), 1)::text || '%%' END AS dead_pct
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_stat_user_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r','p') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
ORDER BY pg_total_relation_size(c.oid) DESC
LIMIT %d`, limit)
}

func (r *REPL) doSizes(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: \\sizes [N]")
	}
	limit := 20
	if len(args) > 0 {
		n, err := strconv.Atoi(strings.TrimSpace(args[0]))
		if err != nil || n <= 0 {
			return fmt.Errorf("\\sizes: N must be a positive integer, got %q", args[0])
		}
		if n > 200 {
			n = 200
		}
		limit = n
	}
	return r.runDiagQuery(sizesSQL(limit), sizesHeaders)
}
