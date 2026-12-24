package guiapp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"terox/internal/cluster"
	"terox/internal/db"
)

// Use the disposable TestLiveGUI server. Distinct profiles force separate
// pools without copying 128 databases on every regression run.
func checkSharedEndpoint(t *testing.T, host string, port int) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	mgr := db.NewManager()
	defer mgr.Close()
	shards := make([]cluster.Shard, 128)
	for i := range shards {
		shards[i] = cluster.Shard{
			Host: host, Port: port, DB: fmt.Sprintf("gui_shard_%d", i%3),
			User: "postgres", Label: fmt.Sprint(i), Position: i,
			ConnectTimeout: time.Duration(1+i) * time.Second,
		}
	}
	for _, parallel := range []int{8, len(shards)} {
		results := mgr.WithReadTimeout("5s").Fanout(ctx, shards, "select current_database()", true, parallel, 5*time.Second)
		if len(results) != len(shards) {
			t.Fatal(len(results))
		}
		for i, sr := range results {
			if sr.Err != nil || sr.Result == nil || len(sr.Result.Rows) != 1 || sr.Result.Rows[0][0] != shards[i].DB {
				t.Fatalf("parallel=%d profile=%d: %v, %v", parallel, i, sr.Err, sr.Result)
			}
		}
	}
}

// The DSN and control connection are owned by the disposable TestLiveGUI server.
// Check the rows through separate sessions, not the migration response alone.
func checkMigrationFailures(t *testing.T, dsn, body string, admin *pgx.Conn) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	configPath := filepath.Join(dir, "local.yaml")
	if err := os.WriteFile(configPath, []byte("fanout_mode: sequential\n"+body), 0600); err != nil {
		t.Fatal(err)
	}
	var conns [3]*pgx.Conn
	for i := range conns {
		c, err := pgx.Connect(ctx, fmt.Sprintf("%sgui_shard_%d?sslmode=disable", dsn, i))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close(context.Background()) }()
		conns[i] = c
		if _, err := c.Exec(ctx, "create table migration_probe (attempt text primary key, n int not null, divisor int not null)"); err != nil {
			t.Fatal(err)
		}
	}
	for _, scenario := range []string{"resume", "disconnect", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			for i, c := range conns {
				divisor := 1
				if i == 1 {
					divisor = 0
				}
				if _, err := c.Exec(ctx, "insert into migration_probe values($1,0,$2)", scenario, divisor); err != nil {
					t.Fatal(err)
				}
			}
			open := func() *Service {
				t.Helper()
				svc, err := New(configPath)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(svc.Close)
				if err := svc.EnableWrite("gui_fixture", "local"); err != nil {
					t.Fatal(err)
				}
				return svc
			}
			svc := open()
			checkRows := func(want [3]int) {
				t.Helper()
				for i, c := range conns {
					var n int
					if err := c.QueryRow(ctx, "select n from migration_probe where attempt=$1", scenario).Scan(&n); err != nil || n != want[i] {
						t.Fatalf("shard %d: n=%d want %d: %v", i, n, want[i], err)
					}
				}
			}
			sql := "update migration_probe set n=n+1 where attempt='" + scenario + "'; "
			if scenario == "resume" {
				sql += "select 1/divisor from migration_probe where attempt='resume';"
			} else {
				// Hold the second shard inside the transaction after the UPDATE. A
				// client disconnect alone does not guarantee rollback on the server.
				sql += "select pg_sleep(2) from migration_probe where attempt='" + scenario + "' and divisor=0;"
			}
			p := MigrationPreviewRequest{Service: "gui_fixture", Storage: "local", Selector: "all", Name: scenario + ".sql", SQL: sql}
			request := func() MigrationApplyRequest {
				t.Helper()
				plan, err := svc.MigrationStages(p)
				if err != nil {
					t.Fatal(err)
				}
				return MigrationApplyRequest{
					Service: p.Service, Storage: p.Storage, Selector: p.Selector,
					Name: p.Name, SQL: p.SQL, RunID: scenario, WriteMode: true, Resume: p.Resume,
					PlanToken: plan.PlanToken, Confirmation: plan.Confirmation,
				}
			}
			req := request()
			if scenario == "resume" {
				first, err := svc.ApplyMigration(ctx, req, nil)
				if err != nil || first.Applied != 1 || first.Remaining != 2 || first.Failed != 2 || first.Completed {
					t.Fatalf("partial: %+v %v", first, err)
				}
				checkRows([3]int{1, 0, 0})
				svc.Close()
				svc = open()
				if _, err := conns[1].Exec(ctx, "update migration_probe set divisor=1 where attempt='resume'"); err != nil {
					t.Fatal(err)
				}
				p.Resume = true
				for _, want := range []int{2, 0} {
					res, err := svc.ApplyMigration(ctx, request(), nil)
					if err != nil || !res.Completed || res.Applied != want || res.Skipped != 3-want {
						t.Fatal(res, err)
					}
					checkRows([3]int{1, 1, 1})
				}
				return
			}
			type outcome struct {
				r   MigrationApplyResponse
				err error
			}
			done := make(chan outcome, 1)
			go func() { r, err := svc.ApplyMigration(ctx, req, nil); done <- outcome{r, err} }()
			var pid int
			for pid == 0 {
				err := admin.QueryRow(ctx, `select coalesce(max(pid),0) from pg_stat_activity where application_name='terox'
                      and datname='gui_shard_1' and state='active' and wait_event='PgSleep' and query like '%migration_probe%'`).Scan(&pid)
				if err != nil {
					t.Fatal(err)
				}
				if pid == 0 {
					select {
					case result := <-done:
						t.Fatalf("did not reach second transaction: %+v", result)
					case <-time.After(10 * time.Millisecond):
					}
				}
			}
			if scenario == "cancel" {
				if !svc.Cancel(req.RunID) {
					t.Fatal("cancel missed migration")
				}
			} else {
				var killed bool
				if err := admin.QueryRow(ctx, "select pg_terminate_backend($1)", pid).Scan(&killed); err != nil || !killed {
					t.Fatal("disconnect", err)
				}
			}
			result := <-done
			if result.err == nil || !strings.Contains(result.err.Error(), "unconfirmed migration") || result.r.Completed || result.r.Applied != 1 || result.r.Remaining != 2 {
				t.Fatalf("unknown result: %+v %v", result.r, result.err)
			}
			svc.Close()
			svc = open()
			p.Resume = true
			if _, err := svc.MigrationStages(p); err == nil || !strings.Contains(err.Error(), "unconfirmed migration") {
				t.Fatal("resume must be blocked", err)
			}
			if _, err := svc.ApplyMigration(ctx, req, nil); err == nil || !strings.Contains(err.Error(), "unconfirmed migration") {
				t.Fatal("replay must be blocked", err)
			}
			// Wait for backend rollback rather than reading a stale MVCC version.
			if _, err := conns[1].Exec(ctx, "select n from migration_probe where attempt=$1 for update", scenario); err != nil {
				t.Fatal(err)
			}
			checkRows([3]int{1, 0, 0})
		})
	}
}
