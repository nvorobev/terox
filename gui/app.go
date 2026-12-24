package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"terox/internal/export"
	"terox/internal/guiapp"
	"terox/internal/repl"
	"terox/internal/store"
)

// App is deliberately a small Wails adapter. All PostgreSQL behaviour lives in
// guiapp and the existing Terox core packages, not in the webview.
type App struct {
	openFile      func(context.Context, runtime.OpenDialogOptions) (string, error)
	saveFile      func(context.Context, runtime.SaveDialogOptions) (string, error)
	ctx           context.Context
	mu            sync.Mutex
	notifyOnce    sync.Once
	notifyMode    notificationMode
	notifications notificationAPI
	svc           *guiapp.Service
	err           string
}

type notificationMode uint8

const (
	notificationFallback notificationMode = iota
	notificationNative
	notificationDenied
)

type notificationAPI struct {
	initialize func(context.Context) error
	available  func(context.Context) bool
	authorize  func(context.Context) (bool, error)
	send       func(context.Context, runtime.NotificationOptions) error
	fallback   func(string)
}

func NewApp() *App {
	return &App{
		openFile: runtime.OpenFileDialog,
		saveFile: runtime.SaveFileDialog,
		notifications: notificationAPI{
			initialize: runtime.InitializeNotifications,
			available:  runtime.IsNotificationAvailable,
			authorize:  runtime.RequestNotificationAuthorization,
			send:       runtime.SendNotification,
			fallback:   sendAppleNotification,
		},
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	svc, err := guiapp.New("")
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.err = err.Error()
		return
	}
	a.svc = svc
}

func (a *App) shutdown(context.Context) {
	a.mu.Lock()
	svc := a.svc
	a.svc = nil
	a.err = ""
	a.mu.Unlock()
	if svc != nil {
		svc.Close()
	}
}

func (a *App) Bootstrap() (guiapp.Bootstrap, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.Bootstrap{}, err
	}
	return svc.Bootstrap(), nil
}

func (a *App) ReloadConfig() (guiapp.Bootstrap, error) {
	// A parse failure during startup leaves no Service to reload. Retry creation
	// only for that state, never after shutdown.
	a.mu.Lock()
	if a.svc == nil && a.err != "" {
		svc, err := guiapp.New("")
		if err != nil {
			a.err = err.Error()
			a.mu.Unlock()
			return guiapp.Bootstrap{}, err
		}
		a.svc = svc
		a.err = ""
		a.mu.Unlock()
		return svc.Bootstrap(), nil
	}
	a.mu.Unlock()
	svc, err := a.service()
	if err != nil {
		return guiapp.Bootstrap{}, err
	}
	return svc.Reload()
}

func (a *App) Shards(service, storage string) ([]guiapp.ShardInfo, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.Shards(service, storage)
}

func (a *App) Execute(req guiapp.QueryRequest) (guiapp.QueryResponse, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.QueryResponse{}, err
	}
	return svc.Execute(a.ctx, req, func(progress guiapp.QueryProgress) {
		runtime.EventsEmit(a.ctx, "query:progress", progress)
	})
}

func (a *App) PlanQuery(req guiapp.QueryRequest) (guiapp.QueryPlan, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.QueryPlan{}, err
	}
	return svc.PlanQuery(req)
}

func (a *App) CancelQuery(runID string) bool {
	svc, err := a.service()
	return err == nil && svc.Cancel(runID)
}

func (a *App) WarmCatalog(req guiapp.CatalogRequest) (guiapp.CatalogStatus, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.CatalogStatus{}, err
	}
	return svc.WarmCatalog(req)
}

func (a *App) CompleteSQL(req guiapp.CompletionRequest) (guiapp.CompletionResponse, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.CompletionResponse{}, err
	}
	return svc.Complete(req)
}

func (a *App) PreviewMigration(req guiapp.MigrationPreviewRequest) (guiapp.MigrationPreview, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.MigrationPreview{}, err
	}
	return svc.PreviewMigration(req)
}

func (a *App) ApplyMigration(req guiapp.MigrationApplyRequest) (guiapp.MigrationApplyResponse, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.MigrationApplyResponse{}, err
	}
	return svc.ApplyMigration(a.ctx, req, func(progress guiapp.QueryProgress) {
		runtime.EventsEmit(a.ctx, "query:progress", progress)
	})
}

func (a *App) RunTool(req guiapp.ToolRequest) (guiapp.ToolResponse, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.ToolResponse{}, err
	}
	res, err := svc.RunTool(req)
	if errors.Is(err, repl.ErrPartialDiagnostics) {
		warning := "Неполный результат: " + err.Error()
		res.Text = warning + "\n" + res.Text
		res.Blocks = append([]guiapp.ToolBlock{{Kind: "text", Text: warning}}, res.Blocks...)
		return res, nil
	}
	return res, err
}

func (a *App) EnableWrite(service, storage string) error {
	svc, err := a.service()
	if err != nil {
		return err
	}
	return svc.EnableWrite(service, storage)
}

func (a *App) DisableWrite(service, storage string) {
	if svc, err := a.service(); err == nil {
		svc.DisableWrite(service, storage)
	}
}

func (a *App) ShardHealth(req guiapp.CatalogRequest) ([]guiapp.ShardHealth, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.ShardHealth(req)
}

func (a *App) ShardSets(service, storage string) ([]store.ShardSet, error) {
	sets, err := store.LoadShardSets()
	if err != nil {
		return nil, err
	}
	return sets.List(service + "/" + storage), nil
}

func (a *App) SaveShardSet(service, storage, name, selector, expected string) error {
	sets, err := store.LoadShardSets()
	if err != nil {
		return err
	}
	key := service + "/" + storage
	if err = sets.CheckSelector(key, name, expected); err != nil {
		return err
	}
	return sets.Set(key, name, store.PositionalSelector(selector))
}

// ImportShardSet returns false on a name conflict. I/O errors can be retried.
func (a *App) ImportShardSet(service, storage, name, selector string) (bool, error) {
	sets, err := store.LoadShardSets()
	if err != nil {
		return false, err
	}
	err = sets.Import(service+"/"+storage, name, store.PositionalSelector(selector))
	if errors.Is(err, store.ErrShardSetConflict) {
		return false, nil
	}
	return err == nil, err
}

func (a *App) DeleteShardSet(service, storage, name, expected string) error {
	sets, err := store.LoadShardSets()
	if err != nil {
		return err
	}
	key := service + "/" + storage
	if err = sets.CheckSelector(key, name, expected); err != nil {
		return err
	}
	return sets.Delete(key, name)
}

func (a *App) PlanBaselines() ([]repl.GUIPlanBaseline, error) { return repl.GUIPlanBaselines() }

func (a *App) SavePlanBaseline(req repl.GUISaveBaselineRequest) error {
	return repl.GUISavePlanBaseline(req)
}

func (a *App) ComparePlanBaseline(name, planJSON string) (repl.GUIPlanComparison, error) {
	return repl.GUIComparePlanBaseline(name, planJSON)
}

func (a *App) CompleteCommand(req guiapp.CommandCompletionRequest) (guiapp.CommandCompletion, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.CommandCompletion{}, err
	}
	return svc.CompleteCommand(req)
}

func (a *App) DiagnoseSQL(req guiapp.DiagnoseRequest) ([][]guiapp.EditorDiagnostic, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.DiagnoseSQL(req), nil
}

func (a *App) ForeignKeys(req guiapp.CatalogRequest, schema, relation string) ([]guiapp.ForeignKey, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.ForeignKeys(req, schema, relation)
}

func (a *App) TableDDL(req guiapp.CatalogRequest, schema, relation string) ([]guiapp.ShardDDL, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.TableDDL(req, schema, relation)
}

func (a *App) MigrationStages(req guiapp.MigrationPreviewRequest) (guiapp.MigrationStages, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.MigrationStages{}, err
	}
	return svc.MigrationStages(req)
}

// Notify shows a macOS notification for work that finished while the user
// looked elsewhere. Native notifications need a properly signed bundle; an
// ad-hoc build may fall back to AppleScript, but not after explicit denial.
func (a *App) Notify(title, body string) {
	a.notifyOnce.Do(func() {
		if a.notifications.initialize(a.ctx) == nil && a.notifications.available(a.ctx) {
			if ok, err := a.notifications.authorize(a.ctx); err == nil {
				a.notifyMode = notificationDenied
				if ok {
					a.notifyMode = notificationNative
				}
			}
		}
	})
	switch a.notifyMode {
	case notificationDenied:
		return
	case notificationNative:
		if a.notifications.send(a.ctx, runtime.NotificationOptions{ID: fmt.Sprintf("terox-%d", time.Now().UnixNano()), Title: title, Body: body}) == nil {
			return
		}
	}
	script := fmt.Sprintf("display notification %s with title %s", appleString(body), appleString(title))
	a.notifications.fallback(script)
}

func sendAppleNotification(script string) {
	cmd := exec.Command("osascript", "-e", script)
	if err := cmd.Start(); err == nil {
		// Reap osascript without blocking the UI.
		go func() { _ = cmd.Wait() }()
	}
}

func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", " ", "\n", " ").Replace(s) + `"`
}

func (a *App) ExplainPlan(req guiapp.ExplainRequest) (repl.GUIExplainResult, error) {
	svc, err := a.service()
	if err != nil {
		return repl.GUIExplainResult{}, err
	}
	return svc.ExplainPlan(a.ctx, req)
}

func (a *App) ImpactPreview(req guiapp.QueryRequest) (string, error) {
	svc, err := a.service()
	if err != nil {
		return "", err
	}
	return svc.ImpactPreview(req)
}

func (a *App) DatabaseTree(req guiapp.CatalogRequest) (guiapp.DatabaseTree, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.DatabaseTree{}, err
	}
	return svc.DatabaseTree(req)
}

func (a *App) RelationColumns(req guiapp.CatalogRequest, schema, relation string) ([]guiapp.ColumnNode, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.RelationColumns(req, schema, relation)
}

func (a *App) Settings() (guiapp.RuntimeSettings, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.RuntimeSettings{}, err
	}
	return svc.Settings()
}

func (a *App) UpdateSettings(req guiapp.SettingsUpdateRequest) (guiapp.SettingsUpdateResponse, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.SettingsUpdateResponse{}, err
	}
	return svc.UpdateSettings(req)
}

func (a *App) SavedQueries() ([]guiapp.SavedQuery, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.SavedQueries()
}

func (a *App) SaveQuery(name, sqlText, expected string) error {
	svc, err := a.service()
	if err != nil {
		return err
	}
	return svc.SaveQuery(name, sqlText, expected)
}

func (a *App) DeleteSavedQuery(name, expected string) error {
	svc, err := a.service()
	if err != nil {
		return err
	}
	return svc.DeleteSavedQuery(name, expected)
}

func (a *App) History(service string, limit int) ([]string, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.History(service, limit)
}

func (a *App) Capabilities() ([]guiapp.Capability, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.Capabilities(), nil
}

func (a *App) GuardedCommand(req guiapp.GuardedCommandRequest) (guiapp.ToolResponse, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.ToolResponse{}, err
	}
	return svc.GuardedCommand(req)
}

func (a *App) QueryParams(sqlText string) ([]string, error) {
	svc, err := a.service()
	if err != nil {
		return nil, err
	}
	return svc.QueryParams(sqlText), nil
}

func (a *App) BindQuery(req guiapp.BindQueryRequest) (string, error) {
	svc, err := a.service()
	if err != nil {
		return "", err
	}
	return svc.BindQuery(req), nil
}

func (a *App) PreviewCluster(req guiapp.ClusterRegistration) (guiapp.ClusterPreview, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.ClusterPreview{}, err
	}
	return svc.PreviewCluster(req)
}

func (a *App) AddCluster(req guiapp.ClusterRegistration) (guiapp.ClusterPreview, error) {
	svc, err := a.service()
	if err != nil {
		return guiapp.ClusterPreview{}, err
	}
	return svc.AddCluster(req)
}

func (a *App) ExportResult(format string, columns []string, rows [][]*string, kinds []string) (string, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "csv" && format != "json" {
		return "", fmt.Errorf("export format must be csv or json")
	}
	path, err := a.saveFile(a.ctx, runtime.SaveDialogOptions{
		Title: "Экспорт результата Terox", DefaultFilename: "terox-result." + format,
		CanCreateDirectories: true,
		Filters:              []runtime.FileFilter{{DisplayName: strings.ToUpper(format), Pattern: "*." + format}},
	})
	if err != nil || path == "" {
		return path, err
	}
	if err := export.WriteGrid(path, format, columns, rows, kinds); err != nil {
		return "", err
	}
	return path, nil
}

func (a *App) PickFile(mode, format string) (string, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	filters := []runtime.FileFilter{}
	switch format {
	case "sql":
		filters = append(filters, runtime.FileFilter{DisplayName: "SQL", Pattern: "*.sql"})
	case "csv", "tsv", "text":
		ext := format
		if ext == "text" {
			ext = "txt"
		}
		filters = append(filters, runtime.FileFilter{DisplayName: strings.ToUpper(format), Pattern: "*." + ext})
	}
	if strings.EqualFold(strings.TrimSpace(mode), "save") {
		return a.saveFile(a.ctx, runtime.SaveDialogOptions{Title: "Выберите файл", CanCreateDirectories: true, Filters: filters})
	}
	return a.openFile(a.ctx, runtime.OpenDialogOptions{Title: "Выберите файл", Filters: filters})
}

func (a *App) service() (*guiapp.Service, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.svc != nil {
		return a.svc, nil
	}
	if a.err != "" {
		return nil, &startupError{message: a.err}
	}
	return nil, &startupError{message: "application is shutting down"}
}

type startupError struct{ message string }

func (e *startupError) Error() string { return e.message }
