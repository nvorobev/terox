package repl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLiveRolloutNotStarted(t *testing.T) {
	auditLive(t)
	r, out := auditFourteen(t)
	r.cfg.FanoutMode = "sequential"
	r.writeMode = true
	file := filepath.Join(t.TempDir(), "pending.sql")
	// Only the middle shard fails. The last must not be reported as executed.
	if err := os.WriteFile(file, []byte(`select 1 / (current_database() <> 'shard_1')::int;`), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := r.runMeta(`\migrate --allowed --resume ` + file)
	if err == nil || !strings.Contains(err.Error(), "1 failed, 1 pending") {
		t.Fatal(err, out.String())
	}
	for _, want := range []string{"1 OK, 1 failed, 1 pending", "applied 1, failed 1, pending 1", `"status": "pending"`, `"sqlstate": "22012"`} {
		if !strings.Contains(out.String(), want) {
			t.Error(want, out.String())
		}
	}
}
