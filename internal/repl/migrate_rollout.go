package repl

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"terox/internal/cluster"
	"terox/internal/db"
	"terox/internal/migration"
	"terox/internal/ui"
)

const replicationLagSQL = `SELECT coalesce(max(extract(epoch FROM replay_lag))::float8, 0) FROM pg_stat_replication`

func maxReplayLagSeconds(results []db.ShardResult) (float64, bool) {
	maxLag, any := 0.0, false
	for _, sr := range results {
		if sr.Err != nil || sr.Result == nil || len(sr.Result.Rows) == 0 || len(sr.Result.Rows[0]) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(str(sr.Result.Rows[0][0])), 64)
		if err != nil {
			continue
		}
		any = true
		if v > maxLag {
			maxLag = v
		}
	}
	return maxLag, any
}

// A missing replication metric does not by itself block the next stage.
func (r *REPL) replicationLagExceeded(maxLag time.Duration) (time.Duration, bool) {
	secs, ok := maxReplayLagSeconds(r.fanoutRead(replicationLagSQL))
	if !ok {
		return 0, false
	}
	d := time.Duration(secs * float64(time.Second))
	return d, d > maxLag
}

var buildVersion string

// SetVersion supplies the build version for rollout reports.
func SetVersion(v string) { buildVersion = v }

func (r *REPL) checksumMismatch(name, content string) bool {
	if r.applied == nil || name == "" {
		return false
	}
	prev, ok := r.applied.Checksum(r.service+"/"+r.storage, name)
	return ok && prev != migration.Checksum(content)
}

func (r *REPL) previewRollout(o migrateOpts) {
	labels := make([]string, len(r.targets))
	for i, s := range r.targets {
		labels[i] = s.Label
	}
	applied := map[string]bool{}
	if r.applied != nil {
		applied = migration.AppliedSetFromShards(r.applied.TargetShards(r.service+"/"+r.storage, filepath.Base(o.path), r.targets))
	}
	pl := migration.PlanRollout(labels, applied, o.resume, o.canary, o.batch)
	r.output().Printf("rollout plan: %d pending, %d skipped, %d stage(s)\n", len(pl.Pending), len(pl.Skipped), len(pl.Stages))
	for i, stage := range pl.Stages {
		kind := "batch"
		if i == 0 && o.canary {
			kind = "canary"
		}
		r.output().Printf("  stage %d (%s): %s\n", i+1, kind, strings.Join(stage, ", "))
	}
}

// Leave unfinished shards pending so a later resume can pick them up.
func (r *REPL) runStagedRollout(wrap bool, content, name string, plan migration.Plan, o migrateOpts) error {
	labels := make([]string, len(r.targets))
	labelToShard := map[string]cluster.Shard{}
	for i, s := range r.targets {
		labels[i] = s.Label
		labelToShard[s.Label] = s
	}
	applied := map[string]bool{}
	if r.applied != nil {
		applied = migration.AppliedSetFromShards(r.applied.TargetShards(r.service+"/"+r.storage, name, r.targets))
	}
	pl := migration.PlanRollout(labels, applied, o.resume, o.canary, o.batch)
	if len(pl.Pending) == 0 {
		r.output().Printf("all %d target shard(s) already applied for %s — nothing to roll out\n", len(labels), name)
		return nil
	}
	if len(pl.Skipped) > 0 {
		r.output().Printf("resume: skipping %d already-applied shard(s): %s\n", len(pl.Skipped), strings.Join(pl.Skipped, ", "))
	}
	r.output().Printf("rollout %s → %d pending shard(s) in %d stage(s) [%s]\n", name, len(pl.Pending), len(pl.Stages), r.targetLabel)

	saved := r.targets
	defer func() { r.targets = saved }()

	report := migration.RolloutReport{
		Migration: name, Checksum: migration.Checksum(content),
		Context: r.service + "/" + r.storage, Operator: os.Getenv("USER"),
		TeroxVer: buildVersion, StartedAt: r.now(), Mode: rolloutMode(plan, wrap), Stages: len(pl.Stages),
	}
	for _, s := range pl.Skipped {
		report.Shards = append(report.Shards, migration.ShardOutcome{Shard: s, Status: "skipped"})
	}

	paused := false
	for i, stage := range pl.Stages {
		if paused {
			for _, lbl := range stage {
				report.Shards = append(report.Shards, migration.ShardOutcome{Shard: lbl, Status: "pending"})
			}
			continue
		}
		// The initial command authorizes the first stage only.
		if i > 0 {
			if !r.confirmYes(fmt.Sprintf("stage %d/%d (%d shard(s)) — continue? [y/N] ", i+1, len(pl.Stages), len(stage))) {
				r.output().Println("paused — remaining shards left pending (re-run with --resume to continue)")
				for _, lbl := range stage {
					report.Shards = append(report.Shards, migration.ShardOutcome{Shard: lbl, Status: "pending"})
				}
				paused = true
				continue
			}
		}
		r.targets = shardsForLabels(stage, labelToShard)
		kind := "batch"
		if i == 0 && o.canary {
			kind = "canary"
		}
		r.output().Printf("— stage %d/%d (%s): %s\n", i+1, len(pl.Stages), kind, strings.Join(stage, ", "))
		var reset []string
		if i == 0 && !o.resume && r.applied != nil {
			reset = r.applied.ResetLabels(r.service+"/"+r.storage, name, saved)
		}
		results, err := r.execMigrationStage(name, content, wrap, reset)
		if err != nil {
			// A refused stage ran no statements.
			// Mark it pending rather than counting zero failures as success.
			r.output().Println(ui.Danger.Render("⚠ stage refused before execution — pausing rollout; resolve the cause and re-run with --resume"))
			for _, lbl := range stage {
				report.Shards = append(report.Shards, migration.ShardOutcome{Shard: lbl, Status: "pending", Error: oneLine(err.Error())})
			}
			paused = true
			continue
		}
		if err := r.recordApplied(name, results); err != nil {
			return err
		}
		anyFail := false
		for _, res := range results {
			oc := migration.ShardOutcome{Shard: res.Shard.Label, AffectedRows: res.Affected, DurationMS: res.Duration.Milliseconds(), Status: "applied"}
			if res.NotStarted {
				oc.Status = "pending"
				anyFail = true
			} else if res.Err != nil {
				oc.Status = "failed"
				oc.Error = oneLine(res.Err.Error())
				oc.SQLState = db.ClassifyError(res.Err).SQLState
				anyFail = true
			}
			report.Shards = append(report.Shards, oc)
		}
		if anyFail {
			r.output().Println(ui.Danger.Render("⚠ stage failed — pausing rollout; fix the cause and re-run with --resume to continue"))
			paused = true
		}
		// Check lag only between stages, after all writes in the current stage have succeeded.
		if !anyFail && o.maxLag > 0 && i < len(pl.Stages)-1 {
			if lag, exceeded := r.replicationLagExceeded(o.maxLag); exceeded {
				r.output().Println(ui.Danger.Render(fmt.Sprintf(
					"⚠ replication lag %.1fs exceeds --max-lag %s — pausing before next stage (re-run with --resume once standbys catch up)",
					lag.Seconds(), o.maxLag)))
				paused = true
			}
		}
	}
	report.FinishedAt = r.now()
	a, f, p, sk := report.Summary()
	r.output().Printf("rollout %s: applied %d, failed %d, pending %d, skipped %d\n", name, a, f, p, sk)
	if data, err := json.MarshalIndent(report, "", "  "); err == nil {
		r.output().Println(ui.Dim.Render("machine-readable report:"))
		r.output().Println(string(data))
	}
	if f > 0 || p > 0 {
		return fmt.Errorf("rollout incomplete: %d failed, %d pending (re-run with --resume)", f, p)
	}
	return nil
}

func rolloutMode(plan migration.Plan, wrap bool) string {
	switch {
	case plan.NonTransactional:
		return "non-transactional"
	case wrap:
		return "transactional"
	default:
		return "pass-through"
	}
}

func shardsForLabels(labels []string, m map[string]cluster.Shard) []cluster.Shard {
	out := make([]cluster.Shard, 0, len(labels))
	for _, l := range labels {
		if s, ok := m[l]; ok {
			out = append(out, s)
		}
	}
	return out
}
