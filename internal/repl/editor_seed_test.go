package repl

import (
	"strings"
	"testing"
)

func TestEditInEditorSeeds(t *testing.T) {
	t.Setenv("VISUAL", "true")
	t.Setenv("EDITOR", "true")
	r := &REPL{}
	got, err := r.editInEditor("select * from big_table where id = 1;")
	if err != nil {
		t.Fatalf("editInEditor: %v", err)
	}
	if strings.TrimSpace(got) != "select * from big_table where id = 1;" {
		t.Errorf("seed not round-tripped, got %q", got)
	}
}

func TestEditInEditorEmptySeed(t *testing.T) {
	t.Setenv("VISUAL", "true")
	t.Setenv("EDITOR", "true")
	r := &REPL{}
	got, err := r.editInEditor("")
	if err != nil {
		t.Fatalf("editInEditor: %v", err)
	}
	if strings.TrimSpace(got) != "" {
		t.Errorf("empty seed should yield empty content, got %q", got)
	}
}
