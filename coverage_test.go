package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Use ordinary files rather than pipes: even a long usage message must not block.
func runCLI(t *testing.T, input string, args ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	in, err := os.Create(filepath.Join(dir, "input"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := in.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, err = in.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err = in.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := out.Close(); err != nil {
			t.Error(err)
		}
	}()
	oldIn, oldOut := os.Stdin, os.Stdout
	defer func() { os.Stdin, os.Stdout = oldIn, oldOut }()
	os.Stdin, os.Stdout = in, out
	runErr := run(args)
	data, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data), runErr
}

func TestCoverageCLIValidation(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if s, err := runCLI(t, "", "--version"); err != nil || !strings.Contains(s, version) {
		t.Fatal(s, err)
	}
	warning, bad := writeTempConfig(t, warningConfig), writeTempConfig(t, errorConfig)
	for _, args := range [][]string{{"-c", filepath.Join(t.TempDir(), "missing.yaml"), "validate"}, {"-c", warning, "-t", "missing/target/0"}, {"-c", warning, "--allow-warning", "unknown", "-t", "missing/target/0"}} {
		if _, err := runCLI(t, "", args...); err == nil {
			t.Error(args)
		}
	}
	for _, tc := range []struct {
		path, args, fragment string
		ok                   bool
	}{
		{warning, "validate", "warning [password-placeholder]", true},
		{warning, "validate --strict", "warning [password-placeholder]", false},
		{warning, "validate --strict --allow-warning password-placeholder --allow-warning missing", "override [password-placeholder]", true},
		{warning, "--allow-warning password-placeholder validate --json --strict", "overrides", true},
		{warning, "validate --strict --json", "password-placeholder", false},
		{bad, "validate --json", "max_rows", false},
		{bad, "validate", "ERROR", false},
		{warning, "version", "terox", true},
	} {
		out, err := runCLI(t, "", append([]string{"-c", tc.path}, strings.Fields(tc.args)...)...)
		if (err == nil) != tc.ok || !strings.Contains(out, tc.fragment) {
			t.Errorf("%s: %v %s", tc.args, err, out)
		}
		if strings.Contains(tc.args, "--json") {
			var report struct {
				OK                  bool
				Errors, Warnings    []string
				Overrides, Findings []map[string]any
			}
			if json.Unmarshal([]byte(out), &report) != nil || report.OK != tc.ok || report.Errors == nil || report.Warnings == nil || report.Findings == nil || report.Overrides == nil {
				t.Error(out)
			}
		}
	}
	for _, args := range []string{"", "add --oops", "add extra", "query", "query --oops", "query -t x", "query -t x select --strict", "plan", "plan -t x", "plan -t x select --analyze", "plan --oops", "plan -t x select", "migrate", "migrate --oops", "migrate -t x", "migrate -t x file.sql --batch", "migrate -t x file.sql", "validate extra", "validate --oops", "invalid"} {
		if _, err := runCLI(t, "", append([]string{"-c", bad}, strings.Fields(args)...)...); err == nil {
			t.Errorf("%q accepted", args)
		}
	}
}

func TestLiveCoverageCLI(t *testing.T) {
	if os.Getenv("TEROX_LIVE") == "" {
		t.Skip("live fixture")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := writeTempConfig(t, `services:
  audit:
    storages:
      local:
        host_template: localhost
        db_template: shard_{p}
        port: 55432
        user: postgres
        sslmode: disable
        count: 3
`)
	file := filepath.Join(t.TempDir(), "preview.sql")
	if err := os.WriteFile(file, []byte("create table coverage_preview(id int);"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		stdin, want string
		args        []string
	}{
		{"select count(*) as n from items.users", "50", []string{"query", "--format", "csv"}},
		{"", `"Analyzed": true`, []string{"plan", "--analyze", "select 42"}},
		{"", "coverage_preview", []string{"migrate", "--canary", "--batch", "1", file}},
		{"", `"not_applied": true`, []string{"query", "--format", "json", "select to_regclass('coverage_preview') is null as not_applied"}},
	} {
		out, err := runCLI(t, tc.stdin, append([]string{"-c", path, "-t", "audit/local/all"}, tc.args...)...)
		if err != nil || !strings.Contains(out, tc.want) || (tc.args[0] == "query" && strings.Count(out, tc.want) != 3) {
			t.Error(tc.args, err, out)
		}
	}
}

func TestCoverageMainHelp(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	for _, arg := range []string{"-h", "version"} {
		os.Args = []string{"terox", arg}
		main()
	}
}
