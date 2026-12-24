package repl

import (
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"terox/internal/cluster"
	"terox/internal/complete"
)

var metaCommands = []string{
	"\\q", "\\quit",
	"\\use", "\\c", "\\connect", "\\shard", "\\s", "\\shards", "\\sets", "\\l", "\\list", "\\add",
	"\\write", "\\timeout", "\\maxrows", "\\timing", "\\x", "\\impact", "\\suggest",
	"\\e", "\\edit", "\\migrate", "\\m", "\\i", "\\include", "\\dt", "\\dn", "\\di", "\\d", "\\watch", "\\g", "\\gx", "\\grep",
	"\\count", "\\locate", "\\find", "\\diff", "\\ping", "\\explain", "\\doctor", "\\heal", "\\compare",
	"\\export", "\\save", "\\run", "\\queries", "\\unsave", "\\completion",
	"\\activity", "\\blockers", "\\locks", "\\longtx",
	"\\statements", "\\workload", "\\cancel", "\\terminate", "\\copy", "\\advise", "\\lint", "\\sizes",
	"\\editor", "\\layout", "\\h", "\\history", "\\help", "\\?",
}

type completer struct{ r *REPL }

func newCompleter(r *REPL) *completer { return &completer{r: r} }

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func currentWord(head string) string {
	i := len(head)
	for i > 0 && (isWordByte(head[i-1]) || head[i-1] == '.') {
		i--
	}
	if i > 0 && head[i-1] == '\\' && (i == 1 || head[i-2] == ' ' || head[i-2] == '\t') {
		i--
	}
	return head[i:]
}

func (c *completer) suggestions(line string, pos int) (subs []string, replaceRunes int) {
	if pos < 0 {
		return nil, 0
	}
	if pos > len(line) {
		pos = len(line)
	}
	head := line[:pos]
	if trimmed := strings.TrimLeft(head, " \t"); strings.HasPrefix(trimmed, "\\") {
		// Complete SQL arguments with the SQL engine rather than the command dictionary.
		if sqlText, ok := c.metaSQLTail(head); ok {
			return c.sqlSuffixes(sqlText, len(sqlText))
		}
		word := currentWord(head)
		// Keep hyphens in command flags, but treat them as operators in SQL.
		if arg := lastArg(head); strings.HasPrefix(arg, "--") {
			word = arg
		}
		var sources [][]string
		if !strings.ContainsAny(trimmed, " \t") {
			if strings.EqualFold(word, "\\q") {
				// The quit shortcut must not also suggest queries.
				sources = [][]string{{"\\q", "\\quit"}}
			} else {
				sources = [][]string{metaCommands}
			}
		} else {
			sources = c.metaArgs(head)
		}
		return suffixes(word, sources), len([]rune(word))
	}

	return c.sqlSuffixes(line, pos)
}

// Case conversion can change the byte length (e.g. K and k). Advance in
// the original candidate, not by the number of bytes in the typed prefix.
func cutCompletionPrefix(candidate, prefix string) (string, bool) {
	if rest, ok := strings.CutPrefix(candidate, prefix); ok {
		return rest, true
	}
	for _, typed := range prefix {
		r, n := utf8.DecodeRuneInString(candidate)
		if n == 0 || unicode.ToLower(typed) != unicode.ToLower(r) {
			return "", false
		}
		candidate = candidate[n:]
	}
	return candidate, true
}

// Apply the same suffix rules to the menu, Tab and inline hints. Let each caller decide
// how to handle an exact match.
func filterCandidates(cands []complete.Candidate, prefix string, fn func(cand complete.Candidate, suf string) bool) {
	seen := map[string]bool{}
	for _, cand := range cands {
		suf, ok := cutCompletionPrefix(cand.Insert, prefix)
		if !ok {
			continue
		}
		if suf != "" {
			if seen[suf] {
				continue
			}
			seen[suf] = true
		}
		if !fn(cand, suf) {
			return
		}
	}
}

func (c *completer) sqlSuffixes(line string, pos int) (subs []string, replaceRunes int) {
	if pos > len(line) {
		pos = len(line)
	}
	res := c.sqlResult(line, pos, true) // An explicit Tab can wait for missing columns.
	if res.ReplaceStart > pos {
		return nil, 0
	}
	prefix := line[res.ReplaceStart:pos]
	filterCandidates(res.Candidates, prefix, func(_ complete.Candidate, suf string) bool {
		if suf != "" {
			subs = append(subs, suf)
		}
		return true
	})
	return subs, len([]rune(prefix))
}

func (c *completer) metaSQLTail(head string) (string, bool) {
	trimmed := strings.TrimLeft(head, " \t")
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", false
	}
	cmd := strings.ToLower(fields[0])
	word := currentWord(head)
	args := fields[1:]
	if word != "" && len(args) > 0 {
		args = args[:len(args)-1]
	}
	argIdx := len(args)

	switch cmd {
	case "\\watch":
		skip := 1
		if len(fields) >= 2 && looksLikeInterval(fields[1]) {
			skip = 2
		}
		if argIdx < skip-1 {
			return "", false
		}
		return rawTail(head, skip), true
	case "\\save":
		if argIdx < 1 {
			return "", false
		}
		_, tail, err := cutCommandArg(rawTail(head, 1))
		return tail, err == nil
	case "\\explain":
		if argIdx >= 1 {
			switch strings.ToLower(args[0]) {
			case "-f", "--file", "diff", "save", "compare":
				return "", false
			}
		}
		// Skip leading EXPLAIN options before passing the SQL tail to completion.
		skip := 1
		for i := 0; i < len(args); {
			switch strings.ToLower(args[i]) {
			case "analyze", "analyse", "--first", "-1", "--all", "--outliers", "--memory", "--serialize", "--generic-plan":
				skip++
				i++
			case "--shard", "-s", "--sample":
				skip += 2
				i += 2
			default:
				i = len(args)
			}
		}
		return rawTail(head, skip), true
	case "\\count", "\\locate", "\\find":
		if argIdx < 1 {
			return "", false
		}
		table := args[0]
		if _, err := splitQualified(table); err != nil {
			return "", false
		}
		pred := stripLeadingWhere(strings.TrimSpace(rawTail(head, 2)))
		return "select * from " + table + " where " + pred, true
	}
	return "", false
}

// Tab can wait for metadata. While typing, show cached
// columns and fetch missing ones in the background.
func (c *completer) sqlResult(line string, pos int, sync bool) complete.Result {
	r := c.r
	if pos > len(line) {
		pos = len(line)
	}
	cat := r.completeCatalog()
	if cat == nil {
		return complete.Result{ReplaceStart: pos}
	}
	targets := append([]cluster.Shard(nil), r.targets...)
	conc := r.cfg.ProbeConcurrency(len(targets))

	r.catalogMu.Lock()
	refs := complete.NeededColumnsAt(line, pos, cat)
	var missing []complete.RelRef
	for _, ref := range refs {
		if !cat.ColumnsLoaded(ref.Schema, ref.Name) {
			missing = append(missing, ref)
		}
	}
	r.catalogMu.Unlock()

	for _, ref := range missing {
		if sync {
			r.loadColumns(cat, targets, conc, ref)
		} else {
			r.loadColumnsAsync(cat, targets, conc, ref)
		}
	}

	r.catalogMu.Lock()
	cat.IncludeSystem = r.showSystemCatalog
	res := complete.CompleteAt(line, pos, cat)
	r.catalogMu.Unlock()
	return res
}

func autoTrigger(head string) bool {
	if head == "" {
		return false
	}
	last := head[len(head)-1]
	if strings.HasPrefix(strings.TrimLeft(head, " \t"), "\\") {
		return last != ' ' && last != '\t'
	}
	return last == '.' || last == '_' || last == '$' ||
		(last >= 'a' && last <= 'z') || (last >= 'A' && last <= 'Z') ||
		(last >= '0' && last <= '9')
}

func (c *completer) ghostHint(head string) (ghost, annotation string) {
	if !autoTrigger(head) {
		return "", ""
	}
	trimmed := strings.TrimLeft(head, " \t")
	if strings.HasPrefix(trimmed, "\\") {
		subs, _ := c.suggestions(head, len(head))
		return ghostOf(subs), ""
	}
	res := c.sqlResult(head, len(head), false) // Never block a keystroke on a catalog query.
	prefix := head[res.ReplaceStart:]
	var subs []string
	var best complete.Candidate
	have, exact := false, false
	filterCandidates(res.Candidates, prefix, func(cand complete.Candidate, suf string) bool {
		if suf == "" {
			// Suppress inline suggestions after an exact match.
			// Longer names remain available in the menu.
			exact = true
			return false
		}
		if !have {
			best, have = cand, true
		}
		subs = append(subs, suf)
		return true
	})
	if exact || !have {
		return "", ""
	}
	return ghostOf(subs), annotate(best, len(subs))
}

func ghostOf(subs []string) string {
	switch len(subs) {
	case 0:
		return ""
	case 1:
		return subs[0]
	default:
		// Prefer the common prefix so accepting a hint does not choose between ambiguous names.
		if lcp := longestCommonPrefix(subs); lcp != "" {
			return lcp
		}
		return subs[0]
	}
}

func annotate(cand complete.Candidate, n int) string {
	var parts []string
	if cand.Detail != "" {
		switch cand.Kind {
		case complete.KColumn:
			parts = append(parts, ":"+cand.Detail)
		default:
			parts = append(parts, cand.Detail)
		}
	}
	if cand.Coverage != "" {
		parts = append(parts, cand.Coverage)
	}
	s := strings.Join(parts, " ")
	if s != "" {
		s = "  " + s
	}
	if n > 1 {
		s += fmt.Sprintf("  +%d", n-1)
	}
	return s
}

func (c *completer) metaArgs(head string) [][]string {
	fields := strings.Fields(head)
	if len(fields) == 0 {
		return nil
	}
	cmd := strings.ToLower(fields[0])
	word := currentWord(head)
	args := fields[1:]
	if word != "" && len(args) > 0 {
		args = args[:len(args)-1]
	}
	argIdx := len(args)

	switch cmd {
	case "\\use":
		return [][]string{c.r.cfg.ServiceNames()}
	case "\\c":
		if argIdx == 0 {
			return [][]string{c.r.cfg.StorageNames(c.r.service)}
		}
		return [][]string{shardSelectorTokens(c.r.shards)}
	case "\\shard", "\\s", "\\g", "\\gx":
		return [][]string{shardSelectorTokens(c.r.shards)}
	case "\\run", "\\unsave":
		if c.r.queries != nil {
			names := c.r.queries.Names()
			for i, name := range names {
				if strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.ContainsAny(name, `"'`) {
					names[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
				}
			}
			return [][]string{names}
		}
	case "\\write", "\\impact", "\\suggest", "\\timing":
		return [][]string{{"on", "off"}}
	case "\\count", "\\locate", "\\find":
		if argIdx == 0 {
			if pk := c.pkeyArgCandidates(word); pk != nil {
				return [][]string{pk}
			}
			return [][]string{complete.RelationArgCandidates(c.r.completeCatalog())}
		}
	case "\\diff", "\\d":
		if argIdx == 0 {
			return [][]string{complete.RelationArgCandidates(c.r.completeCatalog())}
		}
	case "\\completion":
		return [][]string{{"status", "reload", "system"}}
	case "\\doctor":
		return [][]string{{"--all"}}
	case "\\heal":
		return [][]string{{"--apply"}}
	case "\\help", "\\?":
		names := make([]string, len(helpEntries))
		for i, e := range helpEntries {
			names[i] = e.names[0]
		}
		return [][]string{names}
	case "\\timeout":
		return [][]string{{"500ms", "1s", "5s", "30s", "60s", "5min", "off"}}
	case "\\compare":
		if rawArg := lastArg(head); !strings.Contains(rawArg, "/") {
			return [][]string{c.r.compareTargets()}
		}
	case "\\migrate", "\\m", "\\i":
		return [][]string{pathCandidates(lastArg(head))}
	case "\\export":
		if argIdx == 0 {
			return [][]string{{"csv", "json"}}
		}
		return [][]string{pathCandidates(lastArg(head))}
	case "\\explain":
		// Only the file form of EXPLAIN expects a path.
		if len(args) > 0 && args[len(args)-1] == "-f" {
			return [][]string{pathCandidates(lastArg(head))}
		}
	}
	return nil
}

func (c *completer) pkeyArgCandidates(word string) []string {
	lastDot := strings.LastIndex(word, ".")
	if lastDot < 0 || word[:lastDot] == "" {
		return nil
	}
	parts, err := splitQualified(word[:lastDot])
	if err != nil {
		return nil
	}
	cat := c.r.completeCatalog()
	if cat == nil {
		return nil
	}
	var schema, table string
	switch len(parts) {
	case 1:
		// A schema prefix introduces tables;
		// only a relation prefix can introduce primary key columns.
		if cat.HasSchema(parts[0]) || !cat.HasRelation("", parts[0]) {
			return nil
		}
		table = parts[0]
	case 2:
		schema, table = parts[0], parts[1]
		if !cat.HasRelation(schema, table) {
			return nil
		}
	default:
		return nil
	}
	pk, _ := c.r.pkColumns(schema, table)
	prefix := word[:lastDot+1]
	out := make([]string, 0, len(pk)) // A non-nil result means this is a column slot.
	for _, col := range pk {
		out = append(out, prefix+complete.QuoteIdent(col, cat.Reserved))
	}
	return out
}

func lastArg(head string) string {
	if i := strings.LastIndexAny(head, " \t"); i >= 0 {
		return head[i+1:]
	}
	return head
}

func shardSelectorTokens(shards []cluster.Shard) []string {
	out := make([]string, 0, len(shards)+1)
	out = append(out, "all")
	for _, s := range shards {
		out = append(out, s.Label)
	}
	return out
}

func pathCandidates(rawArg string) []string {
	dir, base := ".", rawArg
	if i := strings.LastIndex(rawArg, "/"); i >= 0 {
		dir, base = rawArg[:i+1], rawArg[i+1:]
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, base) {
			continue
		}
		if e.IsDir() {
			name += "/"
		}
		out = append(out, name)
	}
	return out
}

func (r *REPL) compareTargets() []string {
	var out []string
	for _, svc := range r.cfg.ServiceNames() {
		for _, st := range r.cfg.StorageNames(svc) {
			out = append(out, svc+"/"+st)
		}
	}
	return out
}

func suffixes(word string, sources [][]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, src := range sources {
		for _, cand := range src {
			if seen[cand] {
				continue
			}
			if suffix, ok := cutCompletionPrefix(cand, word); ok {
				seen[cand] = true
				// Exact matches are complete, not prefixes to extend automatically.
				if suffix != "" {
					out = append(out, suffix)
				}
			}
		}
	}
	return out
}

// Do adapts SQL and command completion to readline.
func (c *completer) Do(line []rune, pos int) ([][]rune, int) {
	if pos < 0 {
		return nil, 0
	}
	// readline counts runes, but completion offsets index bytes.
	if pos > len(line) {
		pos = len(line)
	}
	bytePos := len(string(line[:pos]))
	subs, n := c.suggestions(string(line), bytePos)
	out := make([][]rune, 0, len(subs))
	for _, s := range subs {
		out = append(out, []rune(s))
	}
	return out, n
}

func longestCommonPrefix(ss []string) string {
	if len(ss) == 0 {
		return ""
	}
	p := []rune(ss[0])
	for _, s := range ss[1:] {
		sr := []rune(s)
		if len(sr) < len(p) {
			p = p[:len(sr)]
		}
		for i := range p {
			if p[i] != sr[i] {
				p = p[:i]
				break
			}
		}
		if len(p) == 0 {
			return ""
		}
	}
	return string(p)
}
