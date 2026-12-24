// Package explain reads and compares PostgreSQL JSON execution plans.
package explain

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Misestimate measures the discrepancy between estimated and observed row counts.
type Misestimate struct {
	Node      string
	Relation  string
	Estimated float64
	Actual    float64
	Ratio     float64 // The ratio is symmetric for overestimates and underestimates.
}

// TopMisestimates ranks cardinality errors of at least 10x in analyzed plans. A zero limit
// returns all qualifying nodes.
func TopMisestimates(root *Root, limit int) []Misestimate {
	if root == nil {
		return nil
	}
	var out []Misestimate
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.ActualRows != nil {
			loops := 1.0
			if n.ActualLoops != nil && *n.ActualLoops > 0 {
				loops = *n.ActualLoops
			}
			actual := *n.ActualRows * loops
			ratio := misestimateRatio(n.PlanRows, actual)
			if ratio >= 10 {
				rel := n.RelationName
				if rel == "" {
					rel = n.Alias
				}
				out = append(out, Misestimate{n.NodeType, rel, n.PlanRows, actual, ratio})
			}
		}
		for i := range n.Plans {
			walk(&n.Plans[i])
		}
	}
	walk(&root.Plan)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Ratio > out[j].Ratio })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func misestimateRatio(est, actual float64) float64 {
	if est < 1 {
		est = 1
	}
	if actual < 1 {
		actual = 1
	}
	if est > actual {
		return est / actual
	}
	return actual / est
}

// Node represents one operation in a PostgreSQL plan tree.
type Node struct {
	NodeType           string  `json:"Node Type"`
	Strategy           string  `json:"Strategy"`
	ParentRelationship string  `json:"Parent Relationship"`
	JoinType           string  `json:"Join Type"`
	RelationName       string  `json:"Relation Name"`
	Schema             string  `json:"Schema"` // VERBOSE disambiguates same-named relations.
	Alias              string  `json:"Alias"`
	IndexName          string  `json:"Index Name"`
	CTEName            string  `json:"CTE Name"`
	SubplanName        string  `json:"Subplan Name"`
	PlanRows           float64 `json:"Plan Rows"`
	PlanWidth          int     `json:"Plan Width"`
	TotalCost          float64 `json:"Total Cost"`

	ActualRows      *float64 `json:"Actual Rows"`
	ActualLoops     *float64 `json:"Actual Loops"`
	ActualTotalTime *float64 `json:"Actual Total Time"`

	RowsRemovedByFilter  *float64 `json:"Rows Removed by Filter"`
	RowsRemovedByJoin    *float64 `json:"Rows Removed by Join Filter"`
	RowsRemovedByRecheck *float64 `json:"Rows Removed by Index Recheck"`
	Filter               string   `json:"Filter"`
	JoinFilter           string   `json:"Join Filter"`
	IndexCond            string   `json:"Index Cond"`
	HashCond             string   `json:"Hash Cond"`
	MergeCond            string   `json:"Merge Cond"`
	HeapFetches          *float64 `json:"Heap Fetches"`

	SortKey  []string `json:"Sort Key"`
	GroupKey []string `json:"Group Key"`

	SortMethod    string   `json:"Sort Method"`
	SortSpaceUsed *float64 `json:"Sort Space Used"` // kB
	SortSpaceType string   `json:"Sort Space Type"`

	HashBatches  *int     `json:"Hash Batches"`
	PeakMemoryKB *float64 `json:"Peak Memory Usage"` // kB
	DiskUsageKB  *float64 `json:"Disk Usage"`        // kB spilled to disk
	HashAggBatch *int     `json:"HashAgg Batches"`

	CacheHits   *float64 `json:"Cache Hits"`   // Memoize
	CacheMisses *float64 `json:"Cache Misses"` // Memoize

	SharedReadBlocks  *float64 `json:"Shared Read Blocks"`
	TempReadBlocks    *float64 `json:"Temp Read Blocks"`
	TempWrittenBlocks *float64 `json:"Temp Written Blocks"`

	IOReadTime  *float64 `json:"I/O Read Time"`  // Milliseconds, when track_io_timing is enabled.
	IOWriteTime *float64 `json:"I/O Write Time"` // Milliseconds.
	WALRecords  *float64 `json:"WAL Records"`    // EXPLAIN (WAL), PG13+
	WALFPI      *float64 `json:"WAL FPI"`
	WALBytes    *float64 `json:"WAL Bytes"`

	SubplansRemoved *int `json:"Subplans Removed"`
	WorkersPlanned  *int `json:"Workers Planned"`
	WorkersLaunched *int `json:"Workers Launched"`

	Plans []Node `json:"Plans"`
}

// Trigger records the measured cost of a trigger.
type Trigger struct {
	Name  string  `json:"Trigger Name"`
	Time  float64 `json:"Time"`
	Calls float64 `json:"Calls"`
}

type jitTiming struct {
	Timing struct {
		Total float64 `json:"Total"`
	} `json:"Timing"`
}

// Root represents one entry in the array returned by EXPLAIN (FORMAT JSON).
type Root struct {
	Plan          Node              `json:"Plan"`
	PlanningTime  float64           `json:"Planning Time"`
	ExecutionTime float64           `json:"Execution Time"`
	Triggers      []Trigger         `json:"Triggers"`
	JIT           *jitTiming        `json:"JIT"`
	Settings      map[string]string `json:"Settings"`
}

// Parse decodes a PostgreSQL JSON plan.
func Parse(jsonText string) (*Root, error) {
	jsonText = strings.TrimSpace(jsonText)
	var roots []Root
	if err := json.Unmarshal([]byte(jsonText), &roots); err != nil {
		return nil, fmt.Errorf("parse EXPLAIN json: %w", err)
	}
	if len(roots) == 0 {
		return nil, fmt.Errorf("empty EXPLAIN output")
	}
	if len(roots) != 1 || strings.TrimSpace(roots[0].Plan.NodeType) == "" {
		return nil, fmt.Errorf("expected a single EXPLAIN plan with a root Node Type")
	}
	return &roots[0], nil
}

const (
	Critical = "CRITICAL"
	Warning  = "WARNING"
	Info     = "INFO"
)

// Finding links a diagnosis to the plan evidence behind it.
type Finding struct {
	RuleID     string   `json:"rule"`
	Severity   string   `json:"severity"`
	Node       string   `json:"node,omitempty"`
	Title      string   `json:"title"`
	Evidence   []string `json:"evidence,omitempty"`
	Hypothesis string   `json:"hypothesis,omitempty"`
	Checks     []string `json:"checks,omitempty"`
	Actions    []string `json:"actions,omitempty"`
	Confidence float64  `json:"confidence"` // 0..1
	Impact     string   `json:"impact,omitempty"`
}

// Analysis summarizes plan metrics and diagnostic findings.
type Analysis struct {
	Analyzed      bool
	PlanningTime  float64
	ExecutionTime float64
	RowsReturned  float64
	RowsProcessed float64
	DiskReadMB    float64
	TempMB        float64
	MainProblem   string
	Risk          string
	Findings      []Finding
	// NotEvaluated distinguishes missing evidence from a rule that ran and found no issue.
	NotEvaluated []string
}

const blockMB = 8.0 / 1024.0

func loops(n *Node) float64 {
	if n.ActualLoops != nil && *n.ActualLoops > 0 {
		return *n.ActualLoops
	}
	return 1
}

func nodeTotalTime(n *Node) float64 {
	if n.ActualTotalTime == nil {
		return 0
	}
	return *n.ActualTotalTime * loops(n)
}

// TotalCost includes the inputs. Use the same estimate as the plan tree.
func exclusiveCost(n *Node) float64 {
	cost := n.TotalCost
	for i := range n.Plans {
		cost -= n.Plans[i].TotalCost
	}
	return max(0, cost)
}

func exclusiveTime(n *Node) float64 {
	t := nodeTotalTime(n)
	for i := range n.Plans {
		t -= nodeTotalTime(&n.Plans[i])
	}
	if t < 0 {
		return 0
	}
	return t
}

func isScan(n *Node) bool {
	return strings.Contains(n.NodeType, "Scan")
}

// Analyze evaluates a plan when the server version is unknown.
func Analyze(root *Root) *Analysis { return AnalyzeVersion(root, 0) }

// AnalyzeVersion applies rules supported by the server version and available plan data.
func AnalyzeVersion(root *Root, serverVer int) *Analysis {
	a := &Analysis{
		PlanningTime:  root.PlanningTime,
		ExecutionTime: root.ExecutionTime,
		Analyzed:      root.Plan.ActualTotalTime != nil,
	}
	if root.Plan.ActualRows != nil {
		a.RowsReturned = *root.Plan.ActualRows * loops(&root.Plan)
	}

	exec := root.ExecutionTime
	if exec <= 0 {
		exec = nodeTotalTime(&root.Plan)
	}

	var mainNode *Node
	var mainExcl, mainCost float64

	var walk func(n *Node)
	walk = func(n *Node) {
		if a.Analyzed {
			if e := exclusiveTime(n); e > mainExcl {
				mainExcl, mainNode = e, n
			}
		} else if cost := exclusiveCost(n); cost > mainCost {
			mainCost, mainNode = cost, n
		}
		if isScan(n) && n.NodeType != "Bitmap Index Scan" && n.ActualRows != nil {
			r := *n.ActualRows
			if n.RowsRemovedByFilter != nil {
				r += *n.RowsRemovedByFilter
			}
			a.RowsProcessed += r * loops(n)
		}
		for i := range n.Plans {
			walk(&n.Plans[i])
		}
	}
	walk(&root.Plan)

	eng := &engine{root: root, exec: exec, serverVer: serverVer, caps: capsOf(root), notEval: map[string]string{}}
	eng.run()
	a.Findings = eng.findings
	a.NotEvaluated = eng.notEvaluatedList()

	// Parent buffer counts already include the children.
	// Summing the tree would double-count them.
	if root.Plan.SharedReadBlocks != nil {
		a.DiskReadMB = *root.Plan.SharedReadBlocks * blockMB
	}
	if root.Plan.TempWrittenBlocks != nil {
		a.TempMB = *root.Plan.TempWrittenBlocks * blockMB
	}

	if mainNode != nil {
		a.MainProblem = nodeLabel(mainNode)
		if a.Analyzed && exec > 0 {
			pct := 100 * mainExcl / exec
			if pct > 100 {
				pct = 100
			}
			// Subtracting child times only estimates self time,
			// especially when workers run in parallel.
			a.MainProblem += fmt.Sprintf("  (~%.0f%% est. self time)", pct)
		}
	}
	if a.Analyzed {
		a.Risk = riskFromFindings(a.Findings)
	} else {
		// An estimated plan has no runtime measurements.
		a.Risk = "unknown"
	}
	return a
}

// Fingerprint identifies plan structure and access paths, ignoring costs, timings, row counts
// and literals so equivalent plans group together across shards.
func Fingerprint(root *Root) string {
	var b strings.Builder
	var walk func(n *Node)
	walk = func(n *Node) {
		b.WriteString(n.NodeType)
		if n.Strategy != "" {
			b.WriteByte('/')
			b.WriteString(n.Strategy)
		}
		if n.JoinType != "" {
			b.WriteByte(':')
			b.WriteString(n.JoinType)
		}
		if n.RelationName != "" {
			b.WriteByte(' ')
			if n.Schema != "" {
				b.WriteString(strconv.Quote(n.Schema))
				b.WriteByte('.')
			}
			b.WriteString(strconv.Quote(n.RelationName))
		}
		if n.IndexName != "" {
			b.WriteString(" idx:")
			b.WriteString(strconv.Quote(n.IndexName))
		}
		if len(n.Plans) > 0 {
			b.WriteByte('(')
			for i := range n.Plans {
				if i > 0 {
					b.WriteByte(',')
				}
				walk(&n.Plans[i])
			}
			b.WriteByte(')')
		}
	}
	walk(&root.Plan)
	return b.String()
}

// Shape summarizes access paths for display.
func Shape(root *Root) string {
	var scans []string
	var walk func(n *Node)
	walk = func(n *Node) {
		if isScan(n) && n.NodeType != "Bitmap Index Scan" {
			scans = append(scans, scanDesc(n))
		}
		for i := range n.Plans {
			walk(&n.Plans[i])
		}
	}
	walk(&root.Plan)
	if len(scans) == 0 {
		return root.Plan.NodeType
	}
	return strings.Join(scans, " + ")
}

func scanDesc(n *Node) string {
	switch {
	case n.IndexName != "" && n.RelationName != "":
		return n.NodeType + " using " + n.IndexName + " on " + n.RelationName
	case n.IndexName != "":
		return n.NodeType + " using " + n.IndexName
	case n.RelationName != "":
		return n.NodeType + " on " + n.RelationName
	}
	return n.NodeType
}

// ExecMS returns execution time in milliseconds or zero for an estimated plan.
func (r *Root) ExecMS() float64 {
	if r.ExecutionTime > 0 {
		return r.ExecutionTime
	}
	return nodeTotalTime(&r.Plan)
}

func nodeLabel(n *Node) string {
	s := n.NodeType
	switch {
	case n.RelationName != "":
		s += " on " + n.RelationName
		// Keep aliases distinct in self-joins.
		if n.Alias != "" && n.Alias != n.RelationName {
			s += " " + n.Alias
		}
	case n.IndexName != "":
		s += " using " + n.IndexName
	case n.CTEName != "":
		s += " on " + n.CTEName
	}
	return s
}

func relOr(n *Node, def string) string {
	if n.RelationName != "" {
		return n.RelationName
	}
	return def
}

func quoteIdentSuggest(s string) string {
	simple := s != ""
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c == '_' || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '$'
		if i == 0 {
			ok = c == '_' || (c >= 'a' && c <= 'z')
		}
		if !ok {
			simple = false
			break
		}
	}
	if simple {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func relSuggest(n *Node, def string) string {
	if n.RelationName == "" {
		return def
	}
	return quoteIdentSuggest(n.RelationName)
}

func filterIndexSuggestion(n *Node) string {
	col := "<column>"
	if n.Filter != "" {
		col = n.Filter
	}
	return fmt.Sprintf("consider an index covering the filter (a partial index if it selects a small fraction):\n"+
		"  CREATE INDEX CONCURRENTLY ON %s (...)  WHERE %s;", relSuggest(n, "<table>"), col)
}

func exprIndexHint(cond string) bool {
	l := strings.ToLower(cond)
	if strings.TrimSpace(l) == "" {
		return false
	}
	for _, p := range []string{"lower(", "upper(", "coalesce(", "date_trunc(", "to_char("} {
		if strings.Contains(l, p) {
			return true
		}
	}
	return false
}

func condSnippet(cond string) string {
	cond = strings.TrimSpace(cond)
	// Truncate by rune so a multibyte identifier stays valid UTF-8.
	if r := []rune(cond); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return cond
}

func timeNote(share float64) string {
	if share <= 0 {
		return ""
	}
	return fmt.Sprintf(" — %.0f%% of total time on this node", 100*share)
}

// Comparison reports changes in metrics, access paths and findings between two plans.
type Comparison struct {
	Before, After *Analysis
	AccessChanges []string
	Resolved      []string
	Introduced    []string
}

// Include both schema and alias to distinguish same-named relations and self-joins.
func scanRelKey(n *Node) string {
	rel := n.RelationName
	if n.Schema != "" {
		rel = n.Schema + "." + rel
	}
	if n.Alias != "" && n.Alias != n.RelationName {
		rel += " " + n.Alias
	}
	return rel
}

// Changing indexes can alter the access path without changing the scan node type.
func scanMap(n *Node, m map[string]string) {
	if n.RelationName != "" && strings.Contains(n.NodeType, "Scan") {
		if k := scanRelKey(n); k != "" {
			if _, ok := m[k]; !ok {
				val := n.NodeType
				if n.IndexName != "" {
					val += " using " + n.IndexName
				}
				m[k] = val
			}
		}
	}
	for i := range n.Plans {
		scanMap(&n.Plans[i], m)
	}
}

// Compare stable finding keys rather than messages containing measured values.
func findingKeys(a *Analysis) map[string]string {
	s := map[string]string{}
	for _, f := range a.Findings {
		s[f.RuleID+"\x00"+f.Node] = f.Title
	}
	return s
}

// Compare reports changes from the first plan to the second.
func Compare(before, after *Root) *Comparison {
	c := &Comparison{Before: Analyze(before), After: Analyze(after)}

	bm, am := map[string]string{}, map[string]string{}
	scanMap(&before.Plan, bm)
	scanMap(&after.Plan, am)

	rels := map[string]bool{}
	for r := range bm {
		rels[r] = true
	}
	for r := range am {
		rels[r] = true
	}
	names := make([]string, 0, len(rels))
	for r := range rels {
		names = append(names, r)
	}
	sortStrings(names)
	for _, rel := range names {
		b, a := bm[rel], am[rel]
		switch {
		case b != "" && a != "" && b != a:
			c.AccessChanges = append(c.AccessChanges, fmt.Sprintf("%s: %s → %s", rel, b, a))
		case b == "" && a != "":
			c.AccessChanges = append(c.AccessChanges, fmt.Sprintf("%s: (new) %s", rel, a))
		case b != "" && a == "":
			c.AccessChanges = append(c.AccessChanges, fmt.Sprintf("%s: %s → (gone)", rel, b))
		}
	}

	bk, ak := findingKeys(c.Before), findingKeys(c.After)
	for k, title := range bk {
		if _, still := ak[k]; !still {
			c.Resolved = append(c.Resolved, title)
		}
	}
	for k, title := range ak {
		if _, had := bk[k]; !had {
			c.Introduced = append(c.Introduced, title)
		}
	}
	sortStrings(c.Resolved)
	sortStrings(c.Introduced)
	return c
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1] > s[j]; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}

func riskFromFindings(fs []Finding) string {
	risk := "low"
	for _, f := range fs {
		if f.Severity == Critical {
			return "high"
		}
		if f.Severity == Warning {
			risk = "medium"
		}
	}
	return risk
}
