package migration

// RolloutPlan partitions pending shards into ordered stages and tracks skipped shards.
type RolloutPlan struct {
	Pending []string
	Skipped []string
	Stages  [][]string
}

// PlanRollout preserves selection order, skipping applied shards on resume. A canary runs alone
// first. A nonpositive batch size groups all remaining shards in one stage.
func PlanRollout(allShards []string, appliedSet map[string]bool, resume, canary bool, batchSize int) RolloutPlan {
	var p RolloutPlan
	seen := make(map[string]bool, len(allShards))
	for _, s := range allShards {
		if seen[s] {
			continue // A repeated label must not run a migration twice.
		}
		seen[s] = true
		if resume && appliedSet[s] {
			p.Skipped = append(p.Skipped, s)
			continue
		}
		p.Pending = append(p.Pending, s)
	}
	rest := p.Pending
	if canary && len(rest) > 0 {
		p.Stages = append(p.Stages, []string{rest[0]})
		rest = rest[1:]
	}
	if batchSize <= 0 {
		if len(rest) > 0 {
			p.Stages = append(p.Stages, rest)
		}
		return p
	}
	for len(rest) > 0 {
		n := min(batchSize, len(rest))
		p.Stages = append(p.Stages, rest[:n])
		rest = rest[n:]
	}
	return p
}

// ShardOutcome records the result of applying a migration to one shard.
type ShardOutcome struct {
	Shard        string `json:"shard"`
	Status       string `json:"status"` // applied|failed|verified|pending|skipped
	SQLState     string `json:"sqlstate,omitempty"`
	Error        string `json:"error,omitempty"`
	AffectedRows int64  `json:"affected_rows"`
	DurationMS   int64  `json:"duration_ms"`
}

// RolloutReport collects per-shard outcomes for machine-readable reporting.
type RolloutReport struct {
	Migration  string         `json:"migration"`
	Checksum   string         `json:"checksum"`
	Context    string         `json:"context"`
	Operator   string         `json:"operator,omitempty"`
	TeroxVer   string         `json:"terox_version,omitempty"`
	StartedAt  string         `json:"started_at,omitempty"`
	FinishedAt string         `json:"finished_at,omitempty"`
	Mode       string         `json:"mode"` // transactional|non-transactional|pass-through
	Stages     int            `json:"stages"`
	Shards     []ShardOutcome `json:"shards"`
}

// Summary counts outcomes by status.
func (r RolloutReport) Summary() (applied, failed, pending, skipped int) {
	for _, s := range r.Shards {
		switch s.Status {
		case "applied", "verified":
			applied++
		case "failed":
			failed++
		case "pending":
			pending++
		case "skipped":
			skipped++
		}
	}
	return
}

// AppliedSetFromShards indexes previously applied shards by label for resume.
func AppliedSetFromShards(shards map[string]string) map[string]bool {
	set := make(map[string]bool, len(shards))
	for s := range shards {
		set[s] = true
	}
	return set
}
