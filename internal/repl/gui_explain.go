package repl

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"terox/internal/cluster"
	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/execution"
	"terox/internal/explain"
	"terox/internal/sqlsplit"
)

// GUIExplainRequest asks for the plan of one query. A plain EXPLAIN only
// plans; Analyze executes the query inside a read-only transaction and needs
// the confirmation phrase "execute", exactly like the guarded CLI flow.
type GUIExplainRequest struct {
	Target       string
	SQL          string
	Analyze      bool
	AllShards    bool // ANALYZE defaults to a single-shard canary
	Confirmation string
}

type GUIExplainResult struct {
	SQL           string           `json:"sql"`
	Analyzed      bool             `json:"analyzed"`
	ServerVersion int              `json:"serverVersion"`
	ShardCount    int              `json:"shardCount"`
	Warning       string           `json:"warning,omitempty"`
	Groups        []GUIPlanGroup   `json:"groups"`
	Failed        []GUIPlanFailure `json:"failed,omitempty"`
}

type GUIPlanFailure struct {
	Shard string `json:"shard"`
	Error string `json:"error"`
}

type GUIShardTime struct {
	Shard  string  `json:"shard"`
	ExecMS float64 `json:"execMs"`
}

// GUIPlanGroup is one distinct plan structure and the shards that chose it.
// The first group is the majority; the rest are outliers.
type GUIPlanGroup struct {
	Shape          string            `json:"shape"`
	Shards         []string          `json:"shards"`
	Representative string            `json:"representative"`
	Times          []GUIShardTime    `json:"times,omitempty"`
	PlanningMS     float64           `json:"planningMs"`
	ExecutionMS    float64           `json:"executionMs"`
	RowsReturned   float64           `json:"rowsReturned"`
	RowsProcessed  float64           `json:"rowsProcessed"`
	DiskReadMB     float64           `json:"diskReadMb"`
	TempMB         float64           `json:"tempMb"`
	MainProblem    string            `json:"mainProblem"`
	Risk           string            `json:"risk"`
	NotEvaluated   []string          `json:"notEvaluated,omitempty"`
	Findings       []explain.Finding `json:"findings"`
	Tree           explain.PlanNode  `json:"tree"`
	// PlanJSON is the representative's raw plan, used for baselines.
	PlanJSON string `json:"planJson"`
}

// GUIExplain runs EXPLAIN through the same option builder, safety refusals and
// rule engine as \explain, and returns the plans as data instead of text.
func GUIExplain(ctx context.Context, cfg *config.Config, mgr *db.Manager, req GUIExplainRequest) (GUIExplainResult, error) {
	query := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(req.SQL), ";"))
	if query == "" {
		return GUIExplainResult{}, fmt.Errorf("no query given")
	}
	// EXPLAIN applies to the first statement only; anything after a ";" would be
	// sent to the server as a plain statement.
	if parts := sqlsplit.Split(query); len(parts) != 1 {
		return GUIExplainResult{}, fmt.Errorf("EXPLAIN takes one statement, got %d — select a single query", len(parts))
	}
	if req.Analyze {
		if execution.IsWrite(query) {
			return GUIExplainResult{}, fmt.Errorf("EXPLAIN ANALYZE would execute this writing query — use the estimated plan instead")
		}
		if strings.TrimSpace(req.Confirmation) != "execute" {
			return GUIExplainResult{}, fmt.Errorf("confirmation mismatch: type %q", "execute")
		}
	}
	r, err := newSession(cfg, false)
	if err != nil {
		return GUIExplainResult{}, err
	}
	r.mgr.Close()
	mgr = mgr.WithReadTimeout(cfg.StatementTimeout)
	r.mgr = mgr

	if err := r.applyTarget(req.Target); err != nil {
		return GUIExplainResult{}, err
	}
	if len(r.targets) == 0 {
		return GUIExplainResult{}, fmt.Errorf("no shard selected")
	}
	result := GUIExplainResult{SQL: query, Analyzed: req.Analyze, ServerVersion: r.serverVersion()}
	if req.Analyze {
		if d := execution.Classify(query); d.Level == execution.RiskVolatileSideEffect && len(d.Reasons) > 0 {
			result.Warning = "EXPLAIN ANALYZE executes the query: " + d.Reasons[0] + "; the read-only ROLLBACK cannot undo external side effects"
		}
	}
	shards := r.targets
	if req.Analyze && !req.AllShards {
		shards = shards[:1]
	}
	result.ShardCount = len(shards)
	explainSQL := explainSQLFor(explainOpts{analyze: req.Analyze}, result.ServerVersion, query)

	timeout := time.Duration(cfg.QueryTimeout)
	if req.Analyze {
		defer mgr.ScopedReadTimeout(r.stmtTimeout)()
		if st, ok := pgDurationToGo(r.stmtTimeout); ok && st+2*time.Second > timeout {
			timeout = st + 2*time.Second
		}
	}
	// readOnly=true: even a mis-classified statement cannot write.
	fanned := mgr.Fanout(ctx, shards, explainSQL, true, cfg.Concurrency(len(shards)), timeout)

	type parsed struct {
		shard cluster.Shard
		root  *explain.Root
		json  string
	}
	index := map[string]int{}
	members := [][]parsed{}
	for _, sr := range fanned {
		var root *explain.Root
		var text string
		err := sr.Err
		if err == nil && (sr.Result == nil || len(sr.Result.Rows) == 0 || len(sr.Result.Rows[0]) == 0) {
			err = fmt.Errorf("no plan returned")
		}
		if err == nil {
			if text, err = toJSON(sr.Result.Rows[0][0]); err == nil {
				root, err = explain.Parse(text)
			}
		}
		if err != nil {
			result.Failed = append(result.Failed, GUIPlanFailure{Shard: sr.Shard.Label, Error: db.ClassifyError(err).Message})
			continue
		}
		fingerprint := explain.Fingerprint(root)
		position, seen := index[fingerprint]
		if !seen {
			position = len(members)
			index[fingerprint] = position
			members = append(members, nil)
		}
		members[position] = append(members[position], parsed{sr.Shard, root, text})
	}
	if len(members) == 0 {
		if len(result.Failed) > 0 {
			return result, fmt.Errorf("no plans collected: %s", result.Failed[0].Error)
		}
		return result, fmt.Errorf("no plans collected")
	}
	sort.SliceStable(members, func(i, j int) bool { return len(members[i]) > len(members[j]) })
	for _, group := range members {
		// The slowest member represents the group: it is the one worth reading.
		rep := group[0]
		out := GUIPlanGroup{}
		for _, member := range group {
			out.Shards = append(out.Shards, member.shard.Label)
			if req.Analyze {
				out.Times = append(out.Times, GUIShardTime{Shard: member.shard.Label, ExecMS: member.root.ExecMS()})
				if member.root.ExecMS() > rep.root.ExecMS() {
					rep = member
				}
			}
		}
		analysis := explain.AnalyzeVersion(rep.root, result.ServerVersion)
		out.Shape, out.Representative = explain.Shape(rep.root), rep.shard.Label
		out.PlanningMS, out.ExecutionMS = analysis.PlanningTime, analysis.ExecutionTime
		out.RowsReturned, out.RowsProcessed = analysis.RowsReturned, analysis.RowsProcessed
		out.DiskReadMB, out.TempMB = analysis.DiskReadMB, analysis.TempMB
		out.MainProblem, out.Risk, out.NotEvaluated = analysis.MainProblem, analysis.Risk, analysis.NotEvaluated
		out.Findings = analysis.Findings
		if out.Findings == nil {
			out.Findings = []explain.Finding{}
		}
		out.Tree = explain.Tree(rep.root)
		out.PlanJSON = rep.json
		result.Groups = append(result.Groups, out)
	}
	return result, nil
}

// GUIPlanBaseline is one saved plan baseline (shared with \explain save).
type GUIPlanBaseline struct {
	Name     string `json:"name"`
	SQL      string `json:"sql"`
	Analyzed bool   `json:"analyzed"`
	Service  string `json:"service,omitempty"`
	Storage  string `json:"storage,omitempty"`
	Target   string `json:"target,omitempty"`
	SavedAt  string `json:"savedAt,omitempty"`
}

type GUISaveBaselineRequest struct {
	Name          string `json:"name"`
	SQL           string `json:"sql"`
	PlanJSON      string `json:"planJson"`
	Service       string `json:"service"`
	Storage       string `json:"storage"`
	Target        string `json:"target"`
	ServerVersion int    `json:"serverVersion"`
	Overwrite     bool   `json:"overwrite"`
}

// GUIPlanMetrics are the numbers compared between a baseline and a new plan.
type GUIPlanMetrics struct {
	Analyzed      bool    `json:"analyzed"`
	Cost          float64 `json:"cost"`
	ExecutionMS   float64 `json:"executionMs"`
	PlanningMS    float64 `json:"planningMs"`
	RowsProcessed float64 `json:"rowsProcessed"`
	DiskReadMB    float64 `json:"diskReadMb"`
	TempMB        float64 `json:"tempMb"`
	Findings      int     `json:"findings"`
	MainProblem   string  `json:"mainProblem"`
	Shape         string  `json:"shape"`
}

type GUIPlanComparison struct {
	Baseline      GUIPlanBaseline `json:"baseline"`
	SameSQL       bool            `json:"sameSql"`
	Before        GUIPlanMetrics  `json:"before"`
	After         GUIPlanMetrics  `json:"after"`
	AccessChanges []string        `json:"accessChanges"`
	Resolved      []string        `json:"resolved"`
	Introduced    []string        `json:"introduced"`
}

// GUIPlanBaselines lists saved baselines, newest first.
func GUIPlanBaselines() ([]GUIPlanBaseline, error) {
	dir, unlock, err := lockPlans()
	if err != nil {
		return nil, err
	}
	defer unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []GUIPlanBaseline
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || validBaselineName(name) != nil {
			continue
		}
		saved, err := readBaselineLocked(dir, name)
		if err != nil {
			continue
		}
		env := saved.env
		out = append(out, GUIPlanBaseline{Name: name, SQL: saved.query, Analyzed: env.Analyze,
			Service: env.Service, Storage: env.Storage, Target: env.Target, SavedAt: env.SavedAt})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SavedAt > out[j].SavedAt })
	return out, nil
}

// GUISavePlanBaseline stores a plan the GUI already has, in the same layout
// as \explain save, so the CLI can \explain compare against it too.
func GUISavePlanBaseline(req GUISaveBaselineRequest) error {
	env := planEnvelope{Service: req.Service, Storage: req.Storage, Target: req.Target, ServerVersion: req.ServerVersion, SavedAt: time.Now().Format("2006-01-02 15:04:05")}
	return saveBaseline(req.Name, req.SQL, req.PlanJSON, env, req.Overwrite)
}

func planMetrics(root *explain.Root) GUIPlanMetrics {
	analysis := explain.Analyze(root)
	return GUIPlanMetrics{
		Analyzed: analysis.Analyzed, Cost: root.Plan.TotalCost, ExecutionMS: analysis.ExecutionTime, PlanningMS: analysis.PlanningTime,
		RowsProcessed: analysis.RowsProcessed, DiskReadMB: analysis.DiskReadMB, TempMB: analysis.TempMB,
		Findings: len(analysis.Findings), MainProblem: analysis.MainProblem, Shape: explain.Shape(root),
	}
}

// GUIComparePlanBaseline compares a fresh plan with a saved baseline using the
// same explain.Compare as \explain compare. It never touches the database.
func GUIComparePlanBaseline(name, planJSON string) (GUIPlanComparison, error) {
	saved, err := loadBaseline(name)
	if err != nil {
		return GUIPlanComparison{}, err
	}
	before, env := saved.root, saved.env
	after, err := explain.Parse(planJSON)
	if err != nil {
		return GUIPlanComparison{}, err
	}
	cmp := explain.Compare(before, after)
	return GUIPlanComparison{
		Baseline: GUIPlanBaseline{Name: name, SQL: saved.query, Analyzed: env.Analyze,
			Service: env.Service, Storage: env.Storage, Target: env.Target, SavedAt: env.SavedAt},
		Before: planMetrics(before), After: planMetrics(after),
		AccessChanges: nonNil(cmp.AccessChanges), Resolved: nonNil(cmp.Resolved), Introduced: nonNil(cmp.Introduced),
	}, nil
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
