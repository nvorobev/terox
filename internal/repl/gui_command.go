package repl

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"terox/internal/complete"
	"terox/internal/config"
	"terox/internal/db"
)

// GUICommandSession keeps the stateful parts of CLI diagnostics (notably
// pg_stat_statements snapshot/diff) alive between button presses.
type GUICommandSession struct {
	mu     sync.Mutex
	r      *REPL
	target string
}

func NewGUICommandSession(cfg *config.Config, mgr *db.Manager) (*GUICommandSession, error) {
	r, err := newSession(cfg, false)
	if err != nil {
		return nil, err
	}
	r.mgr.Close()
	r.mgr = mgr.WithReadTimeout(cfg.StatementTimeout)
	// A read-only session must not inherit the configured write default.
	r.writeMode = false
	return &GUICommandSession{r: r}, nil
}

func (s *GUICommandSession) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.r = nil
	s.target = ""
}

func (s *GUICommandSession) Run(target, command string, out io.Writer) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.r == nil {
		return "", fmt.Errorf("command session is closed")
	}
	if err := validateGUIReadOnlyCommand(command); err != nil {
		return "", err
	}
	s.r.out = out
	if target == "" || target != s.target {
		if err := s.r.applyTarget(target); err != nil {
			return "", err
		}
		s.target = target
	}
	fields := strings.Fields(strings.TrimSpace(command))
	name := strings.TrimPrefix(fields[0], "\\")
	s.r.foundSelector = ""
	_, err := s.r.runMeta("\\" + name + strings.TrimPrefix(strings.TrimSpace(command), fields[0]))
	if name == "find" || name == "locate" {
		// A single hit retargets the REPL to that shard. Forget the cached target
		// so the next tool runs on what the GUI asks for, not on the hit.
		s.target = ""
	}
	return s.r.foundSelector, err
}

// Complete returns the terminal completer's answer for a command line: the
// suffixes to append at the cursor and how many runes before the cursor they
// complete. pos is a byte offset in line. cat is the catalog the GUI already
// has; a missing catalog is never loaded from here, so typing stays cheap.
func (s *GUICommandSession) Complete(target, line string, pos int, cat *complete.Catalog) ([]string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.r == nil {
		return nil, 0, fmt.Errorf("command session is closed")
	}
	s.r.out = io.Discard
	// Without a target only command names complete, as in the terminal
	// before \use.
	if target == "" {
		if pos < 0 {
			return nil, 0, nil
		}
		head := strings.TrimLeft(line[:min(pos, len(line))], " \t")
		if !strings.HasPrefix(head, "\\") || strings.ContainsAny(head, " \t\r\n") {
			return nil, 0, nil
		}
		subs, replace := newCompleter(s.r).suggestions(head, len(head))
		return subs, replace, nil
	}
	if target != s.target {
		if err := s.r.applyTarget(target); err != nil {
			return nil, 0, err
		}
		s.target = target
	}
	s.r.catalogMu.Lock()
	s.r.catalog = cat
	s.r.catalogAttempt = time.Now() // keeps kickCatalog from starting a load
	s.r.catalogMu.Unlock()
	subs, replace := newCompleter(s.r).suggestions(line, pos)
	return subs, replace, nil
}

func validateGUIReadOnlyCommand(command string) error {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return fmt.Errorf("empty tool command")
	}
	name := strings.TrimPrefix(fields[0], "\\")
	allowed := map[string]bool{
		"shards": true, "l": true, "list": true,
		"dt": true, "dn": true, "di": true, "d": true,
		"count": true, "locate": true, "find": true, "diff": true, "sizes": true,
		"ping": true, "doctor": true, "activity": true, "locks": true,
		"blockers": true, "longtx": true, "statements": true, "workload": true,
		"explain": true, "advise": true, "lint": true, "compare": true,
		"queries": true, "help": true, "?": true, "completion": true, "heal": true,
		"i": true, "include": true,
	}
	if !allowed[name] {
		return fmt.Errorf("tool %q is not available through the read-only command bridge", name)
	}
	if name == "explain" {
		// Only parse leading options. The SQL itself can contain the word analyze.
		if len(fields) > 1 {
			sub := strings.ToLower(fields[1])
			if sub == "save" || sub == "compare" || sub == "-f" || sub == "--file" || sub == "diff" {
				return fmt.Errorf("EXPLAIN %s is not available through the read-only command bridge", sub)
			}
		}
		opts, _, err := parseExplainArgs(fields[1:], rawTail(command, 1))
		if err != nil {
			return err
		}
		if opts.analyze {
			return fmt.Errorf("EXPLAIN ANALYZE must be run from the guarded plan flow")
		}
	}
	if name == "heal" {
		for _, tok := range fields[1:] {
			if strings.EqualFold(tok, "--apply") {
				return fmt.Errorf("heal --apply requires the guarded maintenance flow")
			}
		}
	}
	if name == "i" || name == "include" {
		// Use the command tokenizer so tabs and spaces have identical semantics.
		toks, err := tokenizeArgs(strings.TrimSpace(command))
		if err != nil {
			return err
		}
		for _, tok := range toks[1:] {
			if strings.EqualFold(tok, "--allowed") {
				return fmt.Errorf("include apply requires the guarded file flow")
			}
		}
	}
	return nil
}

// RunGUICommand exposes read-only Terox tools to graphical frontends while
// keeping their implementation in the REPL package. The whitelist is
// intentional: writes and interactive prompts use dedicated typed GUI flows.
func RunGUICommand(cfg *config.Config, mgr *db.Manager, target, command string, out io.Writer) (string, error) {
	if err := validateGUIReadOnlyCommand(command); err != nil {
		return "", err
	}
	fields := strings.Fields(strings.TrimSpace(command))
	name := strings.TrimPrefix(fields[0], "\\")

	r, err := newSession(cfg, false)
	if err != nil {
		return "", err
	}
	// New creates a manager for the terminal session. The GUI owns a persistent
	// manager, so discard the temporary one and borrow the GUI manager instead.
	r.mgr.Close()
	r.mgr = mgr.WithReadTimeout(cfg.StatementTimeout)
	r.out = out
	// Never carry write permission into the read-only bridge.
	r.writeMode = false

	if err := r.applyTarget(target); err != nil {
		return "", err
	}
	_, err = r.runMeta("\\" + name + strings.TrimPrefix(strings.TrimSpace(command), fields[0]))
	return r.foundSelector, err
}

// RunGUIGuardedCommand exposes the small set of CLI operations that have side
// effects or execute user SQL. The GUI must collect the exact confirmation
// phrase before calling this function; the command is still parsed and gated by
// the same REPL implementation as the terminal.
func RunGUIGuardedCommand(cfg *config.Config, mgr *db.Manager, target, command, confirmation string, writeMode bool, out io.Writer) (string, error) {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return "", fmt.Errorf("empty guarded command")
	}
	name := strings.TrimPrefix(strings.ToLower(fields[0]), "\\")
	want := ""
	switch name {
	case "cancel":
		// Cancelling a query is reversible enough to require no phrase.
	case "terminate":
		want = "yes"
	case "heal":
		if len(fields) != 2 || fields[1] != "--apply" {
			return "", fmt.Errorf("guarded heal only accepts \\heal --apply")
		}
		if time.Duration(cfg.MigrationTimeout) <= 0 {
			return "", fmt.Errorf("heal --apply needs a positive migration_timeout")
		}
		want = "drop"
	case "explain":
		if len(fields) < 3 || !strings.EqualFold(fields[1], "analyze") {
			return "", fmt.Errorf("guarded explain only accepts EXPLAIN ANALYZE")
		}
		want = "execute"
	case "copy":
		body := strings.TrimSpace(rawTail(command, 1))
		idx, direction := findCopyDirection(body)
		switch direction {
		case "from":
			want = "load"
		case "to":
			tail, err := tokenizeArgs(strings.TrimSpace(body[idx+len(direction):]))
			if err != nil {
				return "", err
			}
			_, _, force, err := parseCopyTail(tail)
			if err != nil {
				return "", err
			}
			if force {
				want = "overwrite"
			} else if strings.TrimSpace(confirmation) != "" {
				return "", fmt.Errorf("unexpected confirmation: COPY TO overwrite requires force and confirmation %q", "overwrite")
			}
		}
	case "i", "include":
		if len(fields) < 3 || fields[1] != "--allowed" {
			return "", fmt.Errorf("include execution requires \\i --allowed <file>")
		}
		if filepath.Clean(fields[len(fields)-1]) == "." {
			return "", fmt.Errorf("include file is missing")
		}
		want = "include"
	default:
		return "", fmt.Errorf("command %q has no guarded GUI flow", name)
	}
	if want != "" && strings.TrimSpace(confirmation) != want {
		return "", fmt.Errorf("confirmation mismatch: type %q", want)
	}
	if (name == "heal" || name == "i" || name == "include" || (name == "copy" && want == "load")) && !writeMode {
		return "", fmt.Errorf("enable write mode first")
	}

	r, err := newSession(cfg, false)
	if err != nil {
		return "", err
	}
	r.mgr.Close()
	r.mgr = mgr.WithReadTimeout(cfg.StatementTimeout)
	r.out = out
	r.writeMode = writeMode
	// Confirm only the current operation. An include confirmation must not authorize an
	// unprotected production write, a rollout stage or a file overwrite.
	r.promptOverride = func(prompt string) string {
		return guiPromptAnswer(name, prompt)
	}

	if err := r.applyTarget(target); err != nil {
		return "", err
	}
	normalized := "\\" + name + strings.TrimPrefix(strings.TrimSpace(command), fields[0])
	_, err = r.runMeta(normalized)
	return r.foundSelector, err
}

// Only translate the specific prompts already confirmed by the guarded flow.
// Never forward caller text to a different prompt (e.g. local file overwrite).
func guiPromptAnswer(name, prompt string) string {
	switch {
	case name == "terminate" && prompt == "type 'yes' to terminate this backend: ",
		name == "explain" && prompt == "proceed? [y/N] ":
		return "yes"
	case name == "heal" && prompt == "Type 'drop' to proceed: ":
		return "drop"
	default:
		return ""
	}
}

// RunGUIImpactPreview uses the exact CLI UPDATE/DELETE estimator while keeping
// execution and confirmations in the typed GUI write flow.
func RunGUIImpactPreview(cfg *config.Config, mgr *db.Manager, target, sqlText string, out io.Writer) error {
	r, err := newSession(cfg, false)
	if err != nil {
		return err
	}
	r.mgr.Close()
	r.mgr = mgr.WithReadTimeout(cfg.StatementTimeout)
	r.out = out
	r.impact = true

	if err := r.applyTarget(target); err != nil {
		return err
	}
	r.previewImpact(sqlText)
	return nil
}

// GUIQueryParams and GUIBindParams expose the CLI saved-query placeholder
// rules to graphical frontends without duplicating SQL masking/escaping logic.
func GUIQueryParams(sqlText string) []string { return queryParams(sqlText) }

func GUIBindParams(sqlText string, values map[string]string) string {
	encoded := make(map[string]string, len(values))
	for name, value := range values {
		encoded[name] = paramLiteral(strings.TrimSpace(value))
	}
	return applyParams(sqlText, encoded)
}
