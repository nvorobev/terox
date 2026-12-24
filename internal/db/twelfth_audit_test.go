package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"terox/internal/migration"
)

func TestLiveTwelfthDatabase(t *testing.T) {
	liveSkip(t)
	m := NewManager()
	defer m.Close()
	s := liveShard("shard_0")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exec := func(sql string) {
		t.Helper()
		if _, err := m.ExecOnce(ctx, s, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`create schema twelve; create table twelve.t(id int, title text)`)
	defer exec("drop schema twelve cascade")
	check := func(sql, want string) {
		t.Helper()
		got, err := m.Exec(ctx, s, sql, true)
		if err != nil || len(got.Rows) != 1 || got.Rows[0][0] != want {
			t.Fatal(sql, err, got)
		}
	}
	t.Run("rename", func(t *testing.T) {
		sql, err := migration.BuildTransactional(`create table twelve."old table"(id int);
 create unique index if not exists "early key" on twelve."old table"(id);
 alter table twelve."old table" rename to "new.table";
 alter table twelve."new.table" add constraint final_key unique using index "early key";
 alter table twelve."new.table" rename constraint final_key to last_key;`, "", "5s", "1s")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.ExecOnce(ctx, s, sql); err != nil {
			t.Fatal(err)
		}
		check("select to_regclass('twelve.last_key')::text", "twelve.last_key")
	})
	t.Run("same-name", func(t *testing.T) {
		sql, err := migration.BuildTransactional(`create temp table t(v int);
 create index if not exists twelve_title_idx on twelve.t(title);
 alter table t rename to other_t;`, "", "5s", "1s")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.ExecOnce(ctx, s, sql); err != nil {
			t.Fatal(err)
		}
		check("select to_regclass('twelve.twelve_title_idx')::text", "twelve.twelve_title_idx")
	})
	t.Run("rollback", func(t *testing.T) {
		exec("create index already on twelve.t(id)")
		sql, err := migration.BuildTransactional("insert into twelve.t values(1);create unique index if not exists already on twelve.t(id);", "", "5s", "1s")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.ExecOnce(ctx, s, sql); err == nil || errors.Is(err, ErrUnconfirmed) {
			t.Fatal(err)
		}
		check("select count(*)::text from twelve.t", "0")
	})
	t.Run("script", func(t *testing.T) {
		if _, err := m.ExecScript(ctx, s, []string{"create index concurrently if not exists twelve_script on twelve.t(title)", "select 1/0"}); !errors.Is(err, ErrUnconfirmed) {
			t.Fatal(err)
		}
		check("select to_regclass('twelve.twelve_script')::text", "twelve.twelve_script")
		if _, err := m.ExecFile(ctx, s, "set application_name = 'twelve_other';select 1/0"); err == nil {
			t.Fatal("bad file passed")
		}
		check("select current_setting('application_name')", "terox")
	})
	t.Run("copy", func(t *testing.T) {
		const sql = "copy twelve.t from stdin with (format csv)"
		if _, err := m.CopyFromTx(ctx, s, strings.NewReader("1,ok\nbad,failure\n"), sql, []string{"set local statement_timeout='5s'"}); err == nil {
			t.Fatal("bad COPY passed")
		}
		check("select count(*)::text from twelve.t", "0")
		if n, err := m.CopyFromTx(ctx, s, strings.NewReader("2,second\n3,third\n"), sql, nil); err != nil || n != 2 {
			t.Fatal(n, err)
		}
		stop := errors.New("stop")
		err := m.StreamRead(ctx, s, "select * from twelve.t", func(cols []Column) {
			if len(cols) != 2 {
				t.Fatal(cols)
			}
		}, func([]any) error { return stop })
		if !errors.Is(err, stop) {
			t.Fatal(err)
		}
		check("select count(*)::text from twelve.t", "2")
	})
}
