package repl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"terox/internal/db"
	"terox/internal/execution"
	"terox/internal/export"
	"terox/internal/migration"
	"terox/internal/sqlsplit"
)

var copyTableRe = regexp.MustCompile(`^[A-Za-z_][\w$]*(\.[A-Za-z_][\w$]*)?(\s*\(\s*[A-Za-z_][\w$]*(\s*,\s*[A-Za-z_][\w$]*)*\s*\))?$`)

func copyFormatOption(format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "csv":
		return "(FORMAT csv, HEADER true)", nil
	case "text", "tsv":
		return "(FORMAT text)", nil
	default:
		return "", fmt.Errorf("unknown copy format %q (want csv, text, or tsv)", format)
	}
}

// Only a top-level TO or FROM separates the source from the file name.
func findCopyDirection(s string) (int, string) {
	// Mask literals and comments so embedded keywords cannot end the source.
	m := sqlsplit.Mask(s)
	low := strings.ToLower(m)
	depth := 0
	for i := 0; i < len(m); i++ {
		switch m[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		}
		if depth != 0 {
			continue
		}
		for _, kw := range []string{"to", "from"} {
			n := len(kw)
			if i+n <= len(low) && low[i:i+n] == kw &&
				(i == 0 || isCopySep(m[i-1]) || m[i-1] == ')') &&
				(i+n == len(m) || isCopySep(m[i+n])) {
				return i, kw
			}
		}
	}
	return -1, ""
}

func isCopySep(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func validateCopySource(src string, allowQuery bool) error {
	src = strings.TrimSpace(src)
	if src == "" {
		return fmt.Errorf("empty COPY source")
	}
	if strings.HasPrefix(src, "(") {
		if !allowQuery {
			return fmt.Errorf("COPY FROM requires a table, not a query")
		}
		// Parentheses inside string literals must not affect the query boundary.
		m := sqlsplit.Mask(src)
		depth := 0
		for i := 0; i < len(m); i++ {
			switch m[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 && i != len(m)-1 {
					return fmt.Errorf("COPY source query must end at its closing ')' (no trailing text)")
				}
			}
		}
		if depth != 0 {
			return fmt.Errorf("COPY source query has unbalanced parentheses")
		}
		inner := strings.TrimSpace(src[1 : len(src)-1])
		if execution.IsWrite(inner) {
			return fmt.Errorf("COPY (query) TO is read-only; the query must not write")
		}
		return nil
	}
	if !copyTableRe.MatchString(src) {
		return fmt.Errorf("invalid COPY table source %q (use [schema.]table[(col,...)] or a (SELECT ...) query)", src)
	}
	return nil
}

// COPY TO may replace a file only after explicit approval.
func atomicWriteFile(file string, replace bool, run func(io.Writer) (int64, error)) (int64, error) {
	publish := export.CreateFileAtomically
	if replace {
		publish = export.WriteFileAtomically
	}
	var n int64
	err := publish(file, func(w io.Writer) error {
		var err error
		n, err = run(w)
		return err
	})
	return n, err
}

func parseCopyTail(toks []string) (file, format string, force bool, err error) {
	if len(toks) == 0 {
		return "", "", false, fmt.Errorf("\\copy: missing file path")
	}
	file = toks[0]
	for _, tok := range toks[1:] {
		if strings.EqualFold(tok, "force") {
			force = true
			continue
		}
		if format != "" {
			return "", "", false, fmt.Errorf("\\copy: unexpected token %q (want: <file> [csv|text|tsv] [force])", tok)
		}
		format = tok
	}
	return file, format, force, nil
}

func (r *REPL) doCopy(raw string) error {
	body := strings.TrimSpace(rawTail(raw, 1))
	idx, dir := findCopyDirection(body)
	if idx < 0 {
		return fmt.Errorf("usage: \\copy <table|(query)> to <file> [csv|text|tsv] [force]  |  \\copy <table> from <file> [csv|tsv]")
	}
	src := strings.TrimSpace(body[:idx])
	tailToks, err := tokenizeArgs(strings.TrimSpace(body[idx+len(dir):]))
	if err != nil {
		return err
	}
	file, format, force, err := parseCopyTail(tailToks)
	if err != nil {
		return err
	}
	// Reject force on import. It only permits file replacement and must not suggest that
	// malformed rows are skipped.
	if dir == "from" && force {
		return fmt.Errorf("force is only valid for COPY TO file overwrite")
	}
	opt, err := copyFormatOption(format)
	if err != nil {
		return err
	}
	if len(r.targets) != 1 {
		return fmt.Errorf("\\copy targets a single shard (COPY is per-backend) — narrow to one shard first; current selection has %d", len(r.targets))
	}
	target := r.targets[0]

	if dir == "to" {
		if err := validateCopySource(src, true); err != nil {
			return err
		}
		if !force {
			if _, statErr := os.Lstat(file); statErr == nil {
				if strings.TrimSpace(r.readLine(fmt.Sprintf("%s exists — overwrite? type 'yes' (or re-run with a trailing 'force'): ", file))) != "yes" {
					r.output().Println("cancelled")
					return nil
				}
				force = true
			} else if !os.IsNotExist(statErr) {
				return statErr
			}
		}
		n, err := atomicWriteFile(file, force, func(w io.Writer) (int64, error) {
			ctx, cancel := interruptible()
			defer cancel()
			cctx, c2 := contextWithOptionalTimeout(ctx, time.Duration(r.cfg.MigrationTimeout))
			defer c2()
			return r.mgr.CopyTo(cctx, target, w, fmt.Sprintf("COPY %s TO STDOUT WITH %s", src, opt))
		})
		if err != nil {
			return fmt.Errorf("copy to %s: %v (destination left unchanged)", file, err)
		}
		r.output().Printf("copied %d row(s) from %s to %s\n", n, target.LabelDB(), file)
		return nil
	}

	// Apply the same role and timeout guards as ordinary writes inside the COPY transaction.
	if err := validateCopySource(src, false); err != nil {
		return err
	}
	if !r.writeMode {
		return fmt.Errorf("\\copy from loads data — enable write mode first (\\write on)")
	}
	setup, err := migration.SessionGuards(r.role(), r.stmtTimeout, r.cfg.LockTimeout)
	if err != nil {
		return fmt.Errorf("\\copy from aborted: %v", err)
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	r.output().Printf("COPY FROM %s → %s table %s (%s)\n", file, target.LabelDB(), src, strings.TrimPrefix(strings.TrimSuffix(opt, ")"), "("))
	if len(setup) > 0 {
		r.output().Printf("  protected: %s\n", strings.Join(setup, "; "))
	} else {
		r.output().Println("  note: no migration role/timeout configured — loading under the connection role")
	}
	ctx, cancel := interruptible()
	defer cancel()
	cctx, c2 := contextWithOptionalTimeout(ctx, time.Duration(r.cfg.MigrationTimeout))
	defer c2()
	n, err := r.mgr.CopyFromTx(cctx, target, f, fmt.Sprintf("COPY %s FROM STDIN WITH %s", src, opt), setup)
	if err != nil {
		return copyFromError(file, err)
	}
	r.output().Printf("loaded %d row(s) into %s on %s\n", n, src, target.LabelDB())
	return nil
}

func copyFromError(file string, err error) error {
	if errors.Is(err, db.ErrUnconfirmed) {
		return fmt.Errorf("copy from %s: %w (COMMIT not confirmed; check the table before retrying)", file, err)
	}
	return fmt.Errorf("copy from %s: %w (transaction rolled back; no rows committed)", file, err)
}
