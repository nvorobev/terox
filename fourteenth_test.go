package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"terox/internal/config"
	"terox/internal/repl"
)

func TestFourteenthCLIExit(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{nil, 0}, {flag.ErrHelp, 0}, {os.ErrNotExist, 1}, {fmt.Errorf("query: %w", &repl.PartialError{Total: 2, Failed: 1}), 2},
	} {
		if n := exitCode(tc.err); n != tc.code {
			t.Error(tc, n)
		}
	}
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"terox", "--version"}
	main()
}

func TestFourteenthAddConfig(t *testing.T) {
	warning, bad := writeTempConfig(t, warningConfig), writeTempConfig(t, errorConfig)
	for _, tc := range []struct{ path, args, want string }{
		{warning, "", ""}, {warning, "--strict", "warning(s)"}, {warning, "--strict --allow-warning password-placeholder", ""},
		{bad, "", "error(s)"}, {warning, "--bogus", "flag provided"},
	} {
		called := false
		err := runWithWizard(append([]string{"-c", tc.path, "add"}, strings.Fields(tc.args)...), func(cfg *config.Config) (string, string, error) {
			called = true
			if cfg.Path() != tc.path {
				t.Fatal(cfg.Path())
			}
			return "svc", "sto", nil
		})
		if called == (tc.args == "--bogus") || (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Error(tc, err)
		}
	}
	abort := errors.New("cancelled")
	if err := runWithWizard([]string{"-c", warning, "add"}, func(*config.Config) (string, string, error) { return "", "", abort }); !errors.Is(err, abort) {
		t.Fatal(err)
	}
}
