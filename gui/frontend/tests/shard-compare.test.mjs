import test from 'node:test'
import assert from 'node:assert/strict'
import { compareShards, differsFromMajority } from '../src/shard-compare.js'

test('a single-shard or provenance-free result has nothing to compare', () => {
  assert.equal(compareShards(['id'], [['1']]), null)
  assert.equal(compareShards(['shard', 'id'], [['shard_0', '1']]), null)
})

test('one row per shard gives totals and marks the shard that differs', () => {
  const result = compareShards(['shard', 'count', 'version'], [['shard_0', '10', 'v2'], ['shard_1', '5', 'v2'], ['shard_2', '9007199254740993', 'v1']])
  assert.equal(result.singleRow, true)
  assert.deepEqual(result.totals, ['9007199254741008', null])
  assert.deepEqual(result.differing, [true, true])
  assert.equal(differsFromMajority(result, result.shards[2], 1), true)
  assert.equal(differsFromMajority(result, result.shards[0], 1), false)
})

test('identical row sets form one variant regardless of row order; empty shards count', () => {
  const rows = [['shard_0/db', 'a'], ['shard_0/db', 'b'], ['shard_1/db', 'b'], ['shard_1/db', 'a']]
  const same = compareShards(['shard', 'name'], rows)
  assert.equal(same.variants.length, 1)
  const withEmpty = compareShards(['shard', 'name'], rows, [{ label: 'shard_0', state: 'ok' }, { label: 'shard_2', state: 'ok' }, { label: 'shard_3', state: 'error' }])
  assert.equal(withEmpty.shards.length, 3)
  assert.equal(withEmpty.variants.length, 2)
  assert.deepEqual(withEmpty.variants[1].labels, ['shard_2'])
})

test('sums below one millionth remain exact', () => {
  const result = compareShards(['shard','v'], [['a','0.0000001'],['b','0.0000002']])
  assert.equal(result.totals[0], '0.0000003')
})

import { diffResults } from '../src/result-diff.js'
import { gridHTML } from '../src/result-grid.js'

test('array dimensions and SQL NULL markers participate in comparison, not export', () => {
  const columns = ['_terox_shard_', 'shard', '_terox_shard']
  for (const [cell, left, right] of [['[null]', '[1:1] SQL NULL: 1', '[1:1]'], ['[1]', '[0:0]', '[1:1]']]) {
    const rows = [['a', '1', cell], ['b', '1', cell]]
    const arrayInfo = { 0: { 2: left }, 1: { 2: right } }
    const result = compareShards(columns, rows, [], arrayInfo)
    assert.equal(result.variants.length, 2)
    assert.deepEqual(result.differing, [false, true])
    assert.equal(rows[0][2], cell)
    const changes = diffResults({ columns, rows, arrayInfo }, { columns, rows, arrayInfo: { ...arrayInfo, 0: { 2: right } } })
    assert.deepEqual(changes.changed[0].cells, [2])
  }
})

test('pinned result with a missing column cannot equal a projected NULL', () => {
  const result = { columns: ['shard', 'id', 'extra'], rows: [['a', '1', null], ['b', '1', null]] }
  const drift = { ...result, schemaMismatch: true }
  assert.equal(diffResults(drift, result).schemaMismatch, true)
  assert.equal(diffResults(result, drift).comparable, false)
})

test('table paging indicates per-shard order, not global order', () => {
  const view = { perShard: true, widths: {}, sort: { column: 0, direction: 1 } }
  const html = gridHTML(['id'], [[1],[100],[1],[101]], view, String)
  assert.match(html, /↑ по шардам/)
  assert.doesNotMatch(html, /aria-sort="ascending"/)
  assert.match(gridHTML(['id'], [[1],[100]], { ...view, perShard: false }, String), /aria-sort="ascending"/)
})

test('binary values, nested arrays and text boundaries retain separate variants', () => {
  for (const [left, right] of [['\\xff', '\\xfe'], ['[[1,2],[3,4]]', '[1,2,3,4]'], ['["a b","c"]', '["a","b c"]']]) {
    const result = compareShards(['shard', 'v'], [['a', left], ['b', right]])
    assert.equal(result.variants.length, 2)
  }
})

test('pinned results include PostgreSQL OID and typmod even without rows', async () => {
  const { diffResults } = await import('../src/result-diff.js')
  const result = (type, rows) => ({ columnTypes: [type], columns: ['v'], rows })
  for (const rows of [[['1']], []]) {
    assert.equal(diffResults(result('23:-1', rows), result('25:-1', rows)).typeMismatch, true)
    assert.equal(diffResults(result('1043:8', rows), result('1043:9', rows)).typeMismatch, true)
    assert.equal(diffResults(result('23:-1', rows), result('23:-1', rows)).comparable, true)
  }
})

test('numeric-looking text is not summed as a shard count', () => {
  const result = compareShards(['shard', 'code', 'n'], [['a', '001', '2'], ['b', '001', '3']], [], null, ['0:0', '25:-1', '23:-1'])
  assert.deepEqual(result.totals, [null, '5'])
})

test('timestamp comparison and pinned results compare instants, not server zones', () => {
  const a = '2024-01-01 06:45:00.000001+05:45', b = '2024-01-01 01:00:00.000001+00:00'
  const columns = ['shard', 'ts'], columnTypes = ['0:0', '1184:-1']
  const rows = [['s0', a], ['s1', b]]
  assert.equal(compareShards(columns, rows, [], {}, columnTypes).variants.length, 1)
  assert.equal(compareShards(columns, rows, [], {}, ['0:0','25:-1']).variants.length, 2)
  const pinned = value => ({ columns, columnTypes, rows: [['s0', value]] })
  assert.equal(diffResults(pinned(a), pinned(b)).changed.length, 0)
})

test('no arbitrary outliers on tied shards, totals retain exponential values', () => {
  const comparison = compareShards(['shard', 'n'], [['a','1e-07'], ['b','2e-07']], [], {}, ['0:0','701:-1'])
  assert.deepEqual(comparison.totals, ['0.0000003'])
  assert.equal(comparison.majority[0], null)
  assert.ok(comparison.shards.every(shard => !differsFromMajority(comparison, shard, 0)))
  const split = compareShards(['shard', 'n'], [['a','1'], ['b','1'], ['c','2'], ['d','3']])
  assert.equal(split.majority[0], null)
})

test('JSONB comparison preserves the numeric representation returned by PostgreSQL', () => {
  const compared = compareShards(['shard', 'j'], [['a', '1.0'], ['b', '1.00']], [], {}, ['0:0', '3802:-1'])
  assert.equal(compared.variants.length, 2)
  assert.equal(compared.majority[0], null)
})

test('physical shard column is data in a single-shard result', () => {
  const single = value => ({ columns: ['shard','v'], rows: [['x',value]], shards: [{label:'one'}] })
  const diff = diffResults(single('old'), single('new'))
  assert.equal(diff.keyLength, 1)
  assert.deepEqual(diff.changed.map(row => row.cells), [[1]])
  assert.equal(compareShards(['shard','v'], [['a','1'],['b','2']], single('x').shards), null)
})

test('a slash in a label must not hide an empty shard', () => {
  const statuses = ['a','a/b'].map(label => ({ label, database: label, state:'ok' }))
  const compared = compareShards(['shard','id'], [['a/b','1']], statuses)
  assert.equal(compared?.shards.length, 2)
  assert.equal(compared.shards.find(s => s.label === 'a').rows, 0)
})

test('equal instants spanning a five digit year compare equal', () => {
  const rows = [['a','9999-12-31 23:00:00-01:00'], ['b','10000-01-01 00:00:00+00:00']]
  assert.equal(compareShards(['shard','ts'], rows, [], {}, ['0:0','1184:-1']).variants.length, 1)
})

test('write status rows are not compared as shard data', () => {
  const columns = ['shard', 'database', 'status', 'affected', 'duration_ms', 'error']
  const rows = [['a', 'db1', 'ok', '1', '7', ''], ['b', 'db2', 'ok', '1', '9', '']]
  const statuses = [{ label: 'a', state: 'ok' }, { label: 'b', state: 'ok' }]
  assert.equal(compareShards(columns, rows, statuses, null, null, true), null)
  assert.equal(compareShards(columns, rows, statuses, null, ['0:0', '25:-1'], false).variants.length, 2)
})
