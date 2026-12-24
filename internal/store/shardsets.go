package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"terox/internal/filelock"
	"terox/internal/strictyaml"
)

// ShardSet is a named shard selector ("canary" → "0", "first4" → "0..3") of
// one storage. Sets are shared by the CLI (\s @name) and the desktop app.
type ShardSet struct {
	Name     string `yaml:"name" json:"name"`
	Selector string `yaml:"selector" json:"selector"`
}

// ShardSets maps "service/storage" to its named sets, stored in shardsets.yaml.
type ShardSets struct {
	path string
	M    map[string][]ShardSet `yaml:"shard_sets"`
}

var shardSetName = regexp.MustCompile(`^[\p{L}\p{N}_.-]{1,40}$`)

// ValidShardSetName accepts letters, digits, '_', '-' and '.', up to 40 chars.
func ValidShardSetName(name string) error {
	if !shardSetName.MatchString(name) {
		return fmt.Errorf("invalid shard set name %q (letters, digits, '_', '-', '.'; up to 40)", name)
	}
	return nil
}

func LoadShardSets() (*ShardSets, error) {
	d, err := dir()
	if err != nil {
		return nil, err
	}
	s := &ShardSets{path: filepath.Join(d, "shardsets.yaml"), M: map[string][]ShardSet{}}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if err := strictyaml.Decode(data, s); err != nil {
		return nil, err
	}
	if s.M == nil {
		s.M = map[string][]ShardSet{}
	}
	for key, sets := range s.M {
		seen := map[string]bool{}
		for i, set := range sets {
			if err := ValidShardSetName(set.Name); err != nil {
				return nil, err
			}
			if seen[set.Name] {
				return nil, fmt.Errorf("duplicate shard set %q in %s", set.Name, key)
			}
			seen[set.Name] = true
			sets[i].Selector = strings.TrimSpace(set.Selector)
			if sets[i].Selector == "" || strings.HasPrefix(sets[i].Selector, "@") {
				return nil, fmt.Errorf("shard set %q needs a shard selector", set.Name)
			}
		}
	}
	return s, nil
}

// PositionalSelector keeps old bare positions separate from numeric labels.
func PositionalSelector(selector string) string {
	selector = strings.TrimSpace(selector)
	if _, err := strconv.ParseUint(selector, 10, 32); err == nil {
		return selector + ".." + selector
	}
	return selector
}

// CheckSelector compares the version displayed by Desktop with the shared file.
// An empty expected value means the name was not present when the dialog opened.
func (s *ShardSets) CheckSelector(key, name, expected string) error {
	current, _ := s.Get(key, name)
	if PositionalSelector(current.Selector) != PositionalSelector(expected) {
		return fmt.Errorf("shard set %q changed on disk; reload before editing", name)
	}
	return nil
}

// List returns the sets of one storage sorted by name.
func (s *ShardSets) List(key string) []ShardSet {
	out := append([]ShardSet(nil), s.M[key]...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *ShardSets) Get(key, name string) (ShardSet, bool) {
	for _, set := range s.M[key] {
		if set.Name == name {
			return set, true
		}
	}
	return ShardSet{}, false
}

// Set adds or replaces a set and writes the file.
func (s *ShardSets) Set(key, name, selector string) error {
	return s.save(key, name, selector, false)
}

var ErrShardSetConflict = errors.New("shard set already exists with another selector")

// Import never overwrites a newer shared set with a legacy desktop draft.
func (s *ShardSets) Import(key, name, selector string) error {
	return s.save(key, name, selector, true)
}

func (s *ShardSets) save(key, name, selector string, importOnly bool) error {
	if err := ValidShardSetName(name); err != nil {
		return err
	}
	selector = strings.TrimSpace(selector)
	if selector == "" || strings.HasPrefix(selector, "@") {
		return fmt.Errorf("shard set %q needs a shard selector", name)
	}
	before, _ := s.Get(key, name)
	return s.update(func(s *ShardSets) error {
		if !importOnly {
			if err := s.CheckSelector(key, name, before.Selector); err != nil {
				return err
			}
		}
		if importOnly {
			if old, ok := s.Get(key, name); ok {
				if PositionalSelector(old.Selector) != PositionalSelector(selector) {
					return fmt.Errorf("%w: %q", ErrShardSetConflict, name)
				}
				return nil
			}
		}
		sets := s.M[key][:0:0]
		for _, set := range s.M[key] {
			if set.Name != name {
				sets = append(sets, set)
			}
		}
		s.M[key] = append(sets, ShardSet{Name: name, Selector: selector})
		return nil
	})
}

// Delete removes a set; deleting an unknown name is not an error.
func (s *ShardSets) Delete(key, name string) error {
	before, _ := s.Get(key, name)
	return s.update(func(s *ShardSets) error {
		if err := s.CheckSelector(key, name, before.Selector); err != nil {
			return err
		}
		kept := s.M[key][:0:0]
		for _, set := range s.M[key] {
			if set.Name != name {
				kept = append(kept, set)
			}
		}
		if len(kept) == 0 {
			delete(s.M, key)
		} else {
			s.M[key] = kept
		}
		return nil
	})
}

func (s *ShardSets) update(edit func(*ShardSets) error) error {
	unlock, err := filelock.Acquire(s.path+".lock", true)
	if err != nil {
		return err
	}
	defer unlock()
	fresh, err := LoadShardSets()
	if err != nil {
		return err
	}
	if fresh.path != s.path {
		return fmt.Errorf("shard set path changed")
	}
	if err = edit(fresh); err != nil {
		return err
	}
	data, err := yaml.Marshal(fresh)
	if err != nil {
		return err
	}
	if err = writeFileAtomic(s.path, data, 0600); err == nil {
		*s = *fresh
	}
	return err
}
