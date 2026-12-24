package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCoverageConfigResolution(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("TEROX_CONFIG", "")
	check := func(arg, want string) {
		t.Helper()
		got, err := ResolvePath(arg)
		if err != nil || got != want {
			t.Fatal(got, err, want)
		}
	}
	check("", filepath.Join(dir, ".config", "terox", "config.yaml"))
	t.Setenv("XDG_CONFIG_HOME", dir)
	p := filepath.Join(dir, "terox", "config.yaml")
	check("", p)
	cfg, err := Load(p)
	if !os.IsNotExist(err) || cfg.Path() != p || !cfg.AutoKeymapEnabled() || !cfg.StopWritesOnError() {
		t.Fatal(err)
	}
	cfg.WriteErrorMode = "continue"
	if cfg.StopWritesOnError() {
		t.Fatal("wrong stop policy")
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config.yaml", []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	check("", filepath.Join(wd, "config.yaml"))
	t.Setenv("TEROX_CONFIG", "explicit.yaml")
	check("", "explicit.yaml")
	check("flag.yaml", "flag.yaml")
	if p, err := DefaultPath(); err != nil || p != "explicit.yaml" {
		t.Fatal(p, err)
	}
}

func TestCoverageConfigGuards(t *testing.T) {
	c := &Config{WriteModeDefault: true, WriteErrorMode: "invalid", QueryTimeout: 1, StatementTimeout: "2147483648ms", Services: map[string]*Service{"empty": nil, "svc": {Storages: map[string]*Storage{"prod": {Prod: true, Count: 2, SSLMode: "bogus"}}}}}
	if c.IsEmpty() || c.MaxRowsValue() != 1000 || c.ProbeConcurrency(0) != 1 || c.Concurrency(0) != 1 {
		t.Fatal("invalid fallback")
	}
	codes := map[string]bool{}
	for _, f := range c.Findings() {
		codes[f.Code] = f.IsError()
	}
	for code, want := range map[string]bool{"write-mode-default-prod": false, "host-template-empty": true, "invalid-sslmode": true, "count-no-placeholder": false, "pg-duration-invalid": true, "query-timeout-low": false, "write-error-mode-invalid": true} {
		if got, ok := codes[code]; !ok || got != want {
			t.Error(code, codes)
		}
	}
	if err := c.Save(); err == nil {
		t.Fatal("saved without path")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if ExpandUserPath("~") != home || ExpandUserPath("~/cert") != filepath.Join(home, "cert") || !isLoopbackHostTemplate(" LOCALHOST ") {
		t.Fatal(home)
	}
	path := filepath.Join(home, "config.yaml")
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"query_timeout: soon", "query_timeout: [2s]"} {
		write(bad)
		if _, err := Load(path); err == nil {
			t.Error(bad)
		}
	}
	write("query_timeout: ''\n")
	current, err := Load(path)
	if err != nil || current.QueryTimeout <= 0 {
		t.Fatal(err)
	}
	write("max_rows: 456\n")
	if err := current.Save(); err == nil {
		t.Error("overwrote a concurrent edit")
	}
	newer, err := Load(path)
	if err != nil || newer.MaxRowsValue() != 456 {
		t.Fatal(err)
	}
	if err := (&Config{path: filepath.Join(path, "x")}).Save(); err == nil {
		t.Fatal("saved to non-directory")
	}
	for _, pair := range [][2]string{{"[", "{}"}, {"{}", "["}, {"", "{}"}} {
		if _, err := mergeYAMLComments([]byte(pair[0]), []byte(pair[1])); err == nil {
			t.Error(pair)
		}
	}
}

func TestCoverageSequentialMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("fanout_mode: ' SeQuential '\nfanout_concurrency: 3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Concurrency(12) != 1 || cfg.FanoutMode != "sequential" || cfg.ProbeConcurrency(12) != 3 {
		t.Errorf("%q: concurrency=%d probe=%d", cfg.FanoutMode, cfg.Concurrency(12), cfg.ProbeConcurrency(12))
	}
	if (&Config{FanoutMode: " sequential "}).Concurrency(4) != 1 {
		t.Error("untrimmed mode ran in parallel")
	}
}
