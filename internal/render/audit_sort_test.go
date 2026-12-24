package render

import (
	"fmt"
	"math"
	"testing"
)

func TestExactMergeSort(t *testing.T) {
	for _, pair := range [][2]any{{int64(9007199254740992), int64(9007199254740993)}, {int64(-9223372036854775808), int64(-9223372036854775807)}, {"1234567890123456789.001", "1234567890123456789.002"}} {
		rows := [][]any{{pair[1]}, {pair[0]}}
		for i, desc := range []bool{false, true} {
			if err := SortMerged([]string{"id"}, rows, "id", desc); err != nil || rows[0][0] != pair[i] {
				t.Fatal(err, rows)
			}
		}
	}
}

func TestSpecialNumberOrder(t *testing.T) {
	rows := [][]any{{nil}, {math.NaN()}, {1.0}, {math.Inf(1)}, {math.Inf(-1)}, {"Inf"}}
	for _, desc := range []bool{false, true} {
		if err := SortMerged([]string{"n"}, rows, "n", desc); err != nil {
			t.Fatal(err)
		}
		want := "[[-Inf] [1] [+Inf] [NaN] [Inf] [<nil>]]"
		if desc {
			want = "[[NaN] [+Inf] [1] [-Inf] [Inf] [<nil>]]"
		}
		if fmt.Sprint(rows) != want {
			t.Fatal(rows)
		}
	}
}

func TestExactAggregate(t *testing.T) {
	for _, tc := range []struct {
		a, b     any
		expected string
	}{
		{"9007199254740993.1", "9007199254740993.1", "18014398509481986.2"},
		{int64(math.MinInt64), int64(-1), "-9223372036854775809"},
		{"1e-20", "0.1", "0.10000000000000000001"},
	} {
		_, rows := Aggregate([]string{"shard", "n"}, [][]any{{"a", tc.a}, {"b", tc.b}})
		if fmt.Sprint(rows[0][0]) != tc.expected {
			t.Fatal(rows)
		}
	}
}
