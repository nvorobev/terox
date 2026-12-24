package repl

import "testing"

func TestValidateGUIReadOnlyCommandGuardsSideEffects(t *testing.T) {
	allowed := []string{`\ping`, `\heal`, `\explain select 1`, `\i migration.sql`, `\statements snapshot`, `\statements diff`}
	for _, command := range allowed {
		if err := validateGUIReadOnlyCommand(command); err != nil {
			t.Errorf("%s: unexpected error: %v", command, err)
		}
	}
	blocked := []string{
		`\heal --apply`,
		`\explain analyze select 1`,
		`\explain --first analyze select 1`,
		`\explain analyse select 1`,
		`\explain save base analyze select 1`,
		`\explain -f /etc/passwd`,
		`\i --allowed migration.sql`,
		"\\i\t--allowed migration.sql",
		`\i "--allowed" migration.sql`,
		`\terminate 123`,
	}
	for _, command := range blocked {
		if err := validateGUIReadOnlyCommand(command); err == nil {
			t.Errorf("%s: expected guarded-flow refusal", command)
		}
	}
}

func TestGUIBindParamsUsesCLIRules(t *testing.T) {
	sqlText := `select * from items where id=:id and owner=:owner and casted::text=':ignored'`
	params := GUIQueryParams(sqlText)
	if len(params) != 2 || params[0] != "id" || params[1] != "owner" {
		t.Fatalf("unexpected params: %#v", params)
	}
	got := GUIBindParams(sqlText, map[string]string{"id": "42", "owner": "O'Reilly"})
	want := `select * from items where id=42 and owner='O''Reilly' and casted::text=':ignored'`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
