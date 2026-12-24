package repl

import (
	"fmt"
	"strconv"
	"strings"

	"terox/internal/store"
)

func (r *REPL) shardSetKey() string { return r.service + "/" + r.storage }

// shardSetSelector resolves "@name" for the current storage.
func (r *REPL) shardSetSelector(name string) (string, error) {
	if r.storage == "" {
		return "", fmt.Errorf("no storage selected")
	}
	sets, err := store.LoadShardSets()
	if err != nil {
		return "", err
	}
	set, ok := sets.Get(r.shardSetKey(), name)
	if !ok {
		return "", fmt.Errorf("no shard set %q in %s (\\sets lists them)", name, r.shardSetKey())
	}
	return store.PositionalSelector(set.Selector), nil
}

func displaySelector(selector string) string {
	if start, end, ok := strings.Cut(selector, ".."); ok && start == end {
		if _, err := strconv.ParseUint(start, 10, 32); err == nil {
			return start
		}
	}
	return selector
}

// currentSelector renders the current targets as a positional selector.
func (r *REPL) currentSelector() string {
	if len(r.targets) == len(r.shards) {
		return "all"
	}
	positions := make([]int, 0, len(r.targets))
	for _, target := range r.targets {
		positions = append(positions, target.Position)
	}
	sel := compactPositions(positions)
	if len(positions) == 1 {
		return sel + ".." + sel
	}
	return sel
}

func compactPositions(positions []int) string {
	var parts []string
	for i := 0; i < len(positions); {
		j := i
		for j+1 < len(positions) && positions[j+1] == positions[j]+1 {
			j++
		}
		if i == j {
			parts = append(parts, strconv.Itoa(positions[i]))
		} else {
			parts = append(parts, strconv.Itoa(positions[i])+".."+strconv.Itoa(positions[j]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

// doShardSets implements \sets, \sets save <name> and \sets rm <name>.
func (r *REPL) doShardSets(args []string) error {
	if r.storage == "" {
		return fmt.Errorf("no storage selected")
	}
	sets, err := store.LoadShardSets()
	if err != nil {
		return err
	}
	key := r.shardSetKey()
	switch {
	case len(args) == 0:
		list := sets.List(key)
		if len(list) == 0 {
			r.output().Printf("no shard sets in %s — save the current selection with \\sets save <name>\n", key)
			return nil
		}
		for _, set := range list {
			r.output().Printf("  @%-20s %s\n", set.Name, displaySelector(set.Selector))
		}
		return nil
	case len(args) == 2 && args[0] == "save":
		if len(r.targets) == 0 {
			return fmt.Errorf("no shards targeted")
		}
		selector := r.currentSelector()
		if err := sets.Set(key, args[1], selector); err != nil {
			return err
		}
		r.output().Printf("saved @%s = %s for %s\n", args[1], displaySelector(selector), key)
		return nil
	case len(args) == 2 && (args[0] == "rm" || args[0] == "delete"):
		if _, ok := sets.Get(key, args[1]); !ok {
			return fmt.Errorf("no shard set %q in %s", args[1], key)
		}
		return sets.Delete(key, args[1])
	default:
		return fmt.Errorf("usage: \\sets | \\sets save <name> | \\sets rm <name>")
	}
}
