package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFourteenthConfigFailures(t *testing.T) {
	for _, key := range []string{"XDG_CONFIG_HOME", "HOME", "TEROX_CONFIG"} {
		t.Setenv(key, "")
	}
	if _, err := DefaultPath(); err == nil {
		t.Fatal("no home")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg, err := Load(path)
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err == nil {
		t.Fatal("blocked lock")
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err == nil {
		t.Fatal("overwrote directory")
	}
	if _, err := Load(path); err == nil {
		t.Fatal("read directory as configuration")
	}
}
