// Exercise main() as a real process: Go tests of Query alone cannot see os.Exit.
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { formatSQL } from '../gui/frontend/src/sql-format.js'

const work = process.argv[2]
const config = join(work, 'client.yaml')
writeFileSync(config, `services:
  smoke:
    storages:
      local:
        host_template: localhost
        db_template: shard_{p}
        port: 55432
        user: postgres
        sslmode: disable
        count: 3
`, { flag: 'wx' })

function run(status, ...args) {
  const result = spawnSync(join(work, 'terox'), ['-c', config, ...args], { encoding: 'utf8', timeout: 20000 })
  assert.ifError(result.error)
  assert.equal(result.status, status, result.stderr)
  return result
}

const target = 'smoke/local/all'
const query = (status, sql) => JSON.parse(run(status, 'query', '-t', target, '--format', 'envelope', sql).stdout)
assert.equal(query(0, 'select 1').row_count, 3)
// Check the editor transformation against PostgreSQL, not just its tokenizer.
for (const sql of [
  "select region,count(*) as orders,sum(amount) as revenue from (values ('A',12,'paid'),('A',20,'paid'),('B',5,'paid')) as sales(region,amount,status) where status='paid' group by region order by revenue desc;",
  "select 'first'\n'second', - -1, 'a  \n\n\nb'",
  "WITH w_queue AS (SELECT id,status FROM items.users WHERE id BETWEEN 1 AND 3 AND status IS NOT NULL ORDER BY id LIMIT 2) SELECT id,status,id::text AS label,ARRAY[id,id+1] AS pair FROM w_queue ORDER BY id",
  "SELECT status,COUNT(*) AS n FROM items.users WHERE (id=1 OR id=2) AND status='a' GROUP BY status HAVING count(*)>1 ORDER BY n",
  "SELECT CASE WHEN x=1 AND x<>0 THEN 'ok' ELSE 'other' END AS result FROM generate_series(1,2) AS x ORDER BY x",
  "select $тег$ select $1; $тег$, -- next\r42",
]) {
  const before = query(0, sql), after = query(0, formatSQL(sql))
  assert.deepEqual(after.columns, before.columns)
  assert.deepEqual(after.rows, before.rows)
}
// Compare writes in separate transactions. No table or data survives the session.
const mutations = `INSERT INTO fmt(id,a,b,c) VALUES(1,2,3,4),(2,3,4,5);
INSERT INTO fmt(id,a,b,c) VALUES(1,7,8,9) ON CONFLICT(id) DO UPDATE SET a=excluded.a,b=excluded.b WHERE fmt.c=4 RETURNING id,a,b,c;
WITH w_queue AS (SELECT id FROM fmt WHERE id>0 ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE fmt SET c=12 WHERE id IN (SELECT id FROM w_queue) RETURNING id,c;
DELETE FROM fmt WHERE id=2 RETURNING id;
SELECT * FROM fmt ORDER BY id;`
function runTransaction(sql) {
  const result = spawnSync('psql', ['-X', '-v', 'ON_ERROR_STOP=1', '-At', '-h', 'localhost', '-p', '55432', '-U', 'postgres', '-d', 'shard_0'], {
    input: `begin; create temp table fmt(id int primary key, a int, b int, c int);\n` + sql + '\nrollback;',
    encoding: 'utf8', timeout: 20000,
  })
  assert.ifError(result.error)
  assert.equal(result.status, 0, result.stderr)
  return result.stdout
}
const formatted = formatSQL(mutations)
assert.notEqual(formatted, mutations)
assert.equal(runTransaction(formatted), runTransaction(mutations))
assert.equal(query(0, 'select from generate_series(1,2)').row_count, 6)
const first = JSON.parse(run(0, 'query', '-t', target, '--format', 'envelope', '--mode', 'first-success',
  "select generate_series(1, case when current_database()='shard_0' then 100001 else 1 end)").stdout)
assert.equal(first.shards.truncated, 1)
assert.equal(first.row_count, 1)
assert.equal(first.rows[0][0], 'shard_1')
assert.match(run(1, 'query', '-t', target, '--mode', 'per-shard', '--order-by', 'v', 'select 1 as v').stderr, /order-by/)
const partial = query(2, "select 1 / (current_database() <> 'shard_1')::int")
assert.equal(partial.shards.failed, 1)
assert.equal(partial.row_count, 2)
assert.equal(query(1, 'select 1/0').shards.failed, 3)
assert.equal(JSON.parse(run(0, 'plan', '-t', target, 'select 1').stdout).shard, 'shard_0')
const migration = join(work, 'empty.sql')
writeFileSync(migration, '-- nothing to do', { flag: 'wx' })
assert.match(run(1, 'migrate', '-t', target, migration).stderr, /empty/)
console.log('CLI: exit codes 0, 1, 2; plan, offline migration preview, formatter, first-success and zero-column rows OK')
