// Package guiapp is the application layer shared by the Wails frontend and
// tests. It deliberately depends on Terox core packages, not on browser APIs.
package guiapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"terox/internal/cluster"
	"terox/internal/complete"
	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/execution"
	"terox/internal/migration"
	"terox/internal/preflight"
	"terox/internal/render"
	"terox/internal/repl"
	"terox/internal/sqlsplit"
	"terox/internal/store"
	targetpkg "terox/internal/target"
)

type Service struct {
	mu      sync.Mutex
	cfgPath string
	cfg     *config.Config
	mgr     *db.Manager
	// Only one write or migration may run at a time; reads can overlap. Reload advances runGen
	// so old goroutines cannot clear the new run's state or cancellation handles.
	running   bool
	configGen uint64 // Invalidate reviewed plans on every config replacement, not just Reload.
	runGen    uint64
	runs      map[string]context.CancelFunc
	// writeLeases holds "service/storage" keys the user explicitly enabled
	// writes for. A request's WriteMode flag counts only for a leased storage,
	// so a stale or buggy frontend flag cannot write anywhere else.
	writeLeases map[string]bool

	catalogEpoch uint64
	catalogMu    sync.Mutex
	catalogs     map[string]*complete.Catalog
	toolSession  *repl.GUICommandSession
	// completeSession answers command-line completion; separate from
	// toolSession so a long \statements never blocks typing.
	completeSession *repl.GUICommandSession
}

func New(explicitConfigPath string) (*Service, error) {
	path, err := config.ResolvePath(explicitConfigPath)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("load config %s: %w", path, err)
	}
	mgr := db.NewManager()
	mgr.SetReadTimeout(cfg.StatementTimeout)
	return &Service{cfgPath: path, cfg: cfg, mgr: mgr, catalogs: map[string]*complete.Catalog{}}, nil
}

func (s *Service) Close() {
	s.mu.Lock()
	s.cancelAllLocked()
	mgr := s.mgr
	s.mgr = nil
	s.cfg = nil
	s.writeLeases = nil
	s.running = false
	toolSession, completeSession := s.toolSession, s.completeSession
	s.toolSession, s.completeSession = nil, nil
	s.invalidateCatalogs()
	s.mu.Unlock()
	if mgr != nil {
		mgr.Close()
	}
	if toolSession != nil {
		toolSession.Close()
	}
	if completeSession != nil {
		completeSession.Close()
	}
}

func (s *Service) Reload() (Bootstrap, error) {
	// UpdateSettings and AddCluster hold this lock from save to publication.
	s.mu.Lock()
	if s.mgr == nil {
		s.mu.Unlock()
		return Bootstrap{}, fmt.Errorf("application is closed")
	}
	cfg, err := config.Load(s.cfgPath)
	if err != nil {
		s.mu.Unlock()
		return Bootstrap{}, fmt.Errorf("reload config %s: %w", s.cfgPath, err)
	}
	mgr := db.NewManager()
	mgr.SetReadTimeout(cfg.StatementTimeout)

	s.cancelAllLocked()
	old := s.mgr
	s.runGen++
	s.configGen++
	s.runs = map[string]context.CancelFunc{}
	s.cfg, s.mgr, s.running = cfg, mgr, false
	s.writeLeases = nil
	toolSession, completeSession := s.toolSession, s.completeSession
	s.toolSession, s.completeSession = nil, nil
	s.invalidateCatalogs()
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if toolSession != nil {
		toolSession.Close()
	}
	if completeSession != nil {
		completeSession.Close()
	}
	return s.Bootstrap(), nil
}

func (s *Service) Bootstrap() Bootstrap {
	s.mu.Lock()
	cfg, path := s.cfg, s.cfgPath
	s.mu.Unlock()
	if cfg == nil {
		return Bootstrap{ConfigPath: path}
	}
	out := Bootstrap{Services: []ServiceInfo{}, Findings: []FindingInfo{},
		ConfigPath:        path,
		StatementTimeout:  cfg.StatementTimeout,
		QueryTimeout:      time.Duration(cfg.QueryTimeout).String(),
		MaxRows:           cfg.MaxRowsValue(),
		FanoutConcurrency: cfg.FanoutConcurrency,
		WriteModeDefault:  cfg.WriteModeDefault,
		AutoKeymap:        cfg.AutoKeymapEnabled(), Timing: cfg.TimingEnabled(), Impact: cfg.ImpactEnabled(),
		Suggest: cfg.SuggestEnabled(), Expanded: cfg.ExpandedDefault(),
	}
	for _, f := range preflight.Run(cfg) {
		out.Findings = append(out.Findings, FindingInfo{Code: f.Code, Severity: f.Severity.String(), Path: f.Path, Message: f.Message})
	}
	for _, service := range cfg.ServiceNames() {
		si := ServiceInfo{Name: service}
		for _, storage := range cfg.StorageNames(service) {
			st := cfg.Services[service].Storages[storage]
			if st == nil {
				continue
			}
			count := st.Count
			if count <= 0 {
				count = 1
			}
			si.Storages = append(si.Storages, StorageInfo{
				Service: service, Name: storage, Count: count, Prod: st.Prod,
				User: st.User, HostTemplate: st.HostTemplate, DBTemplate: st.DBTemplate,
			})
		}
		out.Services = append(out.Services, si)
	}
	return out
}

func (s *Service) Shards(service, storage string) ([]ShardInfo, error) {
	cfg, _, err := s.snapshot()
	if err != nil {
		return nil, err
	}
	targets, err := targetpkg.Resolve(cfg, service+"/"+storage+"/all")
	if err != nil {
		return nil, err
	}
	out := make([]ShardInfo, len(targets))
	for i, shard := range targets {
		out[i] = ShardInfo{Position: shard.Position, Label: shard.Label, Database: shard.DB, Host: shard.Host, Port: shard.Port}
	}
	return out, nil
}

func (s *Service) Execute(parent context.Context, req QueryRequest, progress func(QueryProgress)) (QueryResponse, error) {
	sql := strings.TrimSpace(req.SQL)
	if sql == "" {
		return QueryResponse{}, fmt.Errorf("query is empty")
	}
	cfg, mgr, _, err := s.querySnapshot(req.Generation)
	if err != nil {
		return QueryResponse{}, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return QueryResponse{}, err
	}
	if len(targets) == 0 {
		return QueryResponse{}, fmt.Errorf("no shards selected")
	}
	_ = repl.RecordGUIHistory(req.Service, sql)
	plan, err := s.planQuery(cfg, req, len(targets))
	if err != nil {
		return QueryResponse{}, err
	}
	if plan.Refused {
		return QueryResponse{}, errors.New(plan.Refusal)
	}
	if plan.IsWrite {
		return s.executeWrite(parent, cfg, mgr, targets, req, plan, progress)
	}

	ctx, done, err := s.beginRun(parent, req.RunID, false)
	if err != nil {
		return QueryResponse{}, err
	}
	defer done()

	started := time.Now()
	var failed atomic.Int64
	results := mgr.FanoutProgress(ctx, targets, strings.TrimSuffix(sql, ";"), true,
		cfg.Concurrency(len(targets)), time.Duration(cfg.QueryTimeout), cfg.MaxRowsValue(),
		func(done, total int, sr db.ShardResult) {
			if sr.Err != nil && !errors.Is(sr.Err, context.Canceled) {
				failed.Add(1)
			}
			if progress != nil {
				event := QueryProgress{RunID: req.RunID, Done: done, Total: total, Failed: int(failed.Load()), Shard: sr.Shard.LabelDB()}
				event.Status, event.Columns, event.Rows = partialShard(sr)
				progress(event)
			}
		})

	response := QueryResponse{DurationMS: time.Since(started).Milliseconds(), Cancelled: errors.Is(ctx.Err(), context.Canceled)}
	ok := 0
	var first *db.Result
	for _, sr := range results {
		if sr.Err == nil && sr.Result != nil {
			if first == nil {
				first = sr.Result
			} else if !slices.Equal(first.Columns, sr.Result.Columns) || !slices.Equal(first.ColTypes, sr.Result.ColTypes) || !slices.Equal(first.ColMods, sr.Result.ColMods) {
				response.SchemaMismatch = true
			}
		}
		status := ShardStatus{Label: sr.Shard.Label, Database: sr.Shard.DB, State: "ok"}
		if sr.Result != nil {
			status.Rows = len(sr.Result.Rows)
			status.DurationMS = sr.Result.Duration.Milliseconds()
			response.Truncated = response.Truncated || sr.Result.Truncated
		}
		if sr.Err != nil {
			info := db.ClassifyError(sr.Err)
			status.State, status.Error, status.SQLState = "error", info.Message, info.SQLState
			if errors.Is(sr.Err, context.Canceled) {
				status.State = "cancelled"
			}
		} else {
			ok++
		}
		response.Shards = append(response.Shards, status)
	}
	response.Partial = ok > 0 && ok < len(results)
	response.Columns, response.Rows, response.JSONKinds, response.ArrayInfo = mergeRows(results)
	for _, col := range render.MergedSchema(results, response.Columns) {
		response.ColumnTypes = append(response.ColumnTypes, fmt.Sprintf("%d:%d", col.DataTypeOID, col.TypeModifier))
	}
	return response, nil
}

func (s *Service) SavedQueries() ([]SavedQuery, error) {
	queries, err := store.LoadQueries()
	if err != nil {
		return nil, err
	}
	out := make([]SavedQuery, 0, len(queries.M))
	for _, name := range queries.Names() {
		sqlText, _ := queries.Get(name)
		out = append(out, SavedQuery{Name: name, SQL: sqlText})
	}
	return out, nil
}

func (s *Service) SaveQuery(name, sqlText, expected string) error {
	name, sqlText = strings.TrimSpace(name), strings.TrimSpace(sqlText)
	if name == "" || sqlText == "" {
		return fmt.Errorf("query name and SQL are required")
	}
	queries, err := store.LoadQueries()
	if err != nil {
		return err
	}
	// The form sends the SQL it displayed, or "" for a new name.
	// Set repeats the comparison under the file lock if another writer races us.
	if current, exists := queries.Get(name); exists != (expected != "") || current != expected {
		return fmt.Errorf("saved query %q changed; reload the library", name)
	}
	return queries.Set(name, sqlText)
}

func (s *Service) DeleteSavedQuery(name, expected string) error {
	queries, err := store.LoadQueries()
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if current, exists := queries.Get(name); !exists || current != expected {
		return fmt.Errorf("saved query %q changed; reload the library", name)
	}
	return queries.Delete(name)
}

func (s *Service) History(service string, limit int) ([]string, error) {
	if strings.TrimSpace(service) == "" {
		return nil, fmt.Errorf("select a service first")
	}
	return repl.GUIHistory(service, limit)
}

func (s *Service) Capabilities() []Capability {
	entries := repl.GUIHelpCatalog()
	out := make([]Capability, 0, len(entries))
	for _, entry := range entries {
		out = append(out, Capability{
			Name: entry.Name, Aliases: entry.Aliases, Category: entry.Category,
			Syntax: entry.Syntax, Summary: entry.Summary, Examples: entry.Examples, Risk: entry.Risk,
		})
	}
	return out
}

// Bind row actions to the exact manager that produced the tool output.
// Zero is reserved for manually entered commands.
func (s *Service) toolContext(expected uint64) (*config.Config, *db.Manager, *toolOutput, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return nil, nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	generation := s.runGen + 1
	if mgr != s.mgr || (expected != 0 && generation != expected) {
		return nil, nil, nil, fmt.Errorf("connection changed; refresh the tool result")
	}
	return cfg, mgr, &toolOutput{generation: generation}, nil
}

func (s *Service) GuardedCommand(req GuardedCommandRequest) (ToolResponse, error) {
	cfg, mgr, out, err := s.toolContext(req.Generation)
	if err != nil {
		return ToolResponse{}, err
	}
	_, done, err := s.beginRun(context.Background(), "guarded", true)
	if err != nil {
		return ToolResponse{}, err
	}
	defer done()
	defer s.invalidateCatalogs()
	selector, err := repl.RunGUIGuardedCommand(cfg, mgr,
		targetString(req.Service, req.Storage, req.Selector), req.Command,
		req.Confirmation, req.WriteMode && s.writeAllowed(req.Service, req.Storage), out)
	return out.response(selector), err
}

func leaseKey(service, storage string) string { return service + "/" + storage }

func (s *Service) currentWrite(cfg *config.Config, mgr *db.Manager, service, storage string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg == cfg && s.mgr == mgr && s.writeLeases[leaseKey(service, storage)]
}

// EnableWrite records the user's decision to allow writes on one storage.
func (s *Service) EnableWrite(service, storage string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg == nil || s.mgr == nil {
		return fmt.Errorf("application is closed")
	}
	if _, err := storageConfig(s.cfg, service, storage); err != nil {
		return err
	}
	if s.writeLeases == nil {
		s.writeLeases = map[string]bool{}
	}
	s.writeLeases[leaseKey(service, storage)] = true
	return nil
}

// DisableWrite drops the write lease of one storage.
func (s *Service) DisableWrite(service, storage string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.writeLeases, leaseKey(service, storage))
}

func (s *Service) writeAllowed(service, storage string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writeLeases[leaseKey(service, storage)]
}

// ShardHealth pings the targeted shards only — the ones the next query hits —
// with a short per-shard deadline.
func (s *Service) ShardHealth(req CatalogRequest) ([]ShardHealth, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return nil, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return nil, err
	}
	out := make([]ShardHealth, len(targets))
	limit := make(chan struct{}, cfg.ProbeConcurrency(len(targets)))
	var wg sync.WaitGroup
	for i, shard := range targets {
		wg.Add(1)
		limit <- struct{}{}
		go func(i int, shard cluster.Shard) {
			defer wg.Done()
			defer func() { <-limit }()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			started := time.Now()
			err := mgr.Ping(ctx, shard)
			health := ShardHealth{Position: shard.Position, Label: shard.Label, OK: err == nil, LatencyMS: time.Since(started).Milliseconds()}
			if err != nil {
				health.Error = db.ClassifyError(err).Message
			}
			out[i] = health
		}(i, shard)
	}
	wg.Wait()
	return out, nil
}

func (s *Service) QueryParams(sqlText string) []string { return repl.GUIQueryParams(sqlText) }

func (s *Service) BindQuery(req BindQueryRequest) string {
	return repl.GUIBindParams(req.SQL, req.Values)
}

func (s *Service) PreviewCluster(req ClusterRegistration) (ClusterPreview, error) {
	first := strings.TrimSpace(req.FirstHost)
	last := strings.TrimSpace(req.LastHost)
	if last == "" {
		last = first
	}
	if strings.TrimSpace(req.Service) == "" || strings.TrimSpace(req.Storage) == "" || first == "" {
		return ClusterPreview{}, fmt.Errorf("service, storage and first host are required")
	}
	if req.Port <= 0 || req.Port > 65535 {
		return ClusterPreview{}, fmt.Errorf("invalid port")
	}
	derived, err := cluster.DeriveHostTemplate(first, last)
	if err != nil {
		return ClusterPreview{}, err
	}
	if derived.Start != 1 {
		return ClusterPreview{}, fmt.Errorf("host range starts at %d; the generated {p1} template must start at 1", derived.Start)
	}
	st := &config.Storage{HostTemplate: derived.HostTemplate, DBTemplate: strings.TrimSpace(req.Database), Port: req.Port, User: strings.TrimSpace(req.User), Count: derived.Count}
	shards, err := cluster.Expand(st)
	if err != nil {
		return ClusterPreview{}, err
	}
	return ClusterPreview{HostTemplate: derived.HostTemplate, Count: derived.Count, First: shards[0].Host, Last: shards[len(shards)-1].Host}, nil
}

func (s *Service) AddCluster(req ClusterRegistration) (ClusterPreview, error) {
	preview, err := s.PreviewCluster(req)
	if err != nil {
		return ClusterPreview{}, err
	}
	if strings.TrimSpace(req.Confirmation) != "add" {
		return ClusterPreview{}, fmt.Errorf("confirmation mismatch: type %q", "add")
	}
	sslMode := strings.ToLower(strings.TrimSpace(req.SSLMode))
	if sslMode != "disable" && sslMode != "require" && sslMode != "verify-ca" && sslMode != "verify-full" {
		return ClusterPreview{}, fmt.Errorf("unsupported sslmode %q", req.SSLMode)
	}
	s.mu.Lock()
	if s.cfg == nil || s.mgr == nil {
		s.mu.Unlock()
		return ClusterPreview{}, fmt.Errorf("application is closed")
	}
	if s.running || len(s.runs) > 0 {
		s.mu.Unlock()
		return ClusterPreview{}, fmt.Errorf("stop the running query first")
	}
	serviceName, storageName := strings.TrimSpace(req.Service), strings.TrimSpace(req.Storage)
	if existingSvc := s.cfg.Services[serviceName]; existingSvc != nil && existingSvc.Storages[storageName] != nil {
		s.mu.Unlock()
		return ClusterPreview{}, fmt.Errorf("%s/%s already exists", serviceName, storageName)
	}
	// Readers may still be iterating the old snapshot.
	// Copy both levels of maps before making changes.
	nextCfg := *s.cfg
	nextServices := make(map[string]*config.Service, len(s.cfg.Services)+1)
	for k, v := range s.cfg.Services {
		nextServices[k] = v
	}
	var nextSvc config.Service
	if existingSvc := s.cfg.Services[serviceName]; existingSvc != nil {
		nextSvc = *existingSvc
	}
	nextStorages := make(map[string]*config.Storage, len(nextSvc.Storages)+1)
	for k, v := range nextSvc.Storages {
		nextStorages[k] = v
	}
	nextStorages[storageName] = &config.Storage{
		HostTemplate: preview.HostTemplate, DBTemplate: strings.TrimSpace(req.Database), Port: req.Port,
		User: strings.TrimSpace(req.User), Password: req.Password, PasswordEnv: strings.TrimSpace(req.PasswordEnv),
		PassFile: strings.TrimSpace(req.PassFile), Count: preview.Count, Prod: req.Prod, SSLMode: sslMode,
		MigrationRole: strings.TrimSpace(req.MigrationRole),
	}
	nextSvc.Storages = nextStorages
	nextServices[serviceName] = &nextSvc
	nextCfg.Services = nextServices
	if err := preflight.Gate(&nextCfg, preflight.Run(&nextCfg), preflight.Options{}); err != nil {
		s.mu.Unlock()
		return ClusterPreview{}, err
	}
	preview.BackupPath, err = backupConfig(nextCfg.Path())
	if errors.Is(err, os.ErrNotExist) && s.cfg.IsEmpty() {
		err = nil
	}
	if err != nil {
		s.mu.Unlock()
		return ClusterPreview{}, err
	}
	if err = nextCfg.Save(); err != nil {
		s.mu.Unlock()
		return ClusterPreview{}, err
	}
	s.cfg = &nextCfg
	s.configGen++
	toolSession, completeSession := s.toolSession, s.completeSession
	s.toolSession, s.completeSession = nil, nil
	s.invalidateCatalogs()
	s.mu.Unlock()
	if toolSession != nil {
		toolSession.Close()
	}
	if completeSession != nil {
		completeSession.Close()
	}
	return preview, nil
}

// PlanQuery performs every write classification and guard decision without
// touching PostgreSQL. The frontend uses it to render an explicit confirmation.
func (s *Service) PlanQuery(req QueryRequest) (QueryPlan, error) {
	cfg, _, generation, err := s.querySnapshot(req.Generation)
	if err != nil {
		return QueryPlan{}, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return QueryPlan{}, err
	}
	plan, err := s.planQuery(cfg, req, len(targets))
	plan.Generation = generation
	return plan, err
}

// Use the same immutable config and resolved targets throughout an execution.
func (s *Service) planQuery(cfg *config.Config, req QueryRequest, count int) (QueryPlan, error) {
	storage, err := storageConfig(cfg, req.Service, req.Storage)
	if err != nil {
		return QueryPlan{}, err
	}
	p := (execution.Planner{}).Plan(execution.Request{SQL: strings.TrimSpace(req.SQL), WriteMode: req.WriteMode && s.writeAllowed(req.Service, req.Storage)})
	out := QueryPlan{
		IsWrite: p.IsWrite, Risk: fmt.Sprint(p.Decision.Level), Warnings: p.Warnings,
		Prod: storage.Prod, TargetCount: count,
	}
	if p.Refused() {
		out.Refused, out.Refusal = true, p.Refusal.Message
		return out, nil
	}
	if !p.IsWrite {
		if len(sqlsplit.Split(req.SQL)) != 1 {
			out.Refused = true
			out.Refusal = "expected exactly one SQL statement"
		}
		return out, nil
	}
	if op := migration.ForbiddenOperation(req.SQL); op != "" {
		out.Refused, out.Refusal = true, "refused: "+op+" is permanently disabled in terox"
		return out, nil
	}
	mp := migration.Classify(req.SQL)
	if mp.Mixed {
		out.Refused, out.Refusal = true, "mixed transactional and non-transactional statements must be split"
		return out, nil
	}
	out.NonTransactional = mp.NonTransactional
	if mp.NonTransactional && storage.Prod && cfg.MigrationTimeout <= 0 {
		out.Refused = true
		out.Refusal = "non-transactional migration on PROD has no time bound; set migration_timeout first"
		return out, nil
	}
	out.Confirmation = writeConfirmation(req.Storage, storage.Prod, mp.NonTransactional)
	return out, nil
}

func writeConfirmation(storage string, prod, nonTransactional bool) string {
	if !prod {
		return "apply"
	}
	if nonTransactional {
		return "unprotected"
	}
	return storage
}

func (s *Service) executeWrite(parent context.Context, cfg *config.Config, mgr *db.Manager, targets []cluster.Shard, req QueryRequest, plan QueryPlan, progress func(QueryProgress)) (QueryResponse, error) {
	storage, err := storageConfig(cfg, req.Service, req.Storage)
	if err != nil {
		return QueryResponse{}, err
	}
	if plan.Refused || !plan.IsWrite {
		return QueryResponse{}, fmt.Errorf("expected an approved write plan")
	}
	if strings.TrimSpace(req.Confirmation) != plan.Confirmation {
		return QueryResponse{}, fmt.Errorf("confirmation mismatch: type %q to execute", plan.Confirmation)
	}

	mp := migration.Classify(req.SQL)
	payload := strings.TrimSpace(req.SQL)
	exec := func(ctx context.Context, shard cluster.Shard) (int64, error) {
		if mp.NonTransactional {
			return mgr.ExecScript(ctx, shard, mp.Statements)
		}
		built, buildErr := migration.BuildTransactional(payload, storage.MigrationRole, cfg.StatementTimeout, cfg.LockTimeout)
		if buildErr != nil {
			return 0, buildErr
		}
		return mgr.ExecOnce(ctx, shard, built)
	}

	ctx, done, err := s.beginRun(parent, req.RunID, true)
	if err != nil {
		return QueryResponse{}, err
	}
	defer done()
	if !s.currentWrite(cfg, mgr, req.Service, req.Storage) {
		return QueryResponse{}, fmt.Errorf("query configuration or write permission changed")
	}

	started := time.Now()
	defer s.invalidateCatalogs()
	results := mgr.ForEachShard(ctx, targets, cfg.Concurrency(len(targets)), time.Duration(cfg.MigrationTimeout), cfg.StopWritesOnError(), exec)
	response := QueryResponse{
		IsWrite:    true,
		Columns:    []string{"shard", "database", "status", "affected", "duration_ms", "error"},
		DurationMS: time.Since(started).Milliseconds(), Cancelled: errors.Is(ctx.Err(), context.Canceled),
	}
	failed, cancelled := 0, 0
	for i, result := range results {
		status := ShardStatus{Label: result.Shard.Label, Database: result.Shard.DB, State: "ok", Affected: result.Affected, DurationMS: result.Duration.Milliseconds()}
		message := ""
		if result.Err != nil {
			if errors.Is(result.Err, context.Canceled) {
				cancelled++
			} else {
				failed++
			}
			if errors.Is(result.Err, db.ErrUnconfirmed) {
				response.Partial = true
			}
			info := db.ClassifyError(result.Err)
			status.State, status.Error, status.SQLState = "error", info.Message, info.SQLState
			message = info.Message
			if errors.Is(result.Err, context.Canceled) {
				status.State = "cancelled"
			}
		}
		response.Shards = append(response.Shards, status)
		response.Rows = append(response.Rows, []any{result.Shard.Label, result.Shard.DB, status.State, fmt.Sprint(result.Affected), fmt.Sprint(status.DurationMS), message})
		if progress != nil {
			progress(QueryProgress{RunID: req.RunID, Done: i + 1, Total: len(results), Failed: failed, Shard: result.Shard.LabelDB()})
		}
	}
	incomplete := failed + cancelled
	response.Partial = response.Partial || incomplete > 0 && incomplete < len(results)
	return response, nil
}

// beginRun registers one execution. Reads may overlap freely; a write or a
// migration (exclusive) refuses to start while another one is in flight.
func (s *Service) beginRun(parent context.Context, id string, exclusive bool) (context.Context, func(), error) {
	if id == "" {
		id = "default"
	}
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	if exclusive && s.running {
		s.mu.Unlock()
		cancel()
		return nil, nil, fmt.Errorf("another write or migration is already running")
	}
	if _, busy := s.runs[id]; busy {
		s.mu.Unlock()
		cancel()
		return nil, nil, fmt.Errorf("another query is already running")
	}
	if s.runs == nil {
		s.runs = map[string]context.CancelFunc{}
	}
	gen := s.runGen
	s.runs[id] = cancel
	if exclusive {
		s.running = true
	}
	s.mu.Unlock()
	return ctx, func() {
		cancel()
		s.mu.Lock()
		if s.runGen == gen {
			delete(s.runs, id)
			if exclusive {
				s.running = false
			}
		}
		s.mu.Unlock()
	}, nil
}

func (s *Service) cancelAllLocked() {
	for _, cancel := range s.runs {
		cancel()
	}
}

// Cancel stops the execution registered under runID; an empty runID stops
// everything that is running.
func (s *Service) Cancel(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if runID == "" {
		s.cancelAllLocked()
		return len(s.runs) > 0
	}
	cancel, ok := s.runs[runID]
	if ok {
		cancel()
	}
	return ok
}

func (s *Service) invalidateCatalogs() {
	s.catalogMu.Lock()
	s.catalogEpoch++
	clear(s.catalogs)
	s.catalogMu.Unlock()
}
func (s *Service) WarmCatalog(req CatalogRequest) (CatalogStatus, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return CatalogStatus{}, err
	}
	targetName := targetString(req.Service, req.Storage, req.Selector)
	key := catalogKey(req)
	s.catalogMu.Lock()
	epoch := s.catalogEpoch
	if cat := s.catalogs[key]; cat != nil {
		status := catalogStatus(cat)
		s.catalogMu.Unlock()
		return status, nil
	}
	s.catalogMu.Unlock()
	targets, err := targetpkg.Resolve(cfg, targetName)
	if err != nil {
		return CatalogStatus{}, err
	}
	cat, err := repl.BuildCompletionCatalog(mgr, targets, cfg.ProbeConcurrency(len(targets)))
	if err != nil {
		return CatalogStatus{}, err
	}
	s.catalogMu.Lock()
	if s.catalogEpoch != epoch {
		s.catalogMu.Unlock()
		return CatalogStatus{}, fmt.Errorf("catalog changed; refresh again")
	}
	if existing := s.catalogs[key]; existing != nil {
		cat = existing
	} else {
		if len(s.catalogs) >= 32 {
			clear(s.catalogs)
		}
		s.catalogs[key] = cat
	}
	status := catalogStatus(cat)
	s.catalogMu.Unlock()
	return status, nil
}

func (s *Service) Complete(req CompletionRequest) (CompletionResponse, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return CompletionResponse{}, err
	}
	key := catalogKey(req.CatalogRequest)
	s.catalogMu.Lock()
	cat := s.catalogs[key]
	s.catalogMu.Unlock()
	if cat == nil {
		if _, err := s.WarmCatalog(req.CatalogRequest); err != nil {
			return CompletionResponse{}, err
		}
		s.catalogMu.Lock()
		cat = s.catalogs[key]
		s.catalogMu.Unlock()
	}
	if cat == nil {
		return CompletionResponse{}, nil
	}
	pos := req.Cursor
	if pos < 0 || pos > len(req.SQL) {
		pos = len(req.SQL)
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return CompletionResponse{}, err
	}
	s.catalogMu.Lock()
	if s.catalogs[key] != cat {
		s.catalogMu.Unlock()
		return CompletionResponse{}, fmt.Errorf("catalog changed; refresh again")
	}
	for _, ref := range complete.NeededColumnsAt(req.SQL, pos, cat) {
		if cat.ColumnsLoaded(ref.Schema, ref.Name) {
			continue
		}
		s.catalogMu.Unlock()
		cols, cov := repl.FetchCompletionColumns(mgr, targets, cfg.ProbeConcurrency(len(targets)), ref.Schema, ref.Name)
		s.catalogMu.Lock()
		if s.catalogs[key] != cat {
			s.catalogMu.Unlock()
			return CompletionResponse{}, fmt.Errorf("catalog changed; refresh again")
		}
		cat.SetColumnsWithCoverage(ref.Schema, ref.Name, cols, cov)
	}
	result := complete.CompleteAt(req.SQL, pos, cat)
	s.catalogMu.Unlock()
	response := CompletionResponse{ReplaceStart: result.ReplaceStart}
	limit := len(result.Candidates)
	if limit > 100 {
		limit = 100
	}
	for _, candidate := range result.Candidates[:limit] {
		response.Candidates = append(response.Candidates, CompletionCandidate{
			Label: candidate.Display, Insert: candidate.Insert, Detail: candidate.Detail,
			Coverage: candidate.Coverage, Kind: completionKind(candidate.Kind),
		})
	}
	return response, nil
}

func (s *Service) DatabaseTree(req CatalogRequest) (DatabaseTree, error) {
	if req.Refresh {
		s.invalidateCatalogs()
	}
	key := catalogKey(req)
	if _, err := s.WarmCatalog(req); err != nil {
		return DatabaseTree{}, err
	}
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	cat := s.catalogs[key]
	if cat == nil {
		return DatabaseTree{}, nil
	}
	bySchema := make(map[string][]RelationNode)
	for _, relation := range cat.Relations {
		if complete.IsSystemSchema(relation.Schema) || !relation.SelectableKind() {
			continue
		}
		coverage := ""
		if count := cat.Coverage[complete.RelationCoverageKey(relation.Schema, relation.Name)]; count > 0 && count < cat.Shards {
			coverage = fmt.Sprintf("%d/%d", count, cat.Shards)
		}
		node := RelationNode{Schema: relation.Schema, Name: relation.Name, Kind: relation.Kind, Coverage: coverage}
		for _, column := range cat.Columns {
			if column.Schema == relation.Schema && column.Relation == relation.Name {
				node.Columns = append(node.Columns, ColumnNode{Name: column.Name, Type: column.Type})
			}
		}
		bySchema[relation.Schema] = append(bySchema[relation.Schema], node)
	}
	var schemas []string
	for schema := range bySchema {
		schemas = append(schemas, schema)
	}
	sort.Strings(schemas)
	out := DatabaseTree{}
	for _, schema := range schemas {
		relations := bySchema[schema]
		sort.Slice(relations, func(i, j int) bool { return relations[i].Name < relations[j].Name })
		out.Schemas = append(out.Schemas, SchemaNode{Name: schema, Relations: relations})
	}
	return out, nil
}

// Do not publish a delayed fetch into a newer catalog, even under the same key.
func (s *Service) cacheColumns(key string, cat *complete.Catalog, epoch uint64, schema, relation string, columns []complete.Column, cov map[string]int) bool {
	s.catalogMu.Lock()
	defer s.catalogMu.Unlock()
	if epoch != s.catalogEpoch || cat != s.catalogs[key] {
		return false
	}
	if cat != nil {
		cat.SetColumnsWithCoverage(schema, relation, columns, cov)
	}
	return true
}

func (s *Service) RelationColumns(req CatalogRequest, schema, relation string) ([]ColumnNode, error) {
	key := catalogKey(req)
	s.catalogMu.Lock()
	epoch, cat := s.catalogEpoch, s.catalogs[key]
	s.catalogMu.Unlock()
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return nil, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return nil, err
	}
	columns, cov := repl.FetchCompletionColumns(mgr, targets, cfg.ProbeConcurrency(len(targets)), schema, relation)
	if !s.cacheColumns(key, cat, epoch, schema, relation, columns, cov) {
		return nil, fmt.Errorf("catalog changed; refresh again")
	}
	out := make([]ColumnNode, 0, len(columns))
	for _, column := range columns {
		out = append(out, ColumnNode{Name: column.Name, Type: column.Type})
	}
	return out, nil
}

func (s *Service) Settings() (RuntimeSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg == nil {
		return RuntimeSettings{}, fmt.Errorf("application is closed")
	}
	return runtimeSettings(s.cfg), nil
}

// UpdateSettings changes the live GUI session immediately. Persist=true also
// saves config.yaml atomically after creating a private backup beside it.
func (s *Service) UpdateSettings(req SettingsUpdateRequest) (SettingsUpdateResponse, error) {
	if strings.TrimSpace(req.StatementTimeout) == "" {
		return SettingsUpdateResponse{}, fmt.Errorf("statement_timeout is required")
	}
	query, err := parseDurationSetting("query_timeout", req.QueryTimeout, false)
	if err != nil {
		return SettingsUpdateResponse{}, err
	}
	if query <= 0 {
		return SettingsUpdateResponse{}, fmt.Errorf("query_timeout must be greater than zero")
	}
	migrationTimeout, err := parseDurationSetting("migration_timeout", req.MigrationTimeout, true)
	if err != nil {
		return SettingsUpdateResponse{}, err
	}
	if req.MaxRows < 0 {
		return SettingsUpdateResponse{}, fmt.Errorf("max_rows must be zero (unlimited) or greater")
	}
	if req.FanoutConcurrency < 0 {
		return SettingsUpdateResponse{}, fmt.Errorf("fanout_concurrency must be zero or greater")
	}
	fanoutMode := strings.ToLower(strings.TrimSpace(req.FanoutMode))
	if fanoutMode != "parallel" && fanoutMode != "sequential" {
		return SettingsUpdateResponse{}, fmt.Errorf("fanout_mode must be parallel or sequential")
	}
	writeErrorMode := strings.ToLower(strings.TrimSpace(req.WriteErrorMode))
	if writeErrorMode != "stop" && writeErrorMode != "continue" {
		return SettingsUpdateResponse{}, fmt.Errorf("write_error_mode must be stop or continue")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg == nil || s.mgr == nil {
		return SettingsUpdateResponse{}, fmt.Errorf("application is closed")
	}
	if s.running || len(s.runs) > 0 {
		return SettingsUpdateResponse{}, fmt.Errorf("stop the running query before changing execution settings")
	}
	// Tools, EXPLAIN and completion read s.cfg without registering a run, so the
	// shared config is never mutated in place: a copy is edited and swapped in.
	next := *s.cfg
	cfg := &next
	maxRows := req.MaxRows
	cfg.StatementTimeout = strings.TrimSpace(req.StatementTimeout)
	cfg.LockTimeout = strings.TrimSpace(req.LockTimeout)
	cfg.QueryTimeout = config.Duration(query)
	cfg.MigrationTimeout = config.Duration(migrationTimeout)
	cfg.MaxRows = &maxRows
	cfg.FanoutMode = fanoutMode
	cfg.FanoutConcurrency = req.FanoutConcurrency
	cfg.WriteErrorMode = writeErrorMode
	cfg.WriteModeDefault = req.WriteModeDefault
	autoKeymap, timing, impact := req.AutoKeymap, req.Timing, req.Impact
	suggest, expanded := req.Suggest, req.Expanded
	cfg.AutoKeymap, cfg.Timing, cfg.Impact = &autoKeymap, &timing, &impact
	cfg.Suggest, cfg.Expanded = &suggest, &expanded

	if err := preflight.Gate(cfg, preflight.Run(cfg), preflight.Options{}); err != nil {
		return SettingsUpdateResponse{}, err
	}
	backup := ""
	if req.Persist {
		backup, err = backupConfig(cfg.Path())
		if err != nil {
			return SettingsUpdateResponse{}, err
		}
		if err = cfg.Save(); err != nil {
			return SettingsUpdateResponse{}, fmt.Errorf("save config: %w", err)
		}
	}
	s.cfg = cfg
	s.configGen++
	s.mgr.SetReadTimeout(cfg.StatementTimeout)
	// Tool and completion sessions retain the old settings.
	if session := s.toolSession; session != nil {
		s.toolSession = nil
		go session.Close()
	}
	if session := s.completeSession; session != nil {
		s.completeSession = nil
		go session.Close()
	}
	return SettingsUpdateResponse{Settings: runtimeSettings(cfg), BackupPath: backup}, nil
}

func runtimeSettings(cfg *config.Config) RuntimeSettings {
	writeErrorMode := "stop"
	if !cfg.StopWritesOnError() {
		writeErrorMode = "continue"
	}
	return RuntimeSettings{
		ConfigPath: cfg.Path(), StatementTimeout: cfg.StatementTimeout, LockTimeout: cfg.LockTimeout,
		QueryTimeout: time.Duration(cfg.QueryTimeout).String(), MigrationTimeout: time.Duration(cfg.MigrationTimeout).String(),
		MaxRows: cfg.MaxRowsValue(), FanoutMode: cfg.FanoutMode, FanoutConcurrency: cfg.FanoutConcurrency,
		WriteErrorMode: writeErrorMode, WriteModeDefault: cfg.WriteModeDefault,
		AutoKeymap: cfg.AutoKeymapEnabled(), Timing: cfg.TimingEnabled(), Impact: cfg.ImpactEnabled(),
		Suggest: cfg.SuggestEnabled(), Expanded: cfg.ExpandedDefault(),
	}
}

func parseDurationSetting(name, value string, emptyAllowed bool) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" && emptyAllowed {
		return 0, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", name, err)
	}
	if parsed < 0 {
		return 0, fmt.Errorf("%s must not be negative", name)
	}
	return parsed, nil
}

func backupConfig(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read config for backup: %w", err)
	}
	base := path + ".bak." + time.Now().Format("20060102-150405")
	for i := 0; i < 100; i++ {
		backup := base
		if i > 0 {
			backup = fmt.Sprintf("%s.%d", base, i)
		}
		file, openErr := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(openErr, os.ErrExist) {
			continue
		}
		if openErr != nil {
			return "", fmt.Errorf("create config backup: %w", openErr)
		}
		if _, writeErr := file.Write(data); writeErr != nil {
			_ = file.Close()
			_ = os.Remove(backup)
			return "", fmt.Errorf("write config backup: %w", writeErr)
		}
		if syncErr := file.Sync(); syncErr != nil {
			_ = file.Close()
			_ = os.Remove(backup)
			return "", fmt.Errorf("sync config backup: %w", syncErr)
		}
		if closeErr := file.Close(); closeErr != nil {
			_ = os.Remove(backup)
			return "", fmt.Errorf("close config backup: %w", closeErr)
		}
		return backup, nil
	}
	return "", fmt.Errorf("could not allocate a unique config backup name")
}

func (s *Service) PreviewMigration(req MigrationPreviewRequest) (MigrationPreview, error) {
	if strings.TrimSpace(req.SQL) == "" {
		return MigrationPreview{}, fmt.Errorf("migration SQL is empty")
	}
	cfg, _, err := s.dbSnapshot()
	if err != nil {
		return MigrationPreview{}, err
	}
	name := filepath.Base(strings.TrimSpace(req.Name))
	if name == "" || name == "." {
		name = "migration.sql"
	}
	var out bytes.Buffer
	err = repl.MigratePreviewSQL(cfg, targetString(req.Service, req.Storage, req.Selector), name, req.SQL,
		repl.MigrateOptions{Canary: req.Canary, Batch: req.Batch, Resume: req.Resume, Force: req.Force}, &out)
	if err != nil {
		return MigrationPreview{}, err
	}
	return MigrationPreview{Text: out.String()}, nil
}

// ApplyMigration applies one rollout stage and persists successful shards in
// the same local ledger used by the CLI. A new call with Resume=true advances
// to the next stage, so the operator can inspect the canary/batch result first.
func (s *Service) ApplyMigration(parent context.Context, req MigrationApplyRequest, progress func(QueryProgress)) (MigrationApplyResponse, error) {
	sqlText := strings.TrimSpace(req.SQL)
	if sqlText == "" {
		return MigrationApplyResponse{}, fmt.Errorf("migration SQL is empty")
	}
	if !req.WriteMode || !s.writeAllowed(req.Service, req.Storage) {
		return MigrationApplyResponse{}, fmt.Errorf("migrations require write mode")
	}
	name := filepath.Base(strings.TrimSpace(req.Name))
	if name == "" || name == "." {
		return MigrationApplyResponse{}, fmt.Errorf("migration name is required")
	}
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return MigrationApplyResponse{}, err
	}
	targets, err := targetpkg.Resolve(cfg, targetString(req.Service, req.Storage, req.Selector))
	if err != nil {
		return MigrationApplyResponse{}, err
	}
	if len(targets) == 0 {
		return MigrationApplyResponse{}, fmt.Errorf("no shards selected")
	}
	storage, err := storageConfig(cfg, req.Service, req.Storage)
	if err != nil {
		return MigrationApplyResponse{}, err
	}
	plan, err := migration.PlanBody(sqlText, storage.Prod && cfg.MigrationTimeout <= 0)
	if err != nil {
		return MigrationApplyResponse{}, err
	}
	expected := writeConfirmation(req.Storage, storage.Prod, plan.NonTransactional)
	if strings.TrimSpace(req.Confirmation) != expected {
		return MigrationApplyResponse{}, fmt.Errorf("confirmation mismatch: type %q to execute", expected)
	}

	ledger, err := store.LoadApplied()
	if err != nil {
		return MigrationApplyResponse{}, fmt.Errorf("load migration ledger: %w", err)
	}
	ctxKey := req.Service + "/" + req.Storage
	unlock, err := ledger.Lock(ctxKey, name)
	if err != nil {
		return MigrationApplyResponse{}, err
	}
	defer unlock()
	if err = ledger.CheckTargets(ctxKey, name, targets); err != nil && (!req.Force || req.Resume) {
		return MigrationApplyResponse{}, err
	}
	checksum := migration.Checksum(sqlText)
	if err := ledger.CheckRevision(ctxKey, name, checksum, req.Resume, req.Force); err != nil {
		return MigrationApplyResponse{}, err
	}

	byLabel := make(map[string]cluster.Shard, len(targets))
	for _, shard := range targets {
		byLabel[shard.Label] = shard
	}
	rollout, err := s.migrationStages(cfg, targets, MigrationPreviewRequest{Service: req.Service, Storage: req.Storage, Selector: req.Selector, Name: req.Name, SQL: req.SQL, Canary: req.Canary, Batch: req.Batch, Resume: req.Resume, Force: req.Force}, ledger)
	if err != nil {
		return MigrationApplyResponse{}, err
	}
	if rollout.PlanToken != req.PlanToken {
		return MigrationApplyResponse{}, fmt.Errorf("migration plan changed; review and confirm the current stage")
	}
	response := MigrationApplyResponse{
		Name: name, Checksum: checksum, Stage: 1, StageTotal: len(rollout.Stages),
		Skipped: len(rollout.Skipped), NonAtomic: plan.NonTransactional,
	}
	if len(rollout.Stages) == 0 {
		response.Completed = true
		return response, nil
	}
	stageLabels := rollout.Stages[0]
	stageTargets := make([]cluster.Shard, 0, len(stageLabels))
	for _, label := range stageLabels {
		stageTargets = append(stageTargets, byLabel[label])
	}

	ctx, done, err := s.beginRun(parent, req.RunID, true)
	if err != nil {
		return MigrationApplyResponse{}, err
	}
	defer done()

	payload := sqlText
	if !plan.NonTransactional {
		payload, err = migration.BuildTransactional(sqlText, storage.MigrationRole, cfg.StatementTimeout, cfg.LockTimeout)
		if err != nil {
			return MigrationApplyResponse{}, err
		}
	}
	exec := func(execCtx context.Context, shard cluster.Shard) (int64, error) {
		if plan.NonTransactional {
			return mgr.ExecScript(execCtx, shard, plan.Statements)
		}
		return mgr.ExecOnce(execCtx, shard, payload)
	}
	if !s.currentWrite(cfg, mgr, req.Service, req.Storage) {
		return MigrationApplyResponse{}, fmt.Errorf("migration configuration or write permission changed")
	}
	var reset []string
	if !req.Resume {
		reset = ledger.ResetLabels(ctxKey, name, targets)
	}
	// Starting a fresh run invalidates recorded successes. A cancellation
	// received before dispatch must leave the previous revision resumable.
	if err := ctx.Err(); err != nil {
		return MigrationApplyResponse{}, err
	}
	if err = ledger.StartStage(ctxKey, name, checksum, reset, stageTargets); err != nil {
		return MigrationApplyResponse{}, err
	}
	defer s.invalidateCatalogs()
	started := time.Now()
	results := mgr.ForEachShard(ctx, stageTargets, cfg.Concurrency(len(stageTargets)), time.Duration(cfg.MigrationTimeout), cfg.StopWritesOnError(), exec)
	response.DurationMS = time.Since(started).Milliseconds()
	now := time.Now().Format("2006-01-02 15:04:05")
	var unknown []string
	success := map[string]string{}
	cancelled := 0
	for i, result := range results {
		status := ShardStatus{Label: result.Shard.Label, Database: result.Shard.DB, State: "applied", Affected: result.Affected, DurationMS: result.Duration.Milliseconds()}
		if result.Err != nil {
			response.Failed++
			if errors.Is(result.Err, context.Canceled) {
				cancelled++
			}
			if errors.Is(result.Err, db.ErrUnconfirmed) {
				unknown = append(unknown, result.Shard.Label)
			}
			info := db.ClassifyError(result.Err)
			status.State, status.Error, status.SQLState = "failed", info.Message, info.SQLState
			if errors.Is(result.Err, context.Canceled) {
				status.State = "cancelled"
			}
		} else {
			response.Applied++
			success[result.Shard.Label] = now
		}
		response.Shards = append(response.Shards, status)
		if progress != nil {
			progress(QueryProgress{RunID: req.RunID, Done: i + 1, Total: len(results), Failed: response.Failed - cancelled, Shard: result.Shard.LabelDB()})
		}
	}
	// Include unconfirmed shards even if persisting or checking the ledger
	// returns an error. Only stages in this plan remain to be applied.
	for _, stage := range rollout.Stages {
		for _, label := range stage {
			if _, ok := success[label]; !ok {
				response.PendingShards = append(response.PendingShards, label)
			}
		}
	}
	response.Remaining = len(response.PendingShards)
	if err := ledger.FinishStage(ctxKey, name, success, unknown...); err != nil {
		return response, fmt.Errorf("migration executed but ledger could not be saved; verify before retrying: %w", err)
	}
	if err := ledger.CheckTargets(ctxKey, name, stageTargets); err != nil {
		for _, result := range results {
			if errors.Is(result.Err, db.ErrUnconfirmed) {
				err = fmt.Errorf("%w; %s: %w", err, result.Shard.Label, result.Err)
			}
		}
		return response, err
	}
	response.Completed = response.Remaining == 0 && response.Failed == 0
	return response, nil
}

// RunTool executes a whitelisted read-only Terox command and captures its
// existing renderer output for the tools workspace.
func (s *Service) RunTool(req ToolRequest) (ToolResponse, error) {
	cfg, mgr, out, err := s.toolContext(0)
	if err != nil {
		return ToolResponse{}, err
	}
	target := targetString(req.Service, req.Storage, req.Selector)
	// Only the pg_stat_statements snapshot/diff needs state between calls. Every
	// other tool gets its own short-lived command context, so a long \doctor
	// never blocks a quick \find, \count or \d issued meanwhile.
	if !toolNeedsSession(req.Command) {
		selector, err := repl.RunGUICommand(cfg, mgr, target, req.Command, out)
		return out.response(selector), err
	}
	session, err := s.commandSession(cfg, mgr, &s.toolSession)
	if err != nil {
		return ToolResponse{}, err
	}
	selector, err := session.Run(target, req.Command, out)
	return out.response(selector), err
}

// Keep stateful sessions bound to the manager and settings that created them.
func (s *Service) commandSession(cfg *config.Config, mgr *db.Manager, slot **repl.GUICommandSession) (*repl.GUICommandSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg != cfg || s.mgr != mgr || s.mgr == nil {
		return nil, fmt.Errorf("connection changed; refresh the tool result")
	}
	if *slot == nil {
		session, err := repl.NewGUICommandSession(cfg, mgr)
		if err != nil {
			return nil, err
		}
		*slot = session
	}
	return *slot, nil
}

func toolNeedsSession(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return false
	}
	name := strings.TrimPrefix(strings.ToLower(fields[0]), "\\")
	return name == "statements" || name == "workload"
}

// ExplainRequest asks for a structured plan. Analyze executes the query (read
// only) and must carry the confirmation phrase "execute".
type ExplainRequest struct {
	Service      string `json:"service"`
	Storage      string `json:"storage"`
	Selector     string `json:"selector"`
	SQL          string `json:"sql"`
	Analyze      bool   `json:"analyze"`
	AllShards    bool   `json:"allShards"`
	Confirmation string `json:"confirmation"`
	RunID        string `json:"runId"`
}

func (s *Service) ExplainPlan(parent context.Context, req ExplainRequest) (repl.GUIExplainResult, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return repl.GUIExplainResult{}, err
	}
	// Registered like a query so that a long ANALYZE across shards can be stopped.
	runID := req.RunID
	if runID == "" {
		runID = "explain"
	}
	ctx, done, err := s.beginRun(parent, runID, false)
	if err != nil {
		return repl.GUIExplainResult{}, err
	}
	defer done()
	return repl.GUIExplain(ctx, cfg, mgr, repl.GUIExplainRequest{
		Target: targetString(req.Service, req.Storage, req.Selector), SQL: req.SQL,
		Analyze: req.Analyze, AllShards: req.AllShards, Confirmation: req.Confirmation,
	})
}

func (s *Service) ImpactPreview(req QueryRequest) (string, error) {
	cfg, mgr, _, err := s.querySnapshot(req.Generation)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := repl.RunGUIImpactPreview(cfg, mgr, targetString(req.Service, req.Storage, req.Selector), req.SQL, &out); err != nil {
		return out.String(), err
	}
	return out.String(), nil
}

// A confirmation can outlive Reload or a settings save while no run is
// registered. Zero denotes a direct request without a separate preview.
func (s *Service) querySnapshot(expected uint64) (*config.Config, *db.Manager, uint64, error) {
	cfg, mgr, err := s.dbSnapshot()
	if err != nil {
		return nil, nil, 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	generation := s.configGen + 1
	if s.cfg != cfg || s.mgr != mgr || expected != 0 && expected != generation {
		return nil, nil, 0, fmt.Errorf("query configuration changed; review the query again")
	}
	return cfg, mgr, generation, nil
}

func (s *Service) dbSnapshot() (*config.Config, *db.Manager, error) {
	cfg, mgr, err := s.snapshot()
	if err != nil {
		return nil, nil, err
	}
	if err = preflight.Gate(cfg, preflight.Run(cfg), preflight.Options{}); err != nil {
		return nil, nil, err
	}
	return cfg, mgr, nil
}
func (s *Service) snapshot() (*config.Config, *db.Manager, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg == nil || s.mgr == nil {
		return nil, nil, fmt.Errorf("application is closed")
	}
	return s.cfg, s.mgr, nil
}

func targetString(service, storage, selector string) string {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		selector = "all"
	}
	return service + "/" + storage + "/" + selector
}

func storageConfig(cfg *config.Config, service, storage string) (*config.Storage, error) {
	svc := cfg.Services[service]
	if svc == nil {
		return nil, fmt.Errorf("unknown service %q", service)
	}
	st := svc.Storages[storage]
	if st == nil {
		return nil, fmt.Errorf("unknown storage %q in service %q", storage, service)
	}
	return st, nil
}

func catalogKey(req CatalogRequest) string {
	return targetString(req.Service, req.Storage, req.Selector)
}

func catalogStatus(cat *complete.Catalog) CatalogStatus {
	status := CatalogStatus{Ready: cat != nil}
	if cat == nil {
		return status
	}
	status.Functions, status.Schemas, status.Shards = len(cat.Functions), len(cat.Schemas), cat.Shards
	for _, relation := range cat.Relations {
		if !complete.IsSystemSchema(relation.Schema) && relation.SelectableKind() {
			status.Relations++
		}
	}
	var problems []string
	for name, segment := range cat.Segments {
		if segment.Degraded() {
			problems = append(problems, name+": "+segment.Status.String())
		}
	}
	sort.Strings(problems)
	status.Degraded = len(problems) > 0
	status.Description = strings.Join(problems, ", ")
	return status
}

func completionKind(kind complete.CandKind) string {
	switch kind {
	case complete.KRelation:
		return "relation"
	case complete.KColumn:
		return "column"
	case complete.KFunction:
		return "function"
	case complete.KSchema:
		return "schema"
	default:
		return "keyword"
	}
}

// partialRowLimit caps rows sent per shard while a query is still running.
const partialRowLimit = 200

func partialShard(sr db.ShardResult) (*ShardStatus, []string, [][]any) {
	status := &ShardStatus{Label: sr.Shard.Label, Database: sr.Shard.DB, State: "ok"}
	if sr.Err != nil {
		info := db.ClassifyError(sr.Err)
		status.State, status.Error, status.SQLState = "error", info.Message, info.SQLState
		if errors.Is(sr.Err, context.Canceled) {
			status.State = "cancelled"
		}
		return status, nil, nil
	}
	if sr.Result == nil {
		return status, nil, nil
	}
	status.Rows = len(sr.Result.Rows)
	status.DurationMS = sr.Result.Duration.Milliseconds()
	if !sr.Result.IsSelect {
		return status, nil, nil
	}
	rows := sr.Result.Rows
	if len(rows) > partialRowLimit {
		rows = rows[:partialRowLimit]
	}
	return status, sr.Result.Columns, normaliseRows(rows)
}

func mergeRows(results []db.ShardResult) ([]string, [][]any, []string, map[int]map[int]string) {
	info := map[int]map[int]string{}
	var cols []string
	var rows [][]any
	if len(results) == 1 && results[0].Err == nil && results[0].Result != nil && results[0].Result.IsSelect {
		cols, rows = results[0].Result.Columns, results[0].Result.Rows
	} else {
		cols, rows = render.Merge(results)
	}
	display := normaliseRows(rows)
	// One byte per cell. Display values stay strings across the JS bridge,
	// including bigint and numeric; export restores their original JSON types.
	kinds := make([]string, len(rows))
	for i, row := range rows {
		var flags strings.Builder
		for j, v := range row {
			if a, ok := v.(db.JSONArray); ok {
				if info[i] == nil {
					info[i] = map[int]string{}
				}
				info[i][j] = a.ComparisonInfo()
			}
			kind := byte('s')
			switch v.(type) {
			case bool, int, int16, int32, int64, uint32, float32, float64, pgtype.Numeric, json.RawMessage, db.JSONArray:
				if text, ok := display[i][j].(string); ok && json.Valid([]byte(text)) {
					kind = 'j'
				}
			}
			flags.WriteByte(kind)
		}
		kinds[i] = flags.String()
	}
	return cols, display, kinds, info
}

func normaliseRows(rows [][]any) [][]any {
	out := make([][]any, len(rows))
	for i, row := range rows {
		out[i] = make([]any, len(row))
		for j, value := range row {
			if value != nil {
				out[i][j] = render.FormatValue(value)
			}
		}
	}
	return out
}
