package repl

import (
	"bytes"
	"strings"
	"testing"

	"terox/internal/db"
	"terox/internal/explain"
	"terox/internal/ui"
)

func TestCoverageDoctorThresholds(t *testing.T) {
	// Feed boundary values rather than creating a real wraparound risk or retaining WAL.
	for _, high := range []bool{false, true} {
		age, used, retained, version := 5, 80, 1024, 120000
		if high {
			age++
			used++
			retained++
			version = 140000
		}
		fs := doctorFindings(version, func(sql string) (*db.Result, bool) {
			var rows [][]any
			switch {
			case strings.Contains(sql, "bool_or"):
				rows = [][]any{{true}}
			case strings.Contains(sql, "max_connections"):
				rows = [][]any{{3, 1, used, 100}}
			case strings.Contains(sql, "pg_blocking_pids"):
				rows = [][]any{{2, age}}
			case strings.Contains(sql, "pg_stat_activity"):
				rows = [][]any{{1, 100}}
			case strings.Contains(sql, "n_dead_tup"):
				rows = [][]any{{"users", 20000, 20000}}
			case strings.Contains(sql, "pg_stat_user_indexes"):
				rows = [][]any{{"users", "unused", "55 MB"}}
			case strings.Contains(sql, "pg_index"):
				rows = [][]any{{"broken_idx"}}
			case strings.Contains(sql, "pg_replication_slots"):
				rows = [][]any{{"below", 100 << 20}, {"large", retained << 20}}
			case strings.Contains(sql, "datfrozenxid"):
				rows = [][]any{{1600000000}}
			case strings.Contains(sql, "pg_stat_statements"):
				if strings.Contains(sql, "total_exec_time") != high || strings.Contains(sql, "total_time") == high {
					t.Error(sql)
				}
				rows = [][]any{{1000, 30}}
			default:
				t.Fatal(sql)
			}
			return &db.Result{Rows: rows}, false
		})
		severity := map[string]string{}
		for _, f := range fs {
			if f.detail == "" || strings.Contains(f.detail, "below") || severity[f.title] != "" {
				t.Error(f)
			}
			severity[f.title] = f.sev
		}
		want := explain.Warning
		if high {
			want = explain.Critical
		}
		if (severity["Connection pool near capacity"] == explain.Warning) != high {
			t.Error(severity)
		}
		for name, sev := range map[string]string{
			"Inactive replication slot holding WAL": want, "Blocking locks detected": want, "Transaction ID wraparound approaching": explain.Critical, "Invalid index": explain.Warning,
			"Stuck idle-in-transaction": explain.Warning, "Long-running queries": explain.Warning, "Table has many dead tuples": explain.Warning,
			"Limited activity visibility": explain.Info, "Possibly unused index": explain.Info, "pg_stat_statements available": explain.Info,
		} {
			if severity[name] != sev {
				t.Errorf("%s: %v", name, severity)
			}
		}
	}
	fs := doctorFindings(0, func(sql string) (*db.Result, bool) { return nil, strings.Contains(sql, "pg_stat_activity") })
	if len(fs) != 1 || fs[0].sev != explain.Warning || !strings.Contains(fs[0].detail, "incomplete") {
		t.Fatal(fs)
	}
	if benignCheckError("timeout") {
		t.Fatal("timeout hidden")
	}
	var out bytes.Buffer
	r := &REPL{out: &out}
	if err := r.doDoctor(nil); err == nil {
		t.Error("empty target")
	}
	orig := ui.Enabled
	defer func() { ui.Enabled = orig }()
	ui.Enabled = true
	for status, findings := range map[string][]finding{"OK": {{sev: explain.Info}}, "DEGRADED": fs, "CRITICAL": {{sev: explain.Critical}}} {
		out.Reset()
		r.renderDoctor("one", findings)
		if !strings.Contains(out.String(), status) {
			t.Error(out.String())
		}
	}
	for _, risk := range []string{"high", "medium", "low"} {
		if !strings.Contains(colorRisk(risk), risk) {
			t.Error(risk)
		}
	}
	for n, want := range map[float64]string{1e9: "1.0B", 1e6: "1.0M", 1e3: "1.0k", 999: "999"} {
		if humanRows(n) != want {
			t.Error(n)
		}
	}
}
