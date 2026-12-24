import vm from 'node:vm'
import test from 'node:test'
import assert from 'node:assert/strict'
import { lineDiff } from '../src/line-diff.js'
import { diffResults } from '../src/result-diff.js'
import { selectionStats } from '../src/grid-model.js'
import { positionalToNamed } from '../src/sql-format.js'

test('line diff marks what an outlier shard has and lacks', () => {
  const diff = lineDiff('a\nb\nc', 'a\nc\nd')
  assert.deepEqual(diff.map((line) => `${line.kind}:${line.text}`), ['same:a', 'removed:b', 'same:c', 'added:d'])
})

test('a pinned result is compared by key when the first column identifies rows', () => {
  const before = { columns: ['shard', 'id', 'status'], rows: [['shard_0', '1', 'new'], ['shard_0', '2', 'new'], ['shard_1', '1', 'done']] }
  const after = { columns: ['shard', 'id', 'status'], rows: [['shard_0', '1', 'paid'], ['shard_1', '1', 'done'], ['shard_1', '7', 'new']] }
  const diff = diffResults(before, after)
  assert.equal(diff.keyed, true)
  assert.deepEqual(diff.added, [['shard_1', '7', 'new']])
  assert.deepEqual(diff.removed, [['shard_0', '2', 'new']])
  assert.equal(diff.changed.length, 1)
  assert.deepEqual(diff.changed[0].cells, [2])
})

test('without a unique key rows are compared as a multiset; other columns are not comparable', () => {
  const diff = diffResults({ columns: ['n'], rows: [['1'], ['1'], ['2']] }, { columns: ['n'], rows: [['1'], ['2'], ['2']] })
  assert.equal(diff.keyed, false)
  assert.deepEqual(diff.added, [['2']])
  assert.deepEqual(diff.removed, [['1']])
  assert.equal(diffResults({ columns: ['a'], rows: [] }, { columns: ['b'], rows: [] }).comparable, false)
})

test('selected cells give count, exact integer sum, average, min and max', () => {
  const rows = [['shard_0', '9007199254740993', 'x'], ['shard_1', '7', null], ['shard_2', '-1', '2.5']]
  const stats = selectionStats(rows, { anchor: { row: 0, col: 1 }, end: { row: 2, col: 2 } })
  assert.deepEqual(stats, { cells: 6, numeric: 4, sum: '9007199254741001.5', avg: '2251799813685250.375', min: '-1', max: '9007199254740993' })
  const ints = selectionStats(rows, { anchor: { row: 0, col: 1 }, end: { row: 2, col: 1 } })
  assert.equal(ints.sum, '9007199254740999', 'integers are summed exactly')
  assert.deepEqual(selectionStats(rows, { anchor: { row: 0, col: 2 }, end: { row: 0, col: 2 } }), { cells: 1, numeric: 0 })
  assert.equal(selectionStats([['0.10'], ['0.20']], { anchor: { row: 0, col: 0 }, end: { row: 1, col: 0 } }).sum, '0.3', 'no 0.30000000000000004')
})

test('$n parameters become :pn outside strings and comments only', () => {
  assert.equal(positionalToNamed("select $1::int, '$2', $$ $3 $$ -- $4\nfrom t where id = $2"), "select :p1::int, '$2', $$ $3 $$ -- $4\nfrom t where id = :p2")
})

test('large DDL diff bounds the matrix and preserves both originals', () => {
  let cells = 0
  const compare = vm.runInNewContext('(' + lineDiff.toString() + ')', {
    Uint32Array: class extends Uint32Array {
      constructor(size) {
        cells += size
        assert.ok(cells <= 4_000_000, 'quadratic allocation for DDL')
        super(size)
      }
    },
  })
  const lines = Array.from({ length: 4000 }, (_, i) => 'column_' + i)
  for (const changed of [lines.map((s, i) => i === 1000 ? 'replaced' : s), lines.map(s => 'new_' + s)]) {
    cells = 0
    const diff = compare(lines.join('\n'), changed.join('\n'))
    assert.equal(diff.filter(x => x.kind !== 'added').map(x => x.text).join('\n'), lines.join('\n'))
    assert.equal(diff.filter(x => x.kind !== 'removed').map(x => x.text).join('\n'), changed.join('\n'))
    if (changed[0] === lines[0]) assert.equal(diff.filter(x => x.kind === 'same').length, 3999)
  }
})
