import test from 'node:test'
import assert from 'node:assert/strict'
import { check } from './check-regressions.mjs'

test('journal requires every listed Go and Node test to pass', () => {
  const row = '| A1.1 | case | `TestLiveExample/part`<br>`example` |'
  const go = '{"Test":"TestLiveExample/part","Action":"pass"}'
  const tap = 'ok 1 - example'
  assert.deepEqual(check(row, go, tap, [1]), { go: 1, live: 1, js: 1, scenarios: 1 })
  for (const broken of ['', row + '\n' + row, row.replace('example', 'renamed')]) {
    assert.throws(() => check(broken, go, tap, [1]))
  }
  assert.throws(() => check(row, go.replace('pass', 'skip'), tap, [1]))
  assert.throws(() => check(row, go, tap + ' # SKIP', [1]))
  assert.throws(() => check(row, go, 'not ' + tap, [1]))
})
