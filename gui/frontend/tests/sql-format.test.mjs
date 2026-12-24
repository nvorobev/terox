import test from 'node:test'
import assert from 'node:assert/strict'
import { formatSQLRange, formatSQL, tokenize, positionalToNamed } from '../src/sql-format.js'

// What PostgreSQL lexes must not change: only whitespace and keyword case may.
const lexemes = (text) => tokenize(text).map((token) => token.type === 'word' ? token.text.toLowerCase() : token.text)

const samples = [
  "select a,b, count(*) as n from items.items i left join users u on u.id=i.user_id and u.active where i.status=1 and (i.price between 10 and 20 or i.title ilike '%x;y%') group by a,b having count(*)>1 order by n desc limit 10; update t set a=1,b=now() where id in (select id from x where y is distinct from 3) returning id",
  "with recent as (select * from t where created_at > now() - interval '1 day') select distinct r.id::text, extract(year from r.created_at) from recent r -- tail; not a statement end\nwhere r.id = any($1) and r.data->>'k' = 'v' and r.tags @> array['a']",
  "insert into t (a,b) values (1,'x'),(2,E'it\\'s') on conflict (a) do update set b=excluded.b",
  "delete from t where id=-1 /* keep; this */ and x<>2 and y = $tag$ select; from $tag$",
  'select "From", "a b".c from "Select" where "Where" = 1',
]

test('formatting keeps every lexeme and is stable when applied twice', () => {
  for (const source of samples) {
    const formatted = formatSQL(source)
    assert.deepEqual(lexemes(formatted), lexemes(source), source)
    assert.equal(formatSQL(formatted), formatted, source)
  }
})

test('clauses, select lists and subqueries get their own lines', () => {
  assert.equal(formatSQL('select a,b from t where x=1 and y in (select id from u) order by a'), [
    'select', '\ta,', '\tb', 'from t', 'where', '\tx = 1 and', '\ty in (', '\t\tselect', '\t\t\tid', '\t\tfrom u', '\t)', 'order by', '\ta',
  ].join('\n'))
})

test('strings, quoted identifiers, parameters and signs are left alone', () => {
  const formatted = formatSQL(`select 'a  ,b;  From' , "x  y" from t where id = $1 and n=-1 and z between 1 and 2`)
  assert.match(formatted, /'a {2},b; {2}From'/)
  assert.match(formatted, /"x {2}y"/)
  assert.match(formatted, /id = \$1/)
  assert.match(formatted, /n = -1/)
  assert.match(formatted, /between 1 and 2/)
})

test('formatting preserves multiline literal bytes and continued strings', () => {
  for (const literal of ["'a  \n\n\nb'", '"a\t\nb"', "$body$a   \n\n\nb$body$", "'first'\n'second'", 'U&"d\\0061t"']) {
    assert.ok(formatSQL('select ' + literal).includes(literal), literal)
  }
})

test('formatting keeps named parameters and separate minus signs', () => {
  const sql = formatSQL('select - -1, :limit::int from t where id=:id')
  assert.match(sql, /- -1/)
  assert.match(sql, /:limit::int/)
  assert.match(sql, /id = :id/)
})

test('formatter and binding agree on dollar quotes and CR line comments', () => {
  for (const tag of ['$тег$', '$' + 'a'.repeat(90) + '$']) {
    const body = tag + ' select $1; ' + tag
    const source = 'select ' + body + ', -- $2\r$3'
    assert.ok(formatSQL(source).includes(body))
    assert.equal(positionalToNamed(source), source.replace('$3', ':p3'))
  }
})

test('positional parameters never alias explicit named parameters', () => {
  const text = positionalToNamed('select :p1, $1, $1, :_p1')
  const names = text.match(/:\w+/g)
  assert.equal(new Set(names).size, 3)
  assert.equal(names[1], names[2])
})

test('formatting preserves comment boundaries before cast and after a sign', () => {
  for (const source of ["select 1 -- note\n::int", "select - -- note\n2", "select 3 - - -1"]) {
    assert.deepEqual(lexemes(formatSQL(source)), lexemes(source))
  }
})

test('parameter labels retain the original positional and named spelling', () => {
  const labels = new Map()
  assert.equal(positionalToNamed('select :p1, $1, :name, $2', labels), 'select :p1, :_p1, :name, :p2')
  assert.deepEqual([...labels], [['_p1', '$1'], ['p2', '$2']])
})

function expectLayout(source, expected) {
  const formatted = formatSQL(source)
  assert.equal(formatted, expected.join('\n'))
  assert.deepEqual(lexemes(formatted), lexemes(source))
  assert.equal(formatSQL(formatted), formatted)
}

test('SELECT puts every column on a new line even for short lists and modifiers', () => {
  expectLayout("select region,count(*) as orders,sum(amount) as revenue from sales.orders where status='paid' group by region order by revenue desc;", [
    'select', '\tregion,', '\tcount(*) as orders,', '\tsum(amount) as revenue', 'from sales.orders',
    'where', "\tstatus = 'paid'", 'group by', '\tregion', 'order by', '\trevenue desc;',
  ])
  for (const modifier of ['all', 'distinct', 'distinct on (a, b)']) {
    expectLayout('select ' + modifier + ' a,b from t', ['select ' + modifier, '\ta,', '\tb', 'from t'])
  }
})

test('SQL style uses tabs and keeps function arguments and array elements inline', () => {
  expectLayout('SELECT A,coalesce(x,2),ARRAY[4,5,6] FROM "Some Table"', [
    'select', '\tA,', '\tcoalesce(x, 2),', '\tarray[4, 5, 6]', 'from "Some Table"',
  ])
  expectLayout("SELECT id,ts::date,  sum(n)   AS total, count(*) FROM x WHERE a BETWEEN 1 AND 2 AND b IS NOT DISTINCT FROM $1 GROUP BY id, ts::date HAVING sum(n)>3 ORDER BY total DESC LIMIT 10 OFFSET 1;", [
    'select', '\tid,', '\tts::date,', '\tsum(n) as total,', '\tcount(*)', 'from x',
    'where', '\ta between 1 and 2 and', '\tb is not distinct from $1', 'group by', '\tid,', '\tts::date',
    'having', '\tsum(n) > 3', 'order by', '\ttotal desc', 'limit', '\t10', 'offset', '\t1;',
  ])
})

test('SQL style formats short inserts and long conflict updates without alignment padding', () => {
  expectLayout('INSERT INTO t(a,b,c) VALUES($1,$2,$3),($4,$5,$6) ON CONFLICT(id) DO NOTHING;', [
    'insert into t (a, b, c)', 'values ($1, $2, $3), ($4, $5, $6)', 'on conflict (id) do nothing;',
  ])
  expectLayout('INSERT INTO s.t(id,a,b,c) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO UPDATE SET a=excluded.a,b=coalesce(excluded.b,0) WHERE t.id=:id RETURNING id,a', [
    'insert into s.t', '(', '\tid,', '\ta,', '\tb,', '\tc', ')', 'values', '(', '\t$1, $2, $3, $4', ')',
    'on conflict (id) do update', 'set', '\ta = excluded.a,', '\tb = coalesce(excluded.b, 0)', 'where', '\tt.id = :id', 'returning', '\tid,', '\ta',
  ])
})

test('SQL style keeps CTE names and separates locking from update statements', () => {
  expectLayout('WITH w_queue AS (SELECT id FROM tasks WHERE NOT locked ORDER BY ts LIMIT 1000 FOR UPDATE SKIP LOCKED), picked AS (UPDATE tasks SET locked=true WHERE id IN (SELECT id FROM w_queue) RETURNING id) SELECT id FROM picked;', [
    'with', '\tw_queue as', '\t(', '\t\tselect', '\t\t\tid', '\t\tfrom tasks', '\t\twhere', '\t\t\tnot locked', '\t\torder by', '\t\t\tts',
    '\t\tlimit', '\t\t\t1000', '\t\tfor update skip locked', '\t),', '\tpicked as', '\t(', '\t\tupdate tasks', '\t\tset', '\t\t\tlocked = true',
    '\t\twhere', '\t\t\tid in (', '\t\t\t\tselect', '\t\t\t\t\tid', '\t\t\t\tfrom w_queue', '\t\t\t)', '\t\treturning', '\t\t\tid', '\t)', 'select', '\tid', 'from picked;',
  ])
})

test('formatter preserves quoted bodies, comments, array bounds and independent statement scopes', () => {
  for (const sql of [...samples,
    'SELECT CASE WHEN x=1 AND y>1 THEN 0 ELSE 1 END, foo[1:3] FROM t WHERE (active OR enabled) AND score BETWEEN -3 AND +4',
    "select 'a  b',:Param::int,ARRAY[1,2,3], x from t -- note  \nwhere active; DELETE FROM t WHERE x IS NULL OR x=2",
    'WITH RECURSIVE q(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM q WHERE n<4) SELECT * FROM q',
    'select row_number() over(partition by t order by x) as n, count(*) filter(where x=2) from tbl',
    'select a, b, c, d from x left join y on x.id=y.id and x.a<>y.a where x.z is distinct from y.z',
  ]) {
    const out = formatSQL(sql)
    assert.deepEqual(lexemes(out), lexemes(sql))
    assert.equal(formatSQL(out), out)
  }
})

test('format ranges keep token boundaries including comments and dollar strings', () => {
  for (const doc of ["SELECT 'FROM T'", 'SELECT $$FROM T$$', 'SELECT -- FROM T\n1', 'SELECT /* FROM T */ 1', 'SELECT xFROM T']) {
    const at = doc.indexOf('FROM T')
    assert.equal(formatSQLRange(doc, at, at + 6), 'FROM T')
  }
  assert.equal(formatSQLRange('SELECT a,b FROM t', 6, 11), ' a, b ')
  expectLayout('SELECT * FROM t WHERE id=2 -- note\nAND x=3 OR y=2;', [
    'select', '\t*', 'from t', 'where', '\tid = 2 -- note', '\tand x = 3 or', '\ty = 2;',
  ])
})

test('continued E literals preserve quotes semicolons and parameter text', async () => {
  const { splitStatements } = await import('../src/sql-split.js')
  for (const gap of ['\n', ' \r\n\t', ' -- keep\n ']) {
    const literal = "E'a'" + gap + "'b\\'c;$1:d'"
    const sql = 'select ' + literal + ' as value'
    expectLayout(sql, ['select', '\t' + literal + ' as value'])
    assert.equal(positionalToNamed(sql), sql)
    assert.deepEqual(splitStatements(sql + '; select 2').map(item => item.text), [sql, 'select 2'])
  }
})
