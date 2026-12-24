package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"terox/internal/guiapp"
)

func TestCoverageDesktopShutdown(t *testing.T) {
	a := NewApp()
	t.Setenv("TEROX_CONFIG", filepath.Join(t.TempDir(), "bad.yaml"))
	if err := os.WriteFile(os.Getenv("TEROX_CONFIG"), []byte("services: ["), 0600); err != nil {
		t.Fatal(err)
	}
	a.startup(t.Context())
	if _, err := a.Bootstrap(); err == nil || !strings.Contains(err.Error(), "bad.yaml") {
		t.Fatal(err)
	}
	a = NewApp()
	a.shutdown(t.Context())
	check := func(err error) {
		t.Helper()
		var startup *startupError
		if !errors.As(err, &startup) || !strings.Contains(err.Error(), "shutting down") {
			t.Errorf("want closed application, got %v", err)
		}
	}
	_, err := a.Bootstrap()
	check(err)
	_, err = a.ReloadConfig()
	check(err)
	_, err = a.Shards("svc", "db")
	check(err)
	_, err = a.Execute(guiapp.QueryRequest{})
	check(err)
	_, err = a.PlanQuery(guiapp.QueryRequest{})
	check(err)
	_, err = a.WarmCatalog(guiapp.CatalogRequest{})
	check(err)
	_, err = a.CompleteSQL(guiapp.CompletionRequest{})
	check(err)
	_, err = a.PreviewMigration(guiapp.MigrationPreviewRequest{})
	check(err)
	_, err = a.ApplyMigration(guiapp.MigrationApplyRequest{})
	check(err)
	_, err = a.RunTool(guiapp.ToolRequest{})
	check(err)
	check(a.EnableWrite("svc", "db"))
	a.DisableWrite("svc", "db")
	if a.CancelQuery("absent") {
		t.Fatal("cancelled nonexistent query")
	}
	_, err = a.ShardHealth(guiapp.CatalogRequest{})
	check(err)
	_, err = a.DiagnoseSQL(guiapp.DiagnoseRequest{})
	check(err)
	_, err = a.CompleteCommand(guiapp.CommandCompletionRequest{})
	check(err)
	_, err = a.ForeignKeys(guiapp.CatalogRequest{}, "p", "t")
	check(err)
	_, err = a.TableDDL(guiapp.CatalogRequest{}, "p", "t")
	check(err)
	_, err = a.MigrationStages(guiapp.MigrationPreviewRequest{})
	check(err)
	_, err = a.ExplainPlan(guiapp.ExplainRequest{})
	check(err)
	_, err = a.ImpactPreview(guiapp.QueryRequest{})
	check(err)
	_, err = a.DatabaseTree(guiapp.CatalogRequest{})
	check(err)
	_, err = a.RelationColumns(guiapp.CatalogRequest{}, "p", "t")
	check(err)
	_, err = a.Settings()
	check(err)
	_, err = a.UpdateSettings(guiapp.SettingsUpdateRequest{})
	check(err)
	_, err = a.SavedQueries()
	check(err)
	check(a.SaveQuery("q", "select 1", ""))
	check(a.DeleteSavedQuery("q", ""))
	_, err = a.History("svc", 1)
	check(err)
	_, err = a.Capabilities()
	check(err)
	_, err = a.GuardedCommand(guiapp.GuardedCommandRequest{})
	check(err)
	_, err = a.QueryParams("select :n")
	check(err)
	_, err = a.BindQuery(guiapp.BindQueryRequest{})
	check(err)
	_, err = a.PreviewCluster(guiapp.ClusterRegistration{})
	check(err)
	_, err = a.AddCluster(guiapp.ClusterRegistration{})
	check(err)
}
func TestCoverageNotificationText(t *testing.T) {
	if got := appleString("first\n\"second\"\\path\r"); got != `"first \"second\"\\path "` {
		t.Error(got)
	}
}

func TestCoverageNativeDialogs(t *testing.T) {
	a := NewApp()
	var opened runtime.OpenDialogOptions
	var path string
	var dialogErr error
	a.openFile = func(_ context.Context, opt runtime.OpenDialogOptions) (string, error) {
		opened = opt
		return path, dialogErr
	}
	var saveOpts runtime.SaveDialogOptions
	a.saveFile = func(_ context.Context, opt runtime.SaveDialogOptions) (string, error) {
		saveOpts = opt
		return path, dialogErr
	}
	for format, pattern := range map[string]string{"sql": "*.sql", "csv": "*.csv", "text": "*.txt", "tsv": "*.tsv"} {
		path = "test." + format
		if got, err := a.PickFile("open", format); err != nil || got != path || len(opened.Filters) != 1 || opened.Filters[0].Pattern != pattern {
			t.Fatal(opened, err)
		}
		if got, err := a.PickFile(" SAVE ", format); err != nil || got != path || saveOpts.Filters[0].Pattern != pattern || !saveOpts.CanCreateDirectories {
			t.Fatal(saveOpts, err)
		}
	}
	path = ""
	if p, err := a.ExportResult("csv", nil, nil, nil); p != "" || err != nil {
		t.Fatal(p, err)
	}
	if saveOpts.DefaultFilename != "terox-result.csv" {
		t.Fatal(saveOpts)
	}
	dialogErr = errors.New("dialog failed")
	if _, err := a.ExportResult("json", nil, nil, nil); !errors.Is(err, dialogErr) {
		t.Fatal(err)
	}
	dialogErr = nil
	path = filepath.Join(t.TempDir(), "экспорт.json")
	value := "42"
	if got, err := a.ExportResult(" JSON ", []string{"answer"}, [][]*string{{&value}}, nil); err != nil || got != path {
		t.Fatal(err, got)
	}
	before, err := os.ReadFile(path)
	if err != nil || !json.Valid(before) || !strings.Contains(string(before), "42") {
		t.Fatal(string(before), err)
	}
	if _, err = a.ExportResult("json", []string{"answer"}, [][]*string{{&value, nil}}, nil); err == nil {
		t.Fatal("invalid grid exported")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal(err, string(after))
	}
}

func TestReloadAfterInvalidStartupConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "startup.yaml")
	t.Setenv("TEROX_CONFIG", path)
	save := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save("services: [\n")
	a := NewApp()
	a.startup(t.Context())
	defer a.shutdown(t.Context())
	if _, err := a.Bootstrap(); err == nil {
		t.Fatal("expected parse error")
	}
	if _, err := a.ReloadConfig(); err == nil {
		t.Fatal("broken config reported success")
	}
	save("services:\n  audit:\n    storages:\n      local:\n        host_template: localhost\n        port: 55470\n        db_template: load_0\n        user: postgres\n")
	b, err := a.ReloadConfig()
	if err != nil || len(b.Services) != 1 {
		t.Fatalf("retry failed: %+v %v", b, err)
	}
	if _, err = a.Bootstrap(); err != nil {
		t.Fatal(err)
	}
}
