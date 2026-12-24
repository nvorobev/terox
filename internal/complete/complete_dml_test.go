package complete

import "testing"

func TestCompleteInsertColumnList(t *testing.T) {
	cat := sampleCatalog()
	r := Complete("insert into orders (", cat)
	for _, col := range []string{"id", "created_at", "user_id"} {
		if !has(r, col) {
			t.Errorf("insert column list should offer %q; got %v", col, displays(r))
		}
	}
	if has(r, "name") {
		t.Errorf("insert into orders(...) must not offer users.name; got %v", displays(r))
	}
	r2 := Complete("insert into orders (id, cr", cat)
	if !has(r2, "created_at") {
		t.Errorf("partial second column should complete created_at; got %v", displays(r2))
	}
}

func TestCompleteInsertColumnListSchemaQualified(t *testing.T) {
	cat := sampleCatalog()
	r := Complete("insert into archive.orders (", cat)
	if !has(r, "archived_at") {
		t.Errorf("insert into archive.orders(...) should offer archive.orders columns; got %v", displays(r))
	}
}

func TestCompleteDeleteUsingRelation(t *testing.T) {
	cat := sampleCatalog()
	r := Complete("delete from orders using us", cat)
	if !has(r, "users") {
		t.Errorf("DELETE ... USING should offer relations (users); got %v", displays(r))
	}
}

func TestCompleteDeleteUsingThenWhereColumns(t *testing.T) {
	cat := sampleCatalog()
	r := Complete("delete from orders o using users u where u.", cat)
	if !has(r, "name") {
		t.Errorf("alias from USING should resolve columns (users.name); got %v", displays(r))
	}
}

func TestCompleteMergeUsingRelation(t *testing.T) {
	cat := sampleCatalog()
	r := Complete("merge into orders using us", cat)
	if !has(r, "users") {
		t.Errorf("MERGE ... USING should offer relations (users); got %v", displays(r))
	}
}

func TestCompleteReturningColumns(t *testing.T) {
	cat := sampleCatalog()
	r := Complete("delete from orders where id = 1 returning ", cat)
	for _, col := range []string{"id", "created_at"} {
		if !has(r, col) {
			t.Errorf("RETURNING should offer target columns (%q); got %v", col, displays(r))
		}
	}
}

func TestCompleteJoinUsingIsColumns(t *testing.T) {
	// JOIN USING expects columns, unlike DELETE USING and MERGE USING.
	cat := sampleCatalog()
	r := Complete("select * from orders o join users u using (", cat)
	if has(r, "users") || has(r, "orders") {
		t.Errorf("JOIN ... USING (cols) must not offer relations; got %v", displays(r))
	}
	if !has(r, "id") {
		t.Errorf("JOIN ... USING (cols) should offer columns (id); got %v", displays(r))
	}
}
