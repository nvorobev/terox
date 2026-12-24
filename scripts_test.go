package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLiveDBLeavesUnownedFilesAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixtures")
	}
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "keep")
	if err := os.WriteFile(sentinel, []byte("expected"), 0600); err != nil {
		t.Fatal(err)
	}
	down := func() error {
		cmd := exec.Command("sh", "scripts/live-db.sh", "down")
		cmd.Env = append(os.Environ(), "TEROX_LIVE_DIR="+dir)
		return cmd.Run()
	}
	if err := down(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "expected" {
		t.Fatal("unrelated directory removed", err)
	}
	child := filepath.Join(dir, "terox-postgres")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if down() == nil {
		t.Fatal("unmarked directory accepted")
	}
	if _, err := os.Stat(child); err != nil {
		t.Fatal(err)
	}
}

func TestMakeDoesNotUninstallBeforeBuildOrWalkPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Makefile")
	}
	for _, target := range []string{"all", "uninstall"} {
		cmd := exec.Command("make", "-n", target, "BINDIR="+t.TempDir())
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(output))
		}
		plan := string(output)
		if target == "all" && (strings.Contains(plan, " uninstall") || !strings.Contains(plan, "go build")) {
			t.Fatal(plan)
		}
		if target == "uninstall" && (strings.Contains(plan, "$PATH") || strings.Contains(plan, "GOBIN")) {
			t.Fatal(plan)
		}
	}
}
