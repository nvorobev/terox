package guiapp

import (
	"os"
	"path/filepath"
	"testing"
)

func testService(t *testing.T, migrationTimeout string) *Service {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `statement_timeout: 500ms
lock_timeout: 100ms
query_timeout: 2s
migration_timeout: ` + migrationTimeout + `
services:
  item:
    storages:
      prod_demo:
        host_template: localhost
        db_template: shard_{p}
        port: 5432
        user: test
        password: test
        count: 4
        migration_role: writer
        prod: true
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	return svc
}

func TestPlanQueryReadAndGuardedWrite(t *testing.T) {
	svc := testService(t, "30m")
	read, err := svc.PlanQuery(QueryRequest{Service: "item", Storage: "prod_demo", Selector: "0,2", SQL: "select 1"})
	if err != nil {
		t.Fatal(err)
	}
	if read.IsWrite || read.TargetCount != 2 || read.Confirmation != "" {
		t.Fatalf("unexpected read plan: %+v", read)
	}

	blocked, err := svc.PlanQuery(QueryRequest{Service: "item", Storage: "prod_demo", Selector: "all", SQL: "update t set x=1 where id=1"})
	if err != nil {
		t.Fatal(err)
	}
	if !blocked.Refused {
		t.Fatalf("write mode off must refuse: %+v", blocked)
	}

	notLeased, err := svc.PlanQuery(QueryRequest{Service: "item", Storage: "prod_demo", Selector: "all", SQL: "update t set x=1 where id=1", WriteMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if !notLeased.Refused {
		t.Fatalf("a write flag without an enabled write lease must refuse: %+v", notLeased)
	}
	if err := svc.EnableWrite("item", "prod_demo"); err != nil {
		t.Fatal(err)
	}
	write, err := svc.PlanQuery(QueryRequest{Service: "item", Storage: "prod_demo", Selector: "all", SQL: "update t set x=1 where id=1", WriteMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if write.Refused || !write.IsWrite || write.Confirmation != "prod_demo" || write.TargetCount != 4 {
		t.Fatalf("unexpected guarded write plan: %+v", write)
	}
}

func TestPlanQueryNonTransactionalProdNeedsDeadline(t *testing.T) {
	svc := testService(t, "0s")
	if err := svc.EnableWrite("item", "prod_demo"); err != nil {
		t.Fatal(err)
	}
	plan, err := svc.PlanQuery(QueryRequest{Service: "item", Storage: "prod_demo", Selector: "all", SQL: "drop index concurrently if exists public.x", WriteMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Refused || !plan.NonTransactional {
		t.Fatalf("unbounded non-transactional prod migration must be refused: %+v", plan)
	}
}

func TestUpdateSettingsAppliesAndBacksUpConfig(t *testing.T) {
	svc := testService(t, "30m")
	before, err := os.ReadFile(svc.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	response, err := svc.UpdateSettings(SettingsUpdateRequest{
		RuntimeSettings: RuntimeSettings{
			StatementTimeout: "750ms", LockTimeout: "150ms", QueryTimeout: "4s", MigrationTimeout: "45m",
			MaxRows: 250, FanoutMode: "parallel", FanoutConcurrency: 3, WriteErrorMode: "stop", WriteModeDefault: true,
		},
		Persist: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Settings.StatementTimeout != "750ms" || response.Settings.QueryTimeout != "4s" || response.Settings.MaxRows != 250 {
		t.Fatalf("unexpected settings response: %+v", response.Settings)
	}
	backup, err := os.ReadFile(response.BackupPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != string(before) {
		t.Fatal("config backup does not match the pre-save config")
	}
	reloaded, err := svc.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.StatementTimeout != "750ms" || reloaded.MaxRows != 250 || !reloaded.WriteModeDefault {
		t.Fatalf("persisted settings were not reloaded: %+v", reloaded)
	}
}

func TestUpdateSettingsRejectsInvalidDuration(t *testing.T) {
	svc := testService(t, "30m")
	_, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: RuntimeSettings{
		StatementTimeout: "nope", QueryTimeout: "4s", MigrationTimeout: "30m",
		FanoutMode: "parallel", WriteErrorMode: "stop",
	}})
	if err == nil {
		t.Fatal("invalid statement_timeout must be rejected")
	}
}

func TestDefaultSettingsCanBeAppliedWithoutChangingWriteErrorMode(t *testing.T) {
	svc := testService(t, "30m")
	settings, err := svc.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if settings.WriteErrorMode != "stop" {
		t.Fatalf("default write_error_mode = %q, want stop", settings.WriteErrorMode)
	}
	settings.StatementTimeout = "750ms"
	if _, err := svc.UpdateSettings(SettingsUpdateRequest{RuntimeSettings: settings}); err != nil {
		t.Fatalf("settings returned by Settings must be valid for UpdateSettings: %v", err)
	}
}

func TestAddClusterPreviewsBacksUpAndPersists(t *testing.T) {
	svc := testService(t, "30m")
	req := ClusterRegistration{
		Service: "demo-catalog", Storage: "prod_demo_new",
		FirstHost: "pg-node001", LastHost: "pg-node032",
		Port: 5432, Database: "master", User: "tester", PasswordEnv: "TEROX_TEST_PASSWORD",
		SSLMode: "disable", Confirmation: "add",
	}
	preview, err := svc.AddCluster(req)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Count != 32 || preview.HostTemplate != "pg-node{p1:03}" {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if _, err := os.Stat(preview.BackupPath); err != nil {
		t.Fatalf("backup was not created: %v", err)
	}
	reloaded, err := svc.Reload()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, service := range reloaded.Services {
		for _, storage := range service.Storages {
			if service.Name == req.Service && storage.Name == req.Storage && storage.Count == 32 {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("added cluster was not persisted")
	}
}

func TestPlanMatchesReadBoundaries(t *testing.T) {
	svc := testService(t, "5s")
	for _, sql := range []string{"", "-- nothing", "select 1; select 2", "select 1; -- end"} {
		plan, err := svc.PlanQuery(QueryRequest{Service: "item", Storage: "prod_demo", Selector: "0", SQL: sql})
		if err != nil || plan.Refused != (sql != "select 1; -- end") {
			t.Errorf("%q plan=%+v err=%v", sql, plan, err)
		}
	}
}
