package render

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestMergedIntervalPostgresOrder(t *testing.T) {
	iv := func(months, days int32, us int64) pgtype.Interval {
		return pgtype.Interval{Months: months, Days: days, Microseconds: us, Valid: true}
	}
	rows := [][]any{{iv(12, 0, 0), 5}, {iv(0, 2, 0), 2}, {iv(0, 0, -1), 0}, {iv(1, -29, 0), 1}, {iv(0, 30, 0), 3}, {iv(1, 0, 0), 4}, {iv(2147483647, 0, 0), 6}, {nil, 7}}
	for i, desc := range []bool{false, true} {
		if err := SortMerged([]string{"v", "n"}, rows, "v", desc); err != nil {
			t.Fatal(err)
		}
		order := [][]int{{0, 1, 2, 3, 4, 5, 6, 7}, {6, 5, 3, 4, 2, 1, 0, 7}}[i]
		for j, want := range order {
			if rows[j][1] != want {
				t.Fatalf("desc=%t got %v", desc, rows)
			}
		}
	}
}
