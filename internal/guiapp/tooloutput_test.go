package guiapp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"terox/internal/render"
)

func TestToolOutputKeepsTablesAsDataInReadingOrder(t *testing.T) {
	out := &toolOutput{}
	if _, err := fmt.Fprintln(out, "before"); err != nil {
		t.Fatal(err)
	}
	render.Table(out, []string{"shard", "count"}, [][]string{{"shard_0/db", "3"}, {"shard_1/db", "5"}}, "TOTAL: 8 across 2 shard(s)")

	response := out.response("all")
	if len(response.Blocks) != 3 {
		t.Fatalf("blocks: %+v", response.Blocks)
	}
	if response.Blocks[0].Kind != "text" || response.Blocks[0].Text != "before" {
		t.Fatalf("leading text: %+v", response.Blocks[0])
	}
	table := response.Blocks[1]
	if table.Kind != "table" || strings.Join(table.Columns, ",") != "shard,count" || len(table.Rows) != 2 || table.Rows[1][1] != "5" {
		t.Fatalf("table: %+v", table)
	}
	if response.Blocks[2].Text != "TOTAL: 8 across 2 shard(s)" {
		t.Fatalf("footer: %+v", response.Blocks[2])
	}
	// The plain transcript is still what the terminal shows, table included.
	for _, want := range []string{"before", "shard_1/db", "TOTAL: 8"} {
		if !strings.Contains(response.Text, want) {
			t.Fatalf("transcript misses %q:\n%s", want, response.Text)
		}
	}
}

func TestRunsOverlapAndCancelIndependently(t *testing.T) {
	s := &Service{}
	first, doneFirst, err := s.beginRun(context.Background(), "tab-1", false)
	if err != nil {
		t.Fatal(err)
	}
	second, doneSecond, err := s.beginRun(context.Background(), "tab-2", false)
	if err != nil {
		t.Fatalf("a second read must be allowed: %v", err)
	}
	if _, _, err := s.beginRun(context.Background(), "tab-1", false); err == nil {
		t.Fatal("the same run id must not start twice")
	}
	if !s.Cancel("tab-1") || first.Err() == nil || second.Err() != nil {
		t.Fatalf("cancel must stop only tab-1: first=%v second=%v", first.Err(), second.Err())
	}
	doneFirst()
	if s.Cancel("tab-1") {
		t.Fatal("a finished run cannot be cancelled")
	}
	_, doneWrite, err := s.beginRun(context.Background(), "write-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.beginRun(context.Background(), "write-2", true); err == nil {
		t.Fatal("two writes must not overlap")
	}
	doneWrite()
	doneSecond()
	if len(s.runs) != 0 || s.running {
		t.Fatalf("registry not cleaned: %v running=%v", s.runs, s.running)
	}
}
