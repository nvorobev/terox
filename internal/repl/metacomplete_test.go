package repl

import (
	"io"
	"strings"
	"testing"

	"terox/internal/complete"
	"terox/internal/config"
)

func metaCompleterWithCat() *completer {
	cat := &complete.Catalog{
		SearchPath: []string{"public"},
		Schemas:    []string{"public", "items"},
		Relations: []complete.Relation{
			{Schema: "public", Name: "orders", Kind: "r"},
			{Schema: "items", Name: "users", Kind: "r"},
			{Schema: "items", Name: "items", Kind: "r"},
			{Schema: "items", Name: "users_idx", Kind: "i"},
		},
		Reserved: map[string]bool{},
		Shards:   1,
	}
	r := &REPL{out: io.Discard, suggest: true, cfg: &config.Config{}}
	r.catalog = cat
	// Populate the key cache without a database connection.
	r.pkCache = map[string][]string{
		"items\x00items": {"item_id"},
		"\x00orders":     {"id"},
	}
	r.comp = newCompleter(r)
	return r.comp
}

func has(subs []string, want string) bool {
	for _, s := range subs {
		if s == want {
			return true
		}
	}
	return false
}

func TestMetaTableArgCompletion(t *testing.T) {
	c := metaCompleterWithCat()
	subs, _ := c.suggestions(`\count `, len(`\count `))
	for _, want := range []string{"orders", "items.users", "items", "public"} {
		if !has(subs, want) {
			t.Errorf(`\count should suggest %q; got %v`, want, subs)
		}
	}
	// An unqualified name must not resolve to a table outside the search path.
	if has(subs, "users") {
		t.Errorf("bare non-search-path table 'users' should not be offered: %v", subs)
	}
	if has(subs, "items.users_idx") {
		t.Errorf("index should not be offered as a table: %v", subs)
	}
	subs2, _ := c.suggestions(`\find items.`, len(`\find items.`))
	if !has(subs2, "users") {
		t.Errorf(`\find items. should suggest 'users'; got %v`, subs2)
	}
	subs3, _ := c.suggestions(`\diff or`, len(`\diff or`))
	if !has(subs3, "ders") {
		t.Errorf(`\diff or → should complete 'orders'; got %v`, subs3)
	}
}

func TestMetaPkeyArgCompletion(t *testing.T) {
	c := metaCompleterWithCat()
	subs, _ := c.suggestions(`\find items.items.`, len(`\find items.items.`))
	if !has(subs, "item_id") {
		t.Errorf(`\find items.items. should drill to pkey 'item_id'; got %v`, subs)
	}
	subs2, _ := c.suggestions(`\count orders.`, len(`\count orders.`))
	if !has(subs2, "id") {
		t.Errorf(`\count orders. should drill to pkey 'id'; got %v`, subs2)
	}
	subs3, _ := c.suggestions(`\diff items.items.`, len(`\diff items.items.`))
	if has(subs3, "item_id") {
		t.Errorf(`\diff must not offer pkey columns; got %v`, subs3)
	}
}

func TestParsePkeyShorthand(t *testing.T) {
	cases := []struct {
		args                         []string
		ok                           bool
		schema, table, col, tableTok string
		cond                         string
	}{
		{[]string{"items.items.item_id=100"}, true, "items", "items", "item_id", "items.items", "item_id=100"},
		{[]string{"orders.id=5"}, true, "", "orders", "id", "orders", "id=5"},
		{[]string{"items.items.item_id", "=", "100"}, true, "items", "items", "item_id", "items.items", "item_id=100"},
		{[]string{"items.users", "id", "=", "200"}, false, "", "", "", "", ""},
		{[]string{"items.users"}, false, "", "", "", "", ""},
		{[]string{"a.b.c.d=1"}, false, "", "", "", "", ""},
	}
	for _, tc := range cases {
		sh, ok := parsePkeyShorthand(tc.args)
		if ok != tc.ok {
			t.Errorf("parsePkeyShorthand(%v) ok=%v, want %v", tc.args, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if sh.schema != tc.schema || sh.table != tc.table || sh.col != tc.col ||
			sh.tableTok != tc.tableTok || sh.cond != tc.cond {
			t.Errorf("parsePkeyShorthand(%v) = %+v, want schema=%q table=%q col=%q tableTok=%q cond=%q",
				tc.args, sh, tc.schema, tc.table, tc.col, tc.tableTok, tc.cond)
		}
	}
}

func TestResolvePkeyShorthand(t *testing.T) {
	r := &REPL{out: io.Discard, pkCache: map[string][]string{"items\x00items": {"item_id"}}}
	got, err := r.resolvePkeyShorthand([]string{"items.items.item_id=100"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 || got[0] != "items.items" || got[1] != "item_id=100" {
		t.Errorf("rewrite = %v, want [items.items item_id=100]", got)
	}
	if _, err := r.resolvePkeyShorthand([]string{"items.items.name=x"}); err == nil {
		t.Errorf("expected refusal for non-pkey column")
	}
	got2, err := r.resolvePkeyShorthand([]string{"items.items", "id=1"})
	if err != nil || len(got2) != 2 || got2[0] != "items.items" {
		t.Errorf("ordinary form should pass through; got %v err %v", got2, err)
	}
	for _, bad := range [][]string{
		{"items.items.item_id=100", "or", "name='x'"},
		{"items.items.item_id=1", "union", "select", "1"},
		{"items.items.item_id=(select", "1)"},
		{"items.items.item_id=1)or(1=1"},
		{"items.items.item_id="},
	} {
		if _, err := r.resolvePkeyShorthand(bad); err == nil {
			t.Errorf("non-literal key value must be refused: %v", bad)
		}
	}
	// Boolean operators inside a quoted value are data, not a compound predicate.
	if _, err := r.resolvePkeyShorthand([]string{"items.items.item_id='a or b'"}); err != nil {
		t.Errorf("and/or inside a string literal should be allowed: %v", err)
	}
	for _, ok := range [][]string{
		{"items.items.item_id=100"}, {"items.items.item_id>=5"},
		{"items.items.item_id='abc'"}, {"items.items.item_id", "=", "null"},
	} {
		if _, err := r.resolvePkeyShorthand(ok); err != nil {
			t.Errorf("simple literal value should be allowed %v: %v", ok, err)
		}
	}
	_, err = r.resolvePkeyShorthand([]string{"items.items.item_id"})
	if err == nil || !strings.Contains(err.Error(), "provide a primary key value") {
		t.Errorf("missing-value shorthand should hint to add a value; got %v", err)
	}
}

// TestCompletionUnicodeCursor checks the conversion
// from editor rune positions to SQL byte offsets.
func TestCompletionUnicodeCursor(t *testing.T) {
	c := metaCompleterWithCat()
	line := "select 'мир' from o" // Three Cyrillic runes occupy six bytes.
	rl := []rune(line)
	out, _ := c.Do(rl, len(rl))
	var subs []string
	for _, r := range out {
		subs = append(subs, string(r))
	}
	if !has(subs, "rders") {
		t.Errorf("unicode prefix broke FROM completion; got %v", subs)
	}
}
