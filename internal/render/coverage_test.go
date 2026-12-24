package render

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"terox/internal/cluster"
	"terox/internal/db"
	"terox/internal/ui"
)

type gridCapture struct {
	bytes.Buffer
	header []string
	rows   [][]string
}

func (g *gridCapture) AddTable(h []string, r [][]string) { g.header = h; g.rows = r }
func (g *gridCapture) TableText() io.Writer              { return io.Discard }

func TestCoverageTableSink(t *testing.T) {
	g := &gridCapture{}
	AnyTable(Track(g), []string{"shard", "id", "text"}, [][]any{{"shard_1", 12}, {"shard_2", 13, "текст"}}, "footer")
	if len(g.rows) != 2 || len(g.header) != 3 || g.rows[0][2] != FormatValue(nil) || g.rows[1][2] != "текст" || !strings.Contains(g.String(), "footer") {
		t.Fatal(g)
	}
	good := db.ExecResult{Shard: cluster.Shard{Label: "shard_1"}, Affected: 3}
	bad := db.ExecResult{Shard: cluster.Shard{Label: "shard_2"}, Err: errors.New("write refused")}
	ExecResults(g, []db.ExecResult{good, bad})
	if len(g.rows) != 2 || g.rows[0][2] != "3" || g.rows[1][2] != "-" || !strings.Contains(g.String(), "1 OK, 1 failed") || !strings.Contains(g.String(), "write refused") {
		t.Fatal(g)
	}
	g.Reset()
	WriteSingle(g, good)
	WriteSingle(g, bad)
	if !strings.Contains(g.String(), "3 rows affected") || !strings.Contains(g.String(), "write refused") {
		t.Fatal(g)
	}
}
func TestCoverageSchema(t *testing.T) {
	schema := []db.Column{{DataTypeOID: pgtype.Int8OID}, {DataTypeOID: pgtype.TextOID}}
	got := AggregateSchema(schema)
	if schema[0].DataTypeOID != pgtype.Int8OID || got[0].DataTypeOID != pgtype.NumericOID || got[0].TypeModifier != -1 || got[1].DataTypeOID != pgtype.TextOID {
		t.Error(got)
	}
	results := []db.ShardResult{{Result: &db.Result{Columns: []string{"a", "a"}, IsSelect: true}}, {Result: &db.Result{Columns: []string{"a", "b"}, IsSelect: true}}, {Err: errors.New("down")}}
	if MissingColumns(results[:1]) != nil {
		t.Fatal("false warning")
	}
	if w := MissingColumns(results); len(w) != 2 || !strings.Contains(w[0], "1/2") || !strings.Contains(w[1], "column 3") {
		t.Error(w)
	}
}

func TestCoverageOutputFailure(t *testing.T) {
	o := Track(&shortOutput{})
	o.Print("abc")
	o.Println("ignored")
	err := errors.New("partial")
	o.Finish(&err)
	if !errors.Is(err, io.ErrShortWrite) || o.Err() != io.ErrShortWrite || !strings.Contains(err.Error(), "partial") {
		t.Fatal(err)
	}
}

type coverageValue struct{ v driver.Value }

func (v coverageValue) Value() (driver.Value, error) { return v.v, nil }
func TestCoverageDisplayValues(t *testing.T) {
	stamp := time.Date(2020, 1, 1, 2, 3, 4, 0, time.UTC)
	for _, tc := range []struct {
		v    any
		want string
	}{
		{json.RawMessage("null"), "null"}, {[]byte{0, 255}, `\x00ff`}, {stamp, "2020-01-01 02:03:04+00:00"},
		{coverageValue{"42.000"}, "42"}, {coverageValue{int64(9)}, "9"}, {float32(1.75), "1.75"},
	} {
		if got := FormatValue(tc.v); got != tc.want {
			t.Error(tc, got)
		}
	}
	cols := []string{"shard", "id", "price", "title", "timestamp"}
	rows := [][]any{{"shard_0", "01", math.Inf(1), "a", stamp}, {"shard_1", "02", math.Inf(-1), "b", stamp.In(time.FixedZone("MSK", 10800))}}
	schema := []db.Column{{}, {DataTypeOID: pgtype.TextOID}, {DataTypeOID: pgtype.Float8OID}, {DataTypeOID: pgtype.TextOID}, {DataTypeOID: pgtype.TimestamptzOID}}
	_, total := AggregateTyped(cols, rows, schema)
	if len(total) != 1 || total[0][0] != "" || !math.IsNaN(total[0][1].(float64)) || total[0][2] != "" || total[0][3] != stamp {
		t.Fatal(total)
	}
	for _, desc := range []bool{false, true} {
		values := [][]any{{stamp}, {stamp.Add(time.Hour)}}
		if err := SortMerged([]string{"ts"}, values, "ts", desc); err != nil || values[0][0].(time.Time).After(stamp) != desc {
			t.Fatal(values, err)
		}
	}
}
func TestCoverageRenderLimits(t *testing.T) {
	old := ui.Enabled
	defer func() { ui.Enabled = old }()
	ui.Enabled = true
	var out bytes.Buffer
	a := &db.Result{Columns: []string{"a", "b"}, Rows: [][]any{{1}, {2, 3}}, IsSelect: true, Duration: 2 * time.Second}
	Single(&out, a, 1, true)
	Vertical(&out, a, 1, true)
	if strings.Count(out.String(), "showing 1") != 2 {
		t.Error(out.String())
	}
	out.Reset()
	Vertical(&out, a, 0, false)
	Vertical(&out, &db.Result{RowsAffected: 2}, 0, true)
	if !strings.Contains(out.String(), "2 rows affected") {
		t.Error(out.String())
	}
	for _, truncated := range []bool{false, true} {
		out.Reset()
		a.Truncated = truncated
		Multi(&out, []db.ShardResult{{Result: a}, {Result: a}, {Err: errors.New("bad")}, {Err: errors.New("unavailable")}}, 1)
		if !strings.Contains(out.String(), "showing 1") || !strings.Contains(out.String(), "unavailable") {
			t.Error(out.String())
		}
	}
	out.Reset()
	Multi(&out, []db.ShardResult{{Result: &db.Result{RowsAffected: 2}}, {Result: &db.Result{RowsAffected: 3}}}, 0)
	if !strings.Contains(out.String(), "5 rows affected total") {
		t.Error(out.String())
	}
}
