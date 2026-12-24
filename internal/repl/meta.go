package repl

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"terox/internal/cluster"
	"terox/internal/config"
	"terox/internal/db"
	"terox/internal/migration"
	"terox/internal/store"
	"terox/internal/ui"
	"terox/internal/wizard"
)

var errSelectQuit = fmt.Errorf("selection cancelled")

func (r *REPL) selectContext(presetService string) error {
	services := r.cfg.ServiceNames()
	if len(services) == 0 {
		return fmt.Errorf("no services configured")
	}
	const back = "← back"
	level := 0
	var service, storage string
	if presetService != "" {
		if svc, ok := r.cfg.Services[presetService]; !ok || svc == nil {
			return fmt.Errorf("unknown service %q", presetService)
		}
		service, level = presetService, 1
	}
	for {
		switch level {
		case 0:
			if len(services) == 1 {
				service, level = services[0], 1
				continue
			}
			s, aborted, err := r.huhSelect("Service", services)
			if err != nil {
				return err
			}
			if aborted {
				return errSelectQuit
			}
			service, level = s, 1
		case 1:
			storages := r.cfg.StorageNames(service)
			if len(storages) == 0 {
				return fmt.Errorf("service %q has no storages", service)
			}
			opts := append([]string{back}, storages...)
			s, aborted, err := r.huhSelect("Storage ("+service+")  ·  Esc = back", opts)
			if err != nil {
				return err
			}
			if aborted || s == back {
				if len(services) == 1 {
					return errSelectQuit // With only one service there is no parent menu.
				}
				level = 0
				continue
			}
			storage, level = s, 2
		case 2:
			if err := r.bindStorage(service, storage); err != nil {
				return err
			}
			goBack, err := r.selectShardMenu(true)
			if err != nil {
				return err
			}
			if goBack {
				level = 1
				continue
			}
			r.clearTargetResults()
			return nil
		}
	}
}

func (r *REPL) bindStorage(service, storage string) error {
	svc, ok := r.cfg.Services[service]
	if !ok || svc == nil {
		return fmt.Errorf("unknown service %q", service)
	}
	st, ok := svc.Storages[storage]
	if !ok || st == nil {
		return fmt.Errorf("unknown or empty storage %q in service %q", storage, service)
	}
	shards, err := cluster.Expand(st)
	if err != nil {
		return err
	}
	if err := r.switchHistory(service); err != nil {
		return fmt.Errorf("switch history to service %q: %w", service, err)
	}
	switched := r.storage != "" && (r.service != service || r.storage != storage)
	r.service = service
	r.storage = storage
	r.shards = shards
	r.prod = st.Prod
	r.migrationRole = st.MigrationRole
	// Write permission belongs to the current connection.
	// Never carry it to another service or storage.
	if switched && r.writeMode {
		r.writeMode = false
		r.output().Println(ui.Dim.Render("write mode reset to read-only (context changed)"))
	}
	// The new storage may have a different schema.
	r.resetCatalog()
	return nil
}

// Clear the previous result only after the new selector was accepted.
// Otherwise a cancelled menu or an invalid position would lose the export.
func (r *REPL) clearTargetResults() {
	// Invalidate data associated with the previous selection.
	r.lastQuery = ""
	r.lastWorkload = nil
	r.clearLastResult()
}

type ctxSnapshot struct {
	service, storage, targetLabel string
	shards, targets               []cluster.Shard
	prod                          bool
	migrationRole                 string
	// Canceling a selection must restore write mode too,
	// since binding a different storage resets it.
	writeMode bool
}

func (r *REPL) snapshotContext() ctxSnapshot {
	return ctxSnapshot{r.service, r.storage, r.targetLabel, r.shards, r.targets, r.prod, r.migrationRole, r.writeMode}
}

func (r *REPL) restoreContext(s ctxSnapshot) {
	if s.service != "" && s.service != r.histService {
		if err := r.switchHistory(s.service); err != nil {
			r.output().Printf("warning: could not restore history for service %s: %v\n", s.service, err)
		}
	}
	r.service, r.storage, r.targetLabel = s.service, s.storage, s.targetLabel
	r.shards, r.targets, r.prod = s.shards, s.targets, s.prod
	r.migrationRole = s.migrationRole
	r.writeMode = s.writeMode
	// Rebuild the completion snapshot for the restored selection.
	r.resetCatalog()
}

func (r *REPL) loadStorage(service, storage, shardSel string) error {
	// CLI and cached Desktop sessions must keep the same target on failure.
	previous := r.snapshotContext()
	if err := r.bindStorage(service, storage); err != nil {
		return err
	}
	if err := r.resolveTargets(shardSel); err != nil {
		r.restoreContext(previous)
		return err
	}
	r.clearTargetResults()
	return nil
}

func (r *REPL) selectShardMenu(allowBack bool) (goBack bool, err error) {
	if len(r.shards) == 1 {
		r.targets = r.shards
		r.targetLabel = r.shards[0].Label
		r.healthStale = true
		return false, nil
	}
	const backItem = "← back"
	opts := []string{"all", "custom (e.g. 0,1,3..7)"}
	opts = append(opts, shardMenuLabels(r.shards)...)
	if allowBack {
		opts = append([]string{backItem}, opts...)
	}
	title := fmt.Sprintf("Shard — %s/%s (%d total)", r.service, r.storage, len(r.shards))
	if allowBack {
		title += "  ·  Esc = back"
	}
	choice, aborted, err := r.huhSelect(title, opts)
	if err != nil {
		return false, err
	}
	if (aborted && allowBack) || choice == backItem {
		return true, nil
	}
	if aborted {
		return false, fmt.Errorf("cancelled")
	}
	sel := shardSelectorFromChoice(choice)
	if strings.HasPrefix(choice, "custom") {
		sel, err = r.requiredAnswer("shards (e.g. 0,1,3..7 or all): ")
		if err != nil {
			return false, err
		}
	}
	return false, r.resolveTargets(sel)
}

func (r *REPL) applyTarget(target string) error {
	parts := strings.SplitN(target, "/", 3)
	if len(parts) < 2 {
		return fmt.Errorf("target must be service/storage[/selector], got %q", target)
	}
	sel := "all"
	if len(parts) == 3 && strings.TrimSpace(parts[2]) != "" {
		sel = parts[2]
	}
	return r.loadStorage(parts[0], parts[1], sel)
}

func (r *REPL) retarget(sel string) error {
	if len(r.shards) == 0 {
		return fmt.Errorf("no storage selected")
	}
	if err := r.resolveTargets(sel); err != nil {
		return err
	}
	r.resetCatalog()
	r.clearTargetResults()
	r.output().Printf("→ %s\n", r.contextLabel())
	return nil
}

func (r *REPL) resolveTargets(sel string) error {
	if len(r.shards) == 1 && (sel == "" || strings.EqualFold(sel, "all")) {
		r.targets = r.shards
		r.targetLabel = r.shards[0].Label
		r.healthStale = true
		return nil
	}

	if sel == "" {
		opts := append([]string{"all", "custom (e.g. 0,1,3..7)"}, shardMenuLabels(r.shards)...)
		choice, aborted, err := r.huhSelect(fmt.Sprintf("Shard (%d total)", len(r.shards)), opts)
		if err != nil {
			return err
		}
		if aborted {
			return fmt.Errorf("cancelled")
		}
		if strings.HasPrefix(choice, "custom") {
			sel, err = r.requiredAnswer("shards (e.g. 0,1,3..7 or all): ")
			if err != nil {
				return err
			}
		} else {
			sel = shardSelectorFromChoice(choice)
		}
	}

	if strings.HasPrefix(strings.TrimSpace(sel), "@") {
		resolved, err := r.shardSetSelector(strings.TrimPrefix(strings.TrimSpace(sel), "@"))
		if err != nil {
			return err
		}
		sel = resolved
	}
	targets, label, err := cluster.ParseSelector(r.shards, sel)
	if err != nil {
		return err
	}
	r.targets = targets
	r.targetLabel = label
	r.healthStale = true
	return nil
}

func positionSelector(pos int) string { return fmt.Sprintf("%d..%d", pos, pos) }

func shardMenuLabels(shards []cluster.Shard) []string {
	out := make([]string, len(shards))
	for i, s := range shards {
		out[i] = strconv.Itoa(s.Position) + " · " + labelWithDB(s)
	}
	return out
}

func shardSelectorFromChoice(choice string) string {
	// A bare position can match a different shard's numeric label.
	sel, _, _ := strings.Cut(choice, " · ")
	return store.PositionalSelector(sel)
}

func (r *REPL) runMeta(line string) (quit bool, err error) {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return false, nil
	}
	dst := r.out
	out := r.output()
	if out.Err() != nil {
		return false, out.Err()
	}
	r.out = out
	defer func() { r.out = dst; out.Finish(&err) }()
	cmd := fields[0]
	args := fields[1:]
	// Commands accepting quoted arguments must preserve embedded whitespace.
	var qargs []string
	switch cmd {
	case "\\i", "\\include", "\\migrate", "\\m", "\\export", "\\run", "\\unsave":
		qargs, err = tokenizeArgs(strings.TrimSpace(rawTail(line, 1)))
		if err != nil {
			return false, err
		}
	}

	switch cmd {
	case "\\q", "\\quit":
		if len(args) != 0 {
			return false, fmt.Errorf("usage: \\quit")
		}
		if r.writeMode {
			r.output().Println(ui.Dim.Render("(left in write mode)"))
		}
		return true, nil

	case "\\?", "\\help":
		r.printHelp(args)

	case "\\use":
		preset := ""
		if len(args) > 0 {
			preset = args[0]
		}
		snap := r.snapshotContext()
		if err := r.selectContext(preset); err != nil {
			if errors.Is(err, errSelectQuit) {
				r.restoreContext(snap)
				return false, nil
			}
			r.restoreContext(snap)
			return false, err
		}
		r.output().Printf("→ %s\n", r.contextLabel())

	case "\\c", "\\connect":
		if len(args) == 0 {
			return false, fmt.Errorf("usage: \\c <storage> [shard|all]")
		}
		shardSel := ""
		if len(args) > 1 {
			// Treat space-separated shard numbers like a comma-separated selector. Dropping
			// later arguments would silently narrow the selection.
			shardSel = strings.Join(args[1:], ",")
		}
		if err := r.loadStorage(r.service, args[0], shardSel); err != nil {
			return false, err
		}

	case "\\l", "\\list":
		r.printList()

	case "\\shards":
		r.printShards()

	case "\\shard", "\\s":
		sel := ""
		if len(args) > 0 {
			sel = strings.Join(args, ",")
		}
		return false, r.retarget(sel)

	case "\\sets":
		return false, r.doShardSets(args)

	case "\\add":
		svc, sto, e := wizard.Run(r.cfg)
		if e != nil {
			return false, e
		}
		r.output().Printf("Added %s/%s. Switch with \\use %s\n", svc, sto, svc)

	case "\\write":
		if len(args) == 0 {
			r.output().Printf("write mode is %s\n", onOff(r.writeMode))
			return false, nil
		}
		// Reject extra arguments rather than silently accepting a different command.
		if len(args) > 1 {
			return false, fmt.Errorf("usage: \\write on|off")
		}
		switch strings.ToLower(args[0]) {
		case "on":
			r.writeMode = true
		case "off":
			r.writeMode = false
		default:
			return false, fmt.Errorf("usage: \\write on|off")
		}
		r.output().Printf("write mode %s\n", onOff(r.writeMode))

	case "\\timing":
		on, e := parseOnOff(args, r.timing)
		if e != nil {
			return false, fmt.Errorf("\\timing: %w", e)
		}
		r.timing = on
		r.output().Printf("timing %s\n", onOff(r.timing))

	case "\\maxrows":
		if len(args) > 1 {
			return false, fmt.Errorf("usage: \\maxrows [count]")
		}
		if len(args) == 0 {
			r.output().Printf("maxrows = %s\n", maxRowsLabel(r.maxRows))
			return false, nil
		}
		n, e := parseMaxRows(args[0])
		if e != nil {
			return false, e
		}
		r.maxRows = n
		r.output().Printf("maxrows = %s\n", maxRowsLabel(r.maxRows))

	case "\\h", "\\history":
		return false, r.runHistory(args)

	case "\\e", "\\edit":
		sql, e := r.editInEditor(r.lastQuery)
		if e != nil {
			return false, e
		}
		if strings.TrimSpace(sql) != "" {
			r.recordHistory(strings.TrimSpace(sql)) // Keep secrets out of both memory and disk history.
			return false, r.runStatement(strings.TrimSuffix(strings.TrimSpace(sql), ";"))
		}

	case "\\i", "\\include":
		o, err := parseFileArgs(qargs)
		if err != nil {
			return false, fmt.Errorf("usage: \\i [--allowed] [--resume|--canary|--batch N] [--max-lag D] [--force] <file.sql>")
		}
		// Send the file as one request so its own transaction boundaries stay intact.
		return false, r.runMigrationFile(false, o)

	case "\\migrate", "\\m":
		o, err := parseFileArgs(qargs)
		if err != nil {
			return false, fmt.Errorf("usage: \\migrate [--allowed] [--resume|--canary|--batch N] [--max-lag D] [--force] <file.sql>")
		}
		// The migration wrapper owns the transaction, role and timeout settings.
		return false, r.runMigrationFile(true, o)

	case "\\timeout":
		return false, r.setTimeout(args)

	case "\\dt":
		return false, r.runStatement(listTablesSQL)

	case "\\dn":
		return false, r.runStatement(listSchemasSQL)

	case "\\di":
		return false, r.runStatement(listIndexesSQL)

	case "\\d":
		if len(args) == 0 {
			return false, r.runStatement(listTablesSQL)
		} else {
			return false, r.doDescribe(strings.TrimSpace(rawTail(line, 1)))
		}

	case "\\count":
		return false, r.doCount(args, line)

	case "\\locate", "\\find":
		return false, r.doLocate(args, line)

	case "\\diff":
		if len(args) > 0 {
			args = []string{strings.TrimSpace(rawTail(line, 1))}
		}
		return false, r.doDiff(args)

	case "\\ping":
		if len(args) != 0 {
			return false, fmt.Errorf("usage: \\ping")
		}
		return false, r.doPing()

	case "\\activity":
		return false, r.doActivity(args)

	case "\\locks":
		if len(args) != 0 {
			return false, fmt.Errorf("usage: \\locks")
		}
		return false, r.doLocks()

	case "\\blockers":
		return false, r.doBlockers(args)

	case "\\longtx":
		return false, r.doLongtx(args)

	case "\\statements", "\\workload":
		return false, r.doStatements(args)

	case "\\copy":
		return false, r.doCopy(line)

	case "\\advise":
		return false, r.doAdvise(line)

	case "\\lint":
		return false, r.doLint(line)

	case "\\cancel":
		return false, r.doSignalBackend(args, false)

	case "\\terminate":
		return false, r.doSignalBackend(args, true)

	case "\\explain":
		return false, r.doExplain(args, line)

	case "\\doctor":
		return false, r.doDoctor(args)

	case "\\heal":
		return false, r.doHeal(args)

	case "\\completion":
		return false, r.doCompletion(args)

	case "\\editor":
		return false, r.doEditor(args)

	case "\\layout":
		return false, r.doLayout(args)

	case "\\compare":
		return false, r.doCompare(args)

	case "\\export":
		return false, r.doExport(qargs)

	case "\\save":
		return false, r.doSave(rawTail(line, 1))

	case "\\run":
		return false, r.doRun(qargs)

	case "\\queries":
		return false, r.doQueries()

	case "\\unsave":
		return false, r.doUnsave(qargs)

	case "\\x":
		if len(args) != 0 {
			return false, fmt.Errorf("usage: \\x")
		}
		r.expanded = !r.expanded
		r.output().Printf("expanded display %s\n", onOff(r.expanded))

	case "\\impact":
		on, e := parseOnOff(args, r.impact)
		if e != nil {
			return false, fmt.Errorf("\\impact: %w", e)
		}
		r.impact = on
		r.output().Printf("write impact preview %s\n", onOff(r.impact))

	case "\\suggest":
		on, e := parseOnOff(args, r.suggest)
		if e != nil {
			return false, fmt.Errorf("\\suggest: %w", e)
		}
		r.suggest = on
		r.output().Printf("inline suggestions %s\n", onOff(r.suggest))

	case "\\watch":
		return false, r.doWatch(args, line)

	case "\\g":
		return false, r.doRepeat(args, false)

	case "\\gx":
		return false, r.doRepeat(args, true)

	case "\\grep":
		return false, r.doGrep(args)

	case "\\sizes":
		return false, r.doSizes(args)

	default:
		if sug := suggestMeta(cmd); sug != "" {
			return false, fmt.Errorf("unknown command %q — did you mean %s? (try \\?)", cmd, sug)
		}
		return false, fmt.Errorf("unknown command %q (try \\?)", cmd)
	}
	return false, nil
}

// Recheck the current write policy on replay.
// The previous request may have run before writes were disabled.
func (r *REPL) doRepeat(args []string, expanded bool) error {
	if strings.TrimSpace(r.lastQuery) == "" {
		return fmt.Errorf("no previous query to repeat")
	}
	sql := r.lastQuery
	if len(args) > 0 {
		if len(r.shards) == 0 {
			return fmt.Errorf("no storage selected")
		}
		targets, label, err := cluster.ParseSelector(r.shards, strings.Join(args, ","))
		if err != nil {
			return err
		}
		savedTargets, savedLabel := r.targets, r.targetLabel
		r.targets, r.targetLabel = targets, label
		defer func() { r.targets, r.targetLabel = savedTargets, savedLabel }()
	}
	if expanded {
		savedExpanded := r.expanded
		r.expanded = true
		defer func() { r.expanded = savedExpanded }()
	}
	return r.runStatement(sql)
}

func suggestMeta(cmd string) string {
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	maxDist := 2
	if len(cmd) <= 4 {
		maxDist = 1
	}
	type cand struct {
		name string
		d    int
	}
	var cands []cand
	for _, m := range metaCommands {
		if d := levenshtein(cmd, strings.ToLower(m)); d <= maxDist {
			cands = append(cands, cand{m, d})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].d != cands[j].d {
			return cands[i].d < cands[j].d
		}
		return cands[i].name < cands[j].name
	})
	if len(cands) > 3 {
		cands = cands[:3]
	}
	names := make([]string, len(cands))
	for i, c := range cands {
		names[i] = c.name
	}
	return strings.Join(names, ", ")
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min3(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}

type migrateOpts struct {
	expected string // exact byte digest of the previewed file, when supplied
	path     string
	dryRun   bool
	resume   bool
	canary   bool
	batch    int // Zero groups all remaining shards in one stage.
	force    bool
	maxLag   time.Duration // Zero disables the replication lag gate.
	check    bool
}

func (o migrateOpts) staged() bool { return o.resume || o.canary || o.batch > 0 }

func parseFileArgs(args []string) (migrateOpts, error) {
	o := migrateOpts{dryRun: true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--allowed":
			o.dryRun = false
		case "--dry-run":
			o.dryRun = true
		case "--resume":
			o.resume = true
		case "--canary":
			o.canary = true
		case "--force":
			o.force = true
		case "--expect":
			if i+1 >= len(args) || len(args[i+1]) != 64 || o.expected != "" {
				return o, fmt.Errorf("--expect needs one file checksum")
			}
			i++
			o.expected = args[i]
		case "--check":
			o.check = true
		case "--batch":
			if i+1 >= len(args) {
				return o, fmt.Errorf("--batch needs a positive count")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return o, fmt.Errorf("--batch needs a positive count, got %q", args[i])
			}
			o.batch = n
		case "--max-lag":
			if i+1 >= len(args) {
				return o, fmt.Errorf("--max-lag needs a duration (e.g. 30s)")
			}
			i++
			d, err := time.ParseDuration(args[i])
			if err != nil || d < 0 {
				return o, fmt.Errorf("--max-lag needs a non-negative duration, got %q", args[i])
			}
			o.maxLag = d
		default:
			if o.path != "" {
				return o, fmt.Errorf("too many arguments")
			}
			o.path = a
		}
	}
	if o.path == "" {
		return o, fmt.Errorf("missing file")
	}
	return o, nil
}

// Preview and apply share file validation so both operate on the same SQL.
func (r *REPL) runMigrationFile(wrap bool, o migrateOpts) error {
	data, err := os.ReadFile(o.path)
	if err != nil {
		return err
	}
	fileSum := fmt.Sprintf("%x", sha256.Sum256(data))
	if o.expected != "" && o.expected != fileSum {
		return fmt.Errorf("SQL file changed since preview; review the new file before applying")
	}
	content := string(data)
	plan := migration.Classify(content)
	if len(plan.Statements) == 0 {
		return fmt.Errorf("migration SQL is empty")
	}

	if o.check {
		r.printMigrationLint(content)
		return nil
	}

	name := filepath.Base(o.path)
	key := r.service + "/" + r.storage
	if r.applied != nil {
		unlock, err := r.applied.Lock(key, name)
		if err != nil {
			return err
		}
		defer unlock()
		if err = r.applied.CheckTargets(key, name, r.targets); err != nil {
			if o.resume || !o.force {
				return err
			}
			r.output().Printf("WARNING: explicit reapply: %v\n", err)
		}
	}
	if r.applied != nil {
		if err := r.applied.CheckRevision(key, name, migration.Checksum(content), o.resume, o.force); err != nil {
			return err
		}
	}
	r.warnChecksumDrift(name, content)
	if o.dryRun {
		if plan.NonTransactional && r.prod && r.cfg.MigrationTimeout <= 0 {
			return fmt.Errorf("non-transactional migration on PROD has no time bound")
		}
		if err := r.previewMigration(content, wrap, plan); err != nil {
			return err
		}
		if sink, ok := r.output().Destination().(interface{ FilePreview(string) }); ok {
			sink.FilePreview(fileSum)
		}
		if o.staged() {
			r.previewRollout(o)
		}
		r.printMigrationLint(content)
		r.output().Println(ui.Dim.Render("— dry-run (default). Re-run with --allowed --expect " + fileSum + " to apply this version. —"))
		return nil
	}
	if plan.Mixed {
		return fmt.Errorf("mixed file: split CONCURRENTLY/VACUUM statements into a separate file (they cannot share a transaction)")
	}
	if !r.writeMode {
		return fmt.Errorf("migrations require write mode (\\write on)")
	}
	// Explicit transaction control would let the script escape the wrapper.
	if wrap && migration.HasTxControl(content) {
		r.refuseTxControl()
		return errWriteRefused
	}
	// Session-level changes can outlive the migration on a pooled connection.
	if wrap {
		if reason := migration.SessionStateViolation(content); reason != "" {
			r.refuseSessionState(reason)
			return errWriteRefused
		}
	}

	if o.staged() {
		return r.runStagedRollout(wrap, content, name, plan, o)
	}

	if plan.NonTransactional {
		r.output().Printf("%d non-transactional statement(s) from %s → %d shard(s) [%s] (separate execs, no wrapper)\n",
			len(plan.Statements), o.path, len(r.targets), r.targetLabel)
	} else if wrap {
		r.output().Printf("migration %s → %d shard(s) [%s] as one exec, role=%s statement_timeout=%s\n",
			o.path, len(r.targets), r.targetLabel, displayRole(r.role()), display(r.stmtTimeout))
	} else {
		r.output().Printf("migration %s → %d shard(s) [%s] as one exec (pass-through)\n",
			o.path, len(r.targets), r.targetLabel)
	}
	results, err := r.execMigrationStage(name, content, wrap, nil)
	if err != nil {
		// A refusal is not an empty success.
		// Propagate it even though the reason was already printed.
		return err
	}
	if err := r.recordApplied(name, results); err != nil {
		return err
	}
	if plan.NonTransactional {
		r.warnPartialNonTransactional(results)
	} else {
		r.warnPartialApply(results)
	}
	if anyExecError(results) {
		return fmt.Errorf("migration failed on one or more shards")
	}
	return nil
}

func (r *REPL) warnPartialApply(results []db.ExecResult) {
	var ok, failed []string
	for _, res := range results {
		if res.Err != nil {
			failed = append(failed, res.Shard.Label)
		} else {
			ok = append(ok, res.Shard.Label)
		}
	}
	if len(ok) == 0 || len(failed) == 0 {
		return
	}
	r.output().Println(ui.Danger.Render(fmt.Sprintf("⚠ partial apply: %d shard(s) committed the migration, %d did NOT (%s)", len(ok), len(failed), strings.Join(failed, ", "))))
	r.output().Println("  the cluster is now on MIXED versions — finish with \\migrate --allowed --resume once the failure is understood.")
}

// Autocommit leaves earlier statements applied on a failed shard. A retry replays the whole
// file, not just the failed statement.
func (r *REPL) warnPartialNonTransactional(results []db.ExecResult) {
	var failed []string
	for _, res := range results {
		if res.Err != nil {
			failed = append(failed, res.Shard.Label)
		}
	}
	if len(failed) == 0 {
		return
	}
	r.output().Println(ui.Danger.Render("⚠ non-transactional migration is NOT atomic — it failed mid-script on: " + strings.Join(failed, ", ")))
	r.output().Println("  statements that ran before the failure are already applied there; a re-run replays the whole file.")
	r.output().Println("  make statements idempotent (CREATE INDEX IF NOT EXISTS, DROP ... IF EXISTS) or clean up the partial state before retrying.")
}

func (r *REPL) warnChecksumDrift(name, content string) {
	if r.checksumMismatch(name, content) {
		r.output().Println(ui.Danger.Render("⚠ migration " + name + " was previously applied here with DIFFERENT content (checksum mismatch)"))
		r.output().Println("  the file under this name has changed since it was last applied — re-applying may double-apply or conflict.")
		r.output().Println("  use a new migration name for the change, or pass --force to override.")
	}
}

func (r *REPL) execMigrationStage(name, content string, wrap bool, reset []string) ([]db.ExecResult, error) {
	return r.execPreparedWrite(content, wrap, func() error {
		if r.applied == nil {
			return fmt.Errorf("migration ledger unavailable")
		}
		return r.applied.StartStage(r.service+"/"+r.storage, name, migration.Checksum(content), reset, r.targets)
	})
}

func (r *REPL) recordApplied(name string, results []db.ExecResult) error {
	var unknown []string
	success := map[string]string{}
	for _, res := range results {
		if res.Err == nil {
			success[res.Shard.Label] = r.now()
		} else if errors.Is(res.Err, db.ErrUnconfirmed) {
			unknown = append(unknown, res.Shard.Label)
		}
	}
	if err := r.applied.FinishStage(r.service+"/"+r.storage, name, success, unknown...); err != nil {
		return fmt.Errorf("migration executed but ledger could not be saved; verify before retrying: %w", err)
	}
	err := r.applied.CheckTargets(r.service+"/"+r.storage, name, r.targets)
	if err != nil {
		for _, res := range results {
			if errors.Is(res.Err, db.ErrUnconfirmed) {
				err = fmt.Errorf("%w; %s: %w", err, res.Shard.Label, res.Err)
			}
		}
	}
	return err
}

func (r *REPL) previewMigration(content string, wrap bool, plan migration.Plan) error {
	if op := migration.ForbiddenOperation(content); op != "" {
		r.output().Printf("-- REFUSED: %s is unconditionally forbidden in terox --\n", op)
		return errWriteRefused
	}
	if plan.Mixed {
		r.output().Println("-- MIXED FILE: would be REJECTED --")
		r.output().Println("-- split CONCURRENTLY/VACUUM statements into a separate file --")
		return errWriteRefused
	}
	if wrap && migration.HasTxControl(content) {
		r.output().Println("-- REFUSED: carries its own BEGIN/COMMIT/ROLLBACK or SET ROLE --")
		r.output().Println("-- would bypass the protective wrapper; remove tx-control, or use \\i to run verbatim --")
		return errWriteRefused
	}
	// Apply the same session checks as execution so preview never approves a rejected script.
	if wrap {
		if reason := migration.SessionStateViolation(content); reason != "" {
			r.output().Println("-- REFUSED: " + strings.TrimPrefix(reason, "refused: ") + " --")
			return errWriteRefused
		}
	}
	if plan.NonTransactional {
		r.output().Println("-- non-transactional: each statement runs as its own exec --")
		for i, s := range plan.Statements {
			r.output().Printf("-- [%d/%d] --\n%s;\n", i+1, len(plan.Statements), s)
		}
		return nil
	}
	payload := content
	if wrap {
		built, err := migration.BuildTransactional(content, r.role(), r.stmtTimeout, r.cfg.LockTimeout)
		if err != nil {
			r.output().Printf("-- REFUSED: %v --\n", err)
			return err
		}
		payload = built
	}
	r.output().Println("-- exact exec terox sends to each shard --")
	r.output().Print(payload)
	if !strings.HasSuffix(payload, "\n") {
		r.output().Println()
	}
	return nil
}

func (r *REPL) setTimeout(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: \\timeout [duration|off]")
	}
	var choice string
	if len(args) == 0 {
		opts := []string{"500ms", "1s", "5s", "30s", "60s", "5min", "off", "custom"}
		c, aborted, err := r.huhSelect("statement_timeout", opts)
		if err != nil {
			return err
		}
		if aborted {
			return nil
		}
		if c == "custom" {
			c, err = r.requiredAnswer("statement_timeout (e.g. 500ms, 2min): ")
			if err != nil {
				return err
			}
		}
		choice = c
	} else {
		choice = strings.TrimSpace(args[0])
	}
	if choice == "off" {
		choice = ""
	}
	v := normalizeTimeout(choice)
	// Validate before storing a value that PostgreSQL would reject at execution time.
	if msg, _ := config.ValidatePGDuration("statement_timeout", v); msg != "" {
		return fmt.Errorf("invalid statement_timeout %q — use e.g. 500ms, 2s, 5min, or off", choice)
	}
	r.stmtTimeout = v
	r.output().Printf("statement_timeout = %s\n", display(r.stmtTimeout))
	return nil
}

var bareIntRe = regexp.MustCompile(`^[0-9]+$`)

// PostgreSQL interprets unitless statement timeouts as milliseconds.
func normalizeTimeout(v string) string {
	if bareIntRe.MatchString(v) {
		return v + "ms"
	}
	return v
}

func display(s string) string {
	if s == "" {
		return "off"
	}
	return s
}

func displayRole(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func contextWithOptionalTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d > 0 {
		return context.WithTimeout(ctx, d)
	}
	return ctx, func() {}
}

func (r *REPL) editInEditor(seed string) (string, error) {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	parts := strings.Fields(editor)
	if len(parts) == 0 {
		parts = []string{"vi"}
	}
	f, err := os.CreateTemp("", "terox-*.sql")
	if err != nil {
		return "", err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if seed != "" {
		if _, err := f.WriteString(seed); err != nil {
			_ = f.Close()
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	cmd := exec.Command(parts[0], append(parts[1:], name)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	data, err := os.ReadFile(name)
	return string(data), err
}

func (r *REPL) printList() {
	for _, svc := range r.cfg.ServiceNames() {
		r.output().Printf("%s\n", svc)
		for _, sto := range r.cfg.StorageNames(svc) {
			st := r.cfg.Services[svc].Storages[sto]
			if st == nil {
				r.output().Printf("   %-16s (empty)\n", sto)
				continue
			}
			count := st.Count
			if count <= 0 {
				count = 1
			}
			marker := " "
			if svc == r.service && sto == r.storage {
				marker = "*"
			}
			r.output().Printf(" %s %-16s %d shard(s)  %s:%d\n", marker, sto, count, st.HostTemplate, st.Port)
		}
	}
}

func (r *REPL) printShards() {
	active := map[int]bool{}
	for _, t := range r.targets {
		active[t.Position] = true
	}
	for _, s := range r.shards {
		marker := " "
		if active[s.Position] {
			marker = "*"
		}
		r.output().Printf(" %s %-8s %s:%d/%s\n", marker, s.Label, s.Host, s.Port, s.DB)
	}
	r.output().Printf("(targeting %d/%d shards: %s)\n", len(r.targets), len(r.shards), r.targetLabel)
}

func tokenizeArgs(s string) ([]string, error) {
	var tokens []string
	for rest := strings.TrimSpace(s); rest != ""; {
		token, tail, err := cutCommandArg(rest)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
		rest = tail
	}
	return tokens, nil
}

// Parse only the leading argument: the rest of \save is verbatim SQL, not
// shell arguments. Caller passes the string starting at a non-space.
func cutCommandArg(s string) (string, string, error) {
	var cur strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '\'', '"':
			i++
			for i < len(s) && s[i] != c {
				if c == '"' && s[i] == '\\' && i+1 < len(s) {
					i++
				}
				cur.WriteByte(s[i])
				i++
			}
			if i == len(s) {
				return "", "", fmt.Errorf("unterminated %c quote in command argument", c)
			}
			i++
		default:
			r, n := utf8.DecodeRuneInString(s[i:])
			if unicode.IsSpace(r) {
				return cur.String(), strings.TrimLeftFunc(s[i:], unicode.IsSpace), nil
			}
			cur.WriteString(s[i : i+n])
			i += n
		}
	}
	return cur.String(), "", nil
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func parseOnOff(args []string, cur bool) (bool, error) {
	if len(args) == 0 {
		return !cur, nil
	}
	if len(args) > 1 {
		return cur, fmt.Errorf("expected a single on|off argument, got %d", len(args))
	}
	switch strings.ToLower(args[0]) {
	case "on", "true", "yes", "1":
		return true, nil
	case "off", "false", "no", "0":
		return false, nil
	}
	return cur, fmt.Errorf("expected on or off, got %q", args[0])
}

func parseMaxRows(s string) (int, error) {
	switch strings.ToLower(s) {
	case "unlimited", "all", "0":
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("\\maxrows: expected a non-negative integer or 'unlimited', got %q", s)
	}
	return n, nil
}

func maxRowsLabel(n int) string {
	if n <= 0 {
		return "unlimited"
	}
	return strconv.Itoa(n)
}

const listTablesSQL = `SELECT schemaname AS schema, relname AS table, n_live_tup AS est_rows
FROM pg_stat_user_tables ORDER BY schemaname, relname`

const listSchemasSQL = `SELECT nspname AS schema
FROM pg_namespace
WHERE nspname NOT LIKE 'pg\_%' AND nspname <> 'information_schema'
ORDER BY nspname`

const listIndexesSQL = `SELECT schemaname AS schema, tablename AS table, indexname AS index,
       pg_size_pretty(pg_relation_size((quote_ident(schemaname) || '.' || quote_ident(indexname))::regclass)) AS size
FROM pg_indexes
WHERE schemaname NOT IN ('pg_catalog', 'information_schema')
ORDER BY schemaname, tablename, indexname`

// Let to_regclass resolve search_path so columns from identically named tables in different
// schemas are never combined.
const describeTableSQL = `SELECT a.attname AS "column",
    format_type(a.atttypid, a.atttypmod) AS "type",
    CASE WHEN a.attnotnull THEN 'no' ELSE 'yes' END AS "nullable",
    pg_get_expr(d.adbin, d.adrelid) AS "default"
FROM pg_attribute a
LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
WHERE a.attrelid = to_regclass(%s) AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum`
