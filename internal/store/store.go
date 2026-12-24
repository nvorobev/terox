// Package store persists named queries and local migration history.
package store

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"gopkg.in/yaml.v3"

	"terox/internal/cluster"
	"terox/internal/filelock"
	"terox/internal/strictyaml"
)

// Write next to the destination to keep the final rename atomic.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func dir() (string, error) {
	d := os.Getenv("XDG_CONFIG_HOME")
	if d == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		d = filepath.Join(home, ".config")
	}
	d = filepath.Join(d, "terox")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	return d, nil
}

// Queries maps saved names to SQL text.
type Queries struct {
	path string
	M    map[string]string `yaml:"queries"`
}

// LoadQueries opens a saved query file or returns an empty store if it does not exist.
func LoadQueries() (*Queries, error) {
	d, err := dir()
	if err != nil {
		return nil, err
	}
	q := &Queries{path: filepath.Join(d, "queries.yaml"), M: map[string]string{}}
	data, err := os.ReadFile(q.path)
	if err != nil {
		if os.IsNotExist(err) {
			return q, nil
		}
		return nil, err
	}
	if err := strictyaml.Decode(data, q); err != nil {
		return nil, err
	}
	if q.M == nil {
		q.M = map[string]string{}
	}
	return q, nil
}

// Update a single key against the current file instead of publishing a stale REPL snapshot.
func (q *Queries) update(name string, sql *string) error {
	unlock, err := filelock.Acquire(q.path+".lock", true)
	if err != nil {
		return err
	}
	defer unlock()
	fresh, err := LoadQueries()
	if err != nil {
		return err
	}
	if fresh.path != q.path {
		return fmt.Errorf("query store path changed")
	}
	old, existed := q.M[name]
	current, exists := fresh.M[name]
	if existed != exists || old != current {
		return fmt.Errorf("saved query %q changed on disk; reload before editing", name)
	}
	if sql == nil {
		delete(fresh.M, name)
	} else {
		fresh.M[name] = *sql
	}
	data, err := yaml.Marshal(fresh)
	if err != nil {
		return err
	}
	if err = writeFileAtomic(q.path, data, 0600); err == nil {
		// Loading another client's changes to merge the file is not a review
		// of those changes. Only advance the version of the edited entry.
		if sql == nil {
			delete(q.M, name)
		} else {
			q.M[name] = *sql
		}
	}
	return err
}

// Set persists a named query.
func (q *Queries) Set(name, sql string) error {
	return q.update(name, &sql)
}

// Get looks up SQL by its saved name.
func (q *Queries) Get(name string) (string, bool) {
	s, ok := q.M[name]
	return s, ok
}

// Delete removes a saved query from persistent storage.
func (q *Queries) Delete(name string) error {
	return q.update(name, nil)
}

// Names returns saved query names in sorted order.
func (q *Queries) Names() []string {
	out := make([]string, 0, len(q.M))
	for n := range q.M {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Applied stores the current revision, its successful shards and any
// unfinished stage in one atomic snapshot. Older two-file ledgers load once.
type Applied struct {
	path    string
	Version int `json:"version"`
	M       map[string]map[string]map[string]string
	C       map[string]map[string]string
	Pending map[string]map[string][]string
	// Active is persisted before dispatch. A crash leaves these shards uncertain.
	Active map[string]map[string][]string
	// Identity binds a label to a physical endpoint, without connection credentials.
	Identity map[string]map[string]map[string]string
	Revision map[string]map[string]uint64
	// Sums stores the last successful SQL revision per target, not per file.
	Sums map[string]map[string]map[string]string
}

func LoadApplied() (*Applied, error) {
	d, err := dir()
	if err != nil {
		return nil, err
	}
	a := &Applied{
		path: filepath.Join(d, "applied.json"), Version: 4, Sums: map[string]map[string]map[string]string{},
		Active:   map[string]map[string][]string{},
		Identity: map[string]map[string]map[string]string{},
		M:        map[string]map[string]map[string]string{},
		C:        map[string]map[string]string{},
		Pending:  map[string]map[string][]string{},
		Revision: map[string]map[string]uint64{},
	}
	data, err := os.ReadFile(a.path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		var header map[string]json.RawMessage
		if err = json.Unmarshal(data, &header); err != nil {
			return nil, err
		}
		if header == nil {
			return nil, fmt.Errorf("empty migration ledger")
		}
		if header["version"] != nil {
			a.Version = 0 // JSON null must not inherit the new-file version.
			if err = json.Unmarshal(data, a); err != nil {
				return nil, err
			}
			if a.Version == 2 {
				// Earlier ledgers have no proof of the physical target.
				a.Version = 3
				a.Identity = map[string]map[string]map[string]string{}
				a.Active = map[string]map[string][]string{}
			} else if (a.Version != 3 && a.Version != 4) || header["Active"] == nil || header["Identity"] == nil || a.Active == nil || a.Identity == nil {
				return nil, fmt.Errorf("invalid migration ledger")
			}
			if header["Pending"] == nil || header["Revision"] == nil ||
				header["M"] == nil || header["C"] == nil || a.M == nil || a.C == nil || a.Pending == nil || a.Revision == nil {
				return nil, fmt.Errorf("invalid migration ledger")
			}
			if a.Version == 3 {
				a.Sums = map[string]map[string]map[string]string{}
				// In v3 M contains successes for the current checksum only.
				for key, names := range a.M {
					for name, labels := range names {
						sums := a.targetSums(key, name)
						for label := range labels {
							sums[label] = a.C[key][name]
						}
					}
				}
				a.Version = 4
			} else if header["Sums"] == nil || a.Sums == nil {
				return nil, fmt.Errorf("invalid migration ledger: missing shard revisions")
			}
			return a, nil
		}
		if err = json.Unmarshal(data, &a.M); err != nil {
			return nil, err
		}
	}
	if data, err = os.ReadFile(filepath.Join(d, "checksums.json")); err == nil {
		if err = json.Unmarshal(data, &a.C); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if a.C == nil {
		return nil, fmt.Errorf("invalid migration checksums")
	}
	return a, nil
}

// Lock the migration across planning and execution, but serialize unrelated
// migrations only for the short read/modify/rename below.
func (a *Applied) Lock(key, name string) (func(), error) {
	if a.path == "" {
		return func() {}, nil
	}
	release, err := filelock.Acquire(fmt.Sprintf("%s.%x.lock", a.path, sha256.Sum256([]byte(key+"\x00"+name))), false)
	if err != nil {
		return nil, fmt.Errorf("cannot lock migration %s: %w", name, err)
	}
	fresh, err := LoadApplied()
	if err != nil {
		release()
		return nil, err
	}
	*a = *fresh
	return release, nil
}

func (a *Applied) change(key, name string, edit func(*Applied)) error {
	x := a
	if a.path != "" {
		release, err := filelock.Acquire(a.path+".lock", true)
		if err != nil {
			return err
		}
		defer release()
		x, err = LoadApplied()
		if err != nil {
			return err
		}
	}
	if x.M == nil {
		x.M = map[string]map[string]map[string]string{}
	}
	if x.C == nil {
		x.C = map[string]map[string]string{}
	}
	if x.Pending == nil {
		x.Pending = map[string]map[string][]string{}
	}
	if x.Active == nil {
		x.Active = map[string]map[string][]string{}
	}
	if x.Active[key] == nil {
		x.Active[key] = map[string][]string{}
	}
	if x.Identity == nil {
		x.Identity = map[string]map[string]map[string]string{}
	}
	if x.Identity[key] == nil {
		x.Identity[key] = map[string]map[string]string{}
	}
	if x.Identity[key][name] == nil {
		x.Identity[key][name] = map[string]string{}
	}
	if x.Revision == nil {
		x.Revision = map[string]map[string]uint64{}
	}
	if x.M[key] == nil {
		x.M[key] = map[string]map[string]string{}
	}
	if x.M[key][name] == nil {
		x.M[key][name] = map[string]string{}
	}
	if x.C[key] == nil {
		x.C[key] = map[string]string{}
	}
	if x.Pending[key] == nil {
		x.Pending[key] = map[string][]string{}
	}
	if x.Revision[key] == nil {
		x.Revision[key] = map[string]uint64{}
	}
	edit(x)
	x.Revision[key][name]++
	if x.path != "" {
		data, err := json.MarshalIndent(x, "", "  ")
		if err != nil {
			return err
		}
		if err = writeFileAtomic(x.path, data, 0600); err != nil {
			return err
		}
		*a = *x
	}
	return nil
}

func (a *Applied) targetSums(key, name string) map[string]string {
	if a.Sums == nil {
		a.Sums = map[string]map[string]map[string]string{}
	}
	if a.Sums[key] == nil {
		a.Sums[key] = map[string]map[string]string{}
	}
	if a.Sums[key][name] == nil {
		a.Sums[key][name] = map[string]string{}
	}
	return a.Sums[key][name]
}

func targetIdentity(sh cluster.Shard) string {
	if sh.Host == "" && sh.DB == "" && sh.Port == 0 {
		return "label:" + sh.Label
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", sh.Host, sh.Port, sh.DB))))
}

func unresolved(groups ...[]string) []string {
	var labels []string
	for _, g := range groups {
		labels = append(labels, g...)
	}
	slices.Sort(labels)
	return slices.Compact(labels)
}

func (a *Applied) CheckStage(key, name string) error {
	return a.checkPending(key, name, nil)
}

func (a *Applied) checkPending(key, name string, targets []cluster.Shard) error {
	pending := unresolved(a.Pending[key][name], a.Active[key][name])
	if len(pending) > 0 && len(targets) > 0 {
		selected := make(map[string]bool, len(targets))
		physical := make(map[string]bool, len(targets))
		for _, sh := range targets {
			selected[sh.Label] = true
			physical[targetIdentity(sh)] = true
		}
		pending = slices.DeleteFunc(pending, func(label string) bool {
			return !selected[label] && !physical[a.Identity[key][name][label]]
		})
	}
	if len(pending) > 0 {
		return fmt.Errorf("unconfirmed migration %s on %v: verify database state before explicit reapply", name, pending)
	}
	return nil
}

// CheckTargets never treats an old timestamp alone as proof of a successful
// migration. A changed endpoint or a legacy import needs explicit review.
func (a *Applied) CheckTargets(key, name string, targets []cluster.Shard) error {
	if err := a.checkPending(key, name, targets); err != nil {
		return err
	}
	// An imported success (or pending attempt) without an endpoint may refer
	// to any newly named target. Already reconciled endpoints remain usable.
	ids := a.Identity[key][name]
	unknown := false
	for label := range a.M[key][name] {
		if ids[label] == "" {
			unknown = true
			break
		}
	}
	for _, label := range unresolved(a.Pending[key][name], a.Active[key][name]) {
		if ids[label] == "" {
			unknown = true
			break
		}
	}
	known := map[string]bool{}
	if unknown {
		for _, id := range ids {
			known[id] = true
		}
	}
	for _, sh := range targets {
		if unknown && !known[targetIdentity(sh)] {
			return fmt.Errorf("unconfirmed migration %s on %s: legacy ledger has unbound targets; verify database state before explicit reapply", name, sh.Label)
		}
		_, applied := a.M[key][name][sh.Label]
		id := a.Identity[key][name][sh.Label]
		// A reset clears the success, not the identity of the previous target.
		if (applied || id != "") && (id != targetIdentity(sh) || a.C[key][name] == "" || (applied && a.Sums[key][name][sh.Label] == "")) {
			return fmt.Errorf("unconfirmed migration %s on %s: legacy ledger or target changed; verify database state before explicit reapply", name, sh.Label)
		}
	}
	return nil
}

// TargetShards projects successful endpoints onto the labels of the current
// configuration. A template change alone must not make a committed update pending.
func (a *Applied) TargetShards(key, name string, targets []cluster.Shard) map[string]string {
	return a.TargetShardsForVersion(key, name, targets, a.C[key][name])
}

// TargetShardsForVersion matches the requested SQL, even after a different
// version failed on another shard.
func (a *Applied) TargetShardsForVersion(key, name string, targets []cluster.Shard, version string) map[string]string {
	labels := a.M[key][name]
	ids := a.Identity[key][name]
	byID := map[string]string{}
	for label, ts := range labels {
		if sum := a.Sums[key][name][label]; sum != "" && sum != version {
			continue
		}
		if id := ids[label]; id != "" {
			byID[id] = ts
		}
	}
	out := map[string]string{}
	for _, sh := range targets {
		if ts, ok := byID[targetIdentity(sh)]; ok {
			out[sh.Label] = ts
		}
	}
	return out
}

// ResetLabels limits an explicit restart to the selected endpoints, even
// when labels have changed since the preceding rollout.
func (a *Applied) ResetLabels(key, name string, targets []cluster.Shard) []string {
	selected := map[string]bool{}
	for _, sh := range targets {
		selected[targetIdentity(sh)] = true
	}
	var reset []string
	for label, id := range a.Identity[key][name] {
		if selected[id] {
			reset = append(reset, label)
		}
	}
	return reset
}

// StartStage persists intent before sending SQL. Never discard an earlier
// unconfirmed outcome when starting a different stage, even with force.
func (a *Applied) StartStage(key, name, sum string, reset []string, stage []cluster.Shard) error {
	seen := map[string]bool{}
	for _, sh := range stage {
		id := targetIdentity(sh)
		if seen[id] {
			return fmt.Errorf("duplicate migration endpoint at %s", sh.Label)
		}
		seen[id] = true
	}
	return a.change(key, name, func(x *Applied) {
		pending := unresolved(x.Pending[key][name], x.Active[key][name])
		ids := x.Identity[key][name]
		applied := x.M[key][name]
		sums := x.targetSums(key, name)
		// Unverified imported successes must not turn into automatic retries
		// when another shard starts a new revision.
		for label := range applied {
			if ids[label] == "" || sums[label] == "" {
				pending = append(pending, label)
				delete(applied, label)
			}
		}
		// A restart invalidates earlier successes of this revision only.
		// Another revision may still be the last confirmed state on shards
		// not reached by a failed canary.
		for _, label := range reset {
			if sums[label] != sum {
				continue
			}
			delete(applied, label)
			delete(sums, label)
		}
		byID := make(map[string][]string, len(ids))
		for label, id := range ids {
			byID[id] = append(byID[id], label)
		}
		var active []string
		for _, sh := range stage {
			id := targetIdentity(sh)
			if old := ids[sh.Label]; old != "" && old != id {
				// Explicit rebinding must not lose an uncertain outcome on the old endpoint.
				archive := "\x00" + old
				ids[archive] = old
				byID[old] = append(byID[old], archive)
				for i, label := range pending {
					if label == sh.Label {
						pending[i] = archive
					}
				}
				if ts, ok := applied[sh.Label]; ok {
					applied[archive] = ts
					sums[archive] = sums[sh.Label]
					delete(applied, sh.Label)
					delete(sums, sh.Label)
				}
			}
			for _, label := range byID[id] {
				if ids[label] != id || label == sh.Label {
					continue
				}
				for i, p := range pending {
					if p == label {
						pending[i] = sh.Label
					}
				}
				// Move the last confirmed state with the endpoint, not the label.
				if ts, ok := applied[label]; ok {
					applied[sh.Label] = ts
					sums[sh.Label] = sums[label]
				}
				delete(ids, label)
				delete(applied, label)
				delete(sums, label)
			}
			// A failed transaction on B does not undo the last success of A.
			// FinishStage replaces it on success; uncertain outcomes still block resume.
			if sums[sh.Label] == sum {
				delete(applied, sh.Label)
				delete(sums, sh.Label)
			}
			ids[sh.Label] = id
			active = append(active, sh.Label)
		}
		x.C[key][name] = sum
		x.Pending[key][name] = unresolved(pending)
		x.Active[key][name] = active
	})
}

func (a *Applied) FinishStage(key, name string, ok map[string]string, unknown ...string) error {
	return a.change(key, name, func(x *Applied) {
		for sh, ts := range ok {
			x.M[key][name][sh] = ts
			x.targetSums(key, name)[sh] = x.C[key][name]
		}
		pending := unresolved(x.Pending[key][name], unknown)
		x.Pending[key][name] = slices.DeleteFunc(pending, func(sh string) bool { _, done := ok[sh]; return done })
		delete(x.Active[key], name)
	})
}

func (a *Applied) Record(key, name, sh, ts string) error {
	return a.change(key, name, func(x *Applied) {
		x.M[key][name][sh] = ts
		x.targetSums(key, name)[sh] = x.C[key][name]
		delete(x.Identity[key][name], sh)
	})
}

func (a *Applied) RecordChecksum(key, name, sum string) error {
	return a.change(key, name, func(x *Applied) {
		if prev, exists := x.Checksum(key, name); exists && prev != sum {
			clear(x.M[key][name])
		}
		x.C[key][name] = sum
	})
}

// CheckRevision gates preview and execution alike. Force never makes it
// safe to resume a different file.
func (a *Applied) CheckRevision(key, name, sum string, resume, force bool) error {
	previous, ok := a.Checksum(key, name)
	if !ok || previous == sum {
		return nil
	}
	if resume {
		return fmt.Errorf("refusing resume: %s changed since it was applied (checksum mismatch); rename it or restart without resume", name)
	}
	if !force {
		return fmt.Errorf("checksum mismatch for %s; rename it or verify and explicitly reapply with --force", name)
	}
	return nil
}

// Checksum returns the recorded checksum for a migration.
func (a *Applied) Checksum(ctxKey, migration string) (string, bool) {
	if a.C[ctxKey] == nil {
		return "", false
	}
	c, ok := a.C[ctxKey][migration]
	return c, ok
}

// Shards maps shard labels to recorded application times for a migration.
func (a *Applied) Shards(ctxKey, migration string) map[string]string {
	if a.M[ctxKey] == nil {
		return nil
	}
	out := map[string]string{}
	for label, ts := range a.M[ctxKey][migration] {
		sum := a.Sums[ctxKey][migration][label]
		if sum == "" || sum == a.C[ctxKey][migration] {
			out[label] = ts
		}
	}
	return out
}

// Migrations lists recorded migration names in sorted order.
func (a *Applied) Migrations(ctxKey string) []string {
	m := a.M[ctxKey]
	out := make([]string, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
