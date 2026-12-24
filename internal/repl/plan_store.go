package repl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"terox/internal/explain"
	"terox/internal/filelock"
)

// CLI and Desktop share the same three files. Never hold this lock while
// talking to PostgreSQL or waiting for the user.
func lockPlans() (string, func(), error) {
	dir, err := plansDir()
	if err != nil {
		return "", nil, err
	}
	unlock, err := filelock.Acquire(filepath.Join(dir, ".plans.lock"), true)
	return dir, unlock, err
}

func saveBaseline(name, sql, plan string, env planEnvelope, overwrite bool) error {
	return saveBaselineWithRename(name, sql, plan, env, overwrite, os.Rename)
}

func saveBaselineWithRename(name, sql, plan string, env planEnvelope, overwrite bool, rename func(string, string) error) error {
	if err := validBaselineName(name); err != nil {
		return err
	}
	sql = strings.TrimSpace(sql)
	if err := singleStatement(sql); err != nil {
		return err
	}
	root, err := explain.Parse(plan)
	if err != nil {
		return err
	}
	env.Analyze = root.Plan.ActualTotalTime != nil
	meta, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	dir, unlock, err := lockPlans()
	if err != nil {
		return err
	}
	defer unlock()
	stage, err := os.MkdirTemp(dir, ".save-")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()

	// Publish the JSON (the directory listing marker) last. Keep backups for
	// rollback if one of the renames fails after the preflight.
	type part struct {
		ext    string
		data   []byte
		exists bool
	}
	parts := []part{{ext: ".sql", data: []byte(sql)}, {ext: ".env", data: meta}, {ext: ".json", data: []byte(plan)}}
	path := filepath.Join(dir, name)
	for i, p := range parts {
		info, err := os.Lstat(path + p.ext)
		switch {
		case err == nil:
			if !overwrite {
				return fmt.Errorf("baseline %q already exists", name)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("not a regular file: %s", path+p.ext)
			}
			parts[i].exists = true
		case !os.IsNotExist(err):
			return err
		}
		if err := os.WriteFile(filepath.Join(stage, "new"+p.ext), p.data, 0600); err != nil {
			return err
		}
	}
	var undo []func() error
	rollback := func(cause error) error {
		for i := len(undo) - 1; i >= 0; i-- {
			if e := undo[i](); e != nil {
				cleanup = false
				cause = errors.Join(cause, fmt.Errorf("rollback failed; retained %s: %w", stage, e))
			}
		}
		return cause
	}
	for _, p := range parts {
		dst := path + p.ext
		if p.exists {
			old := filepath.Join(stage, "old"+p.ext)
			if err := rename(dst, old); err != nil {
				return rollback(err)
			}
			undo = append(undo, func() error { return rename(old, dst) })
		}
		if err := rename(filepath.Join(stage, "new"+p.ext), dst); err != nil {
			return rollback(err)
		}
		undo = append(undo, func() error { return os.Remove(dst) })
	}
	return nil
}

type savedPlan struct {
	root  *explain.Root
	query string
	env   planEnvelope
}

func loadBaseline(name string) (savedPlan, error) {
	if err := validBaselineName(name); err != nil {
		return savedPlan{}, err
	}
	dir, unlock, err := lockPlans()
	if err != nil {
		return savedPlan{}, err
	}
	defer unlock()
	return readBaselineLocked(dir, name)
}

// readBaselineLocked reads the same snapshot for listing and comparing.
func readBaselineLocked(dir, name string) (savedPlan, error) {
	path := filepath.Join(dir, name)
	data, err := os.ReadFile(path + ".json")
	if err != nil {
		return savedPlan{}, fmt.Errorf("cannot read baseline %q: %w", name, err)
	}
	root, err := explain.Parse(string(data))
	if err != nil {
		return savedPlan{}, fmt.Errorf("baseline plan: %w", err)
	}
	sql, err := os.ReadFile(path + ".sql")
	if err != nil {
		return savedPlan{}, fmt.Errorf("baseline %q has no saved query: %w", name, err)
	}
	query := strings.TrimSpace(string(sql))
	if err := singleStatement(query); err != nil {
		return savedPlan{}, err
	}
	env := readBaselineEnvelope(dir, name)
	env.Analyze = root.Plan.ActualTotalTime != nil
	return savedPlan{root, query, env}, nil
}

func readBaselineEnvelope(dir, name string) planEnvelope {
	var env planEnvelope
	if data, err := os.ReadFile(filepath.Join(dir, name+".env")); err == nil {
		if json.Unmarshal(data, &env) != nil {
			return planEnvelope{}
		}
	}
	return env
}
