package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestLiveCoverageCodecs(t *testing.T) {
	liveSkip(t)
	m := NewManager()
	defer m.Close()
	s := liveShard("shard_0")
	ctx := t.Context()
	if err := m.WithReadTimeout("5s").Ping(ctx, s); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ expr, want, meta string }{
		{`'[0:2]={1,NULL,3}'::int[]`, `[1,null,3]`, "[0:2] SQL NULL: 2"},
		{`array[[1,2],[3,4]]`, "[[1,2],[3,4]]", "[1:2][1:2]"},
		{`array['null'::jsonb,null,'{"a": 2}'::jsonb,null]`, `[null,null,{"a":2},null]`, "[1:4] SQL NULL: 2,4"},
		{`array[]::json[]`, "[]", ""},
		{`array['NaN','-Infinity','Infinity','-0','3.25']::float8[]`, `["NaN","-Infinity","Infinity",0,3.25]`, ""},
		{`array[1.25,2]::float4[]`, "[1.25,2]", ""},
		{`array[1.50000,20.000,'Infinity']::numeric[]`, `[1.5,20,"infinity"]`, ""},
		{`array['2001-02-03 04:05:06+04']::timestamptz[]`, `["2001-02-03T00:05:06Z"]`, ""},
		{`array['infinity'::date]`, `["infinity"]`, ""},
		{`array['12:34:56'::time]`, `["12:34:56.000000"]`, ""},
		{`array['00000000-0000-0000-0000-000000000001']::uuid[]`, `["00000000-0000-0000-0000-000000000001"]`, ""},
		{`array[decode('00ff','hex')]`, `["\\x00ff"]`, ""},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			res, err := m.Exec(ctx, s, "select "+tc.expr, true)
			if err != nil {
				t.Fatal(err)
			}
			a, ok := res.Rows[0][0].(JSONArray)
			if !ok {
				t.Fatalf("%T", res.Rows[0][0])
			}
			raw, err := json.Marshal(a)
			if err != nil || string(raw) != tc.want || !json.Valid([]byte(a.String())) {
				t.Error(string(raw), err)
			}
			if tc.meta != "" && a.ComparisonInfo() != tc.meta {
				t.Error(a.ComparisonInfo())
			}
		})
	}
	p, err := m.pool(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.execRows(ctx, p, `select 'empty'::tsrange, '[2020-01-01,)'::tsrange, '(,2021-01-01 06:00:00+06]'::tstzrange,
 '{[2020-01-01,2020-02-01)}'::tsmultirange, '12000-02-01'::timestamp, '0001-01-01 BC'::timestamp`, 1)
	if err != nil {
		t.Fatal(err)
	}
	row := res.Rows[0]
	if !reflect.DeepEqual(row[:4], []any{"empty", "[2020-01-01T00:00:00,)", "(,2021-01-01T00:00:00Z]", "{[2020-01-01T00:00:00,2020-02-01T00:00:00)}"}) {
		t.Error(row)
	}
	if row[4].(time.Time).Year() != 12000 || row[5].(time.Time).Year() != 0 {
		t.Error(row)
	}
}

func TestCoverageBadWireValues(t *testing.T) {
	m := pgtype.NewMap()
	c := byteaCodec{}
	for _, s := range []string{`\`, `\4ff`, `\08x`, `\008`, `\xzzz`} {
		if _, err := c.DecodeValue(m, pgtype.ByteaOID, 0, []byte(s)); err == nil {
			t.Error(s)
		}
	}
	for _, s := range []string{`a\\\000\377`, `\x615c00ff`} {
		v, err := c.DecodeValue(m, pgtype.ByteaOID, 0, []byte(s))
		if err != nil || fmt.Sprintf("%x", v) != "615c00ff" {
			t.Error(s, v, err)
		}
	}
	registerTimeCodecs(m)
	for _, oid := range []uint32{pgtype.TimestampOID, pgtype.TstzrangeOID, pgtype.TstzmultirangeOID} {
		typ, _ := m.TypeForOID(oid)
		if v, err := typ.Codec.DecodeValue(m, oid, 0, nil); v != nil || err != nil {
			t.Error(v, err)
		}
		if _, err := typ.Codec.DecodeValue(m, oid, 0, []byte("999999-01-01")); err == nil {
			t.Error(oid)
		}
	}
	for _, codec := range []pgtype.Codec{&valueArrayCodec{}, &jsonArrayCodec{}} {
		if v, err := codec.DecodeValue(m, pgtype.Int4ArrayOID, 0, nil); v != nil || err != nil {
			t.Error(v, err)
		}
		if _, err := codec.DecodeValue(m, pgtype.Int4ArrayOID, 0, []byte("{")); err == nil {
			t.Error("malformed array accepted")
		}
	}
}

func TestLiveCoverageWriteOutcomes(t *testing.T) {
	liveSkip(t)
	s := liveShard("shard_0")
	m := NewManager()
	defer m.Close()
	ctx := t.Context()
	if result, err := m.Exec(ctx, s, "select 32", false); err != nil || len(result.Rows) != 1 || fmt.Sprint(result.Rows[0][0]) != "32" {
		t.Fatal(result, err)
	}
	for _, tc := range []struct {
		sql, want string
		uncertain bool
	}{
		{"begin; select 1", "missing COMMIT", false},
		{"begin; select 1; commit; begin; select 1", "earlier COMMIT", true},
		{"begin; select 1; commit; select 1/0", "earlier COMMIT", true},
		{"/*test*/ do $$begin raise exception 'test'; end$$", "may have committed", true},
		{"select 1/0", "division by zero", false},
	} {
		_, err := m.ExecFile(ctx, s, tc.sql)
		if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, ErrUnconfirmed) != tc.uncertain {
			t.Error(tc.sql, err)
		}
	}
	for _, tc := range []struct {
		sql       []string
		want      string
		uncertain bool
	}{
		{[]string{"select 1", "select 2"}, "", false},
		{[]string{"select 1/0"}, "statement 1/1", false},
		{[]string{"select 1", "select 1/0"}, "1 of 2 statements committed", true},
		{[]string{"create index concurrently absent_idx on pg_temp.absent_terox(id)"}, "INVALID index", true},
	} {
		count, err := m.ExecScript(ctx, s, tc.sql)
		if tc.want == "" {
			if err != nil || count != 2 {
				t.Error(tc.sql, count, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, ErrUnconfirmed) != tc.uncertain {
			t.Error(tc.sql, err)
		}
	}
	_, err := m.CopyFromTx(ctx, s, strings.NewReader(""), "COPY pg_temp.absent_terox FROM STDIN", []string{"select 1/0"})
	if err == nil || !strings.Contains(err.Error(), "copy setup") {
		t.Error(err)
	}
	if err := m.Ping(ctx, s); err != nil {
		t.Fatal(err)
	}
}

func TestLiveCoverageStreamErrors(t *testing.T) {
	liveSkip(t)
	ctx := t.Context()
	s := liveShard("shard_0")
	m := NewManager()
	defer m.Close()
	read := func(sql string) error {
		return m.StreamRead(ctx, s, sql, func([]Column) {}, func([]any) error { return io.ErrClosedPipe })
	}
	if err := read("select 1"); !errors.Is(err, io.ErrClosedPipe) {
		t.Error(err)
	}
	if err := read("select $1::int"); err == nil || !strings.Contains(err.Error(), "$N") {
		t.Error(err)
	}
	if err := read("select 1/0"); err == nil || !strings.Contains(err.Error(), "division by zero") {
		t.Error(err)
	}
	restore := m.ScopedReadTimeout("invalid duration")
	for _, fn := range []func() error{
		func() error { return read("select 1") },
		func() error { _, err := m.Exec(ctx, s, "select 1", true); return err },
		func() error { _, err := m.CopyTo(ctx, s, io.Discard, "copy (select 1) to stdout"); return err },
	} {
		if err := fn(); err == nil || !strings.Contains(err.Error(), "statement_timeout") {
			t.Error(err)
		}
	}
	restore()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := m.StreamRead(canceled, s, "select 1", nil, nil); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	m.Close()
	for i, fn := range []func() error{
		func() error { return m.Ping(ctx, s) },
		func() error { return read("select 1") },
		func() error { _, err := m.ExecFile(ctx, s, "select 1"); return err },
		func() error { _, err := m.ExecScript(ctx, s, []string{"select 1"}); return err },
		func() error { _, err := m.CopyTo(ctx, s, io.Discard, "copy (select 1) to stdout"); return err },
		func() error { _, err := m.CopyFromTx(ctx, s, strings.NewReader(""), "", nil); return err },
	} {
		if err := fn(); !errors.Is(err, errManagerClosed) {
			t.Error(i, err)
		}
	}
}
