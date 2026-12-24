import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { displaySelector } from '../src/shard-selection.js'
import { appSource } from './app-source.mjs'

const source = appSource
const extract = (name) => {
  const start = source.search(new RegExp(`^(?:async )?function ${name}\\(`, 'm'))
  assert.notEqual(start, -1)
  return source.slice(start, source.indexOf('\n}', start) + 2)
}

test('object SQL quotes identifiers and literal filters without executing them', async () => {
  const opened = []
  let executions = 0
  const context = vm.createContext({
    openSQLTab: (...args) => opened.push(args), Execute: () => executions++, RunTool: () => executions++,
  })
  vm.runInContext(['qualifiedIdentifier','objectSQL','performObjectAction'].map(extract).join('\n'), context)
  await context.performObjectAction('rows', 'odd"schema', 'table; DROP TABLE x;')
  assert.equal(opened[0][0], 'SELECT * FROM "odd""schema"."table; DROP TABLE x;" LIMIT 100;')
  await context.performObjectAction('indexes', "it's", "a'b")
  assert.match(opened[1][0], /schemaname = 'it''s' AND tablename = 'a''b'/)
  assert.equal(executions, 0)
})

test('describe shows table metadata and never opens a data query', async () => {
  const shown = [], opened = []
  const context = vm.createContext({ showTableInfo: (...args) => shown.push(args), openSQLTab: (...args) => opened.push(args) })
  vm.runInContext(['qualifiedIdentifier','performObjectAction'].map(extract).join('\n'), context)
  await context.performObjectAction('describe', 'public', 'items')
  assert.deepEqual(shown, [['public', 'items']])
  assert.equal(opened.length, 0)
})

test('found shard action is invalidated by changing the active target or tab', () => {
  const opened = []
  const state = { service: 'items', storage: 'local', selector: '0..0', activeTabId: 1, foundTarget: {service: 'items', storage: 'local', selector: '0..0', tabId: 1} }
  const context = vm.createContext({ state, displaySelector, openSQLTab: (_, title) => opened.push(title) })
  vm.runInContext(['foundTargetIsCurrent','openFoundQuery'].map(extract).join('\n'), context)
  context.openFoundQuery()
  assert.deepEqual(opened, ['Консоль · 0'])
  state.activeTabId = 2
  context.openFoundQuery()
  state.activeTabId = 1; state.selector = 'shard_1'
  context.openFoundQuery()
  assert.deepEqual(opened, ['Консоль · 0'])
})
