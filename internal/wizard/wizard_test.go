package wizard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"terox/internal/config"
)

func TestSaveStorageDoesNotOverwriteOrMutateOnFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg, err := config.Load(path)
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	st := &config.Storage{HostTemplate: "localhost", DBTemplate: "postgres", Port: 5432, User: "user", Count: 1, SSLMode: "disable"}
	if err = saveStorage(cfg, "svc", "one", st); err != nil {
		t.Fatal(err)
	}
	if err = saveStorage(cfg, "svc", "one", &config.Storage{}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal(err)
	}
	disk, err := config.Load(path)
	if err != nil || disk.Services["svc"].Storages["one"].User != "user" {
		t.Fatal(err, disk)
	}
	bad := &config.Config{}
	bad.Defaults()
	bad.Services = cfg.Services
	if err = saveStorage(bad, "svc", "two", st); err == nil || !strings.Contains(err.Error(), "save config") {
		t.Fatal(err)
	}
	if len(cfg.Services["svc"].Storages) != 1 || len(bad.Services["svc"].Storages) != 1 {
		t.Fatal("failed save changed live config")
	}
}
