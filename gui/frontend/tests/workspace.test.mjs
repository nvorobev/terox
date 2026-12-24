import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { draftSQL, encodeWorkspace, decodeWorkspace } from '../src/workspace.js'
import { appSource } from './app-source.mjs'

const services = [{ name: 'items', storages: [{ name: 'local', count: 3 }] }]
test('workspace restores drafts and target but never restores write permission or results', () => {
  const saved = encodeWorkspace([{ id: 7, title: 'draft', sql: 'select 1;', service: 'items', storage: 'local', positions: [1], writeMode: true, response: { rows: [1] } }], 7)
  const restored = decodeWorkspace(saved, services)
  assert.equal(restored.activeTabId, 7)
  assert.equal(restored.tabs[0].sql, 'select 1;')
  assert.deepEqual(restored.tabs[0].positions, [1])
  assert.equal(restored.tabs[0].writeMode, false)
  assert.equal(restored.tabs[0].response, null)
  assert.equal(saved.includes('response'), false)
})
test('removed connections retain SQL without silently switching to another target', () => {
  const saved = encodeWorkspace([{ id: 2, sql: 'my draft', service: 'removed', storage: 'prod', positions: [0] }], 2)
  const tab = decodeWorkspace(saved, services).tabs[0]
  assert.equal(tab.sql, 'my draft')
  assert.equal(tab.service, '')
  assert.deepEqual(tab.positions, [])
})
test('invalid workspace is ignored and invalid shard numbers are dropped', () => {
  assert.equal(decodeWorkspace('broken', services), null)
  const saved = encodeWorkspace([{ id: 1, sql: '', service: 'items', storage: 'local', positions: [-1, 0, 99, 0, 0] }], 20)
  const restored = decodeWorkspace(saved, services)
  assert.equal(restored.activeTabId, 1)
  assert.deepEqual(restored.tabs[0].positions, [0])
})

test('closing the startup error screen does not overwrite the previous workspace', () => {
  const source = appSource
  const start = source.indexOf('function persistWorkspace(')
  const persist = source.slice(start, source.indexOf('\n}', start) + 2)
  const previous = encodeWorkspace([{ id: 1, sql: 'important unsaved draft', positions: [] }], 1)
  const run = (state) => {
    let stored = previous
    const context = vm.createContext({ state, editors: { sql: null }, localStorage: { setItem: (_, value) => { stored = value } }, encodeWorkspace })
    vm.runInContext(persist, context)
    context.persistWorkspace()
    return stored
  }
  for (const state of [{ boot: null, tabs: [] }, { boot: {}, tabs: [] }]) assert.equal(run(state), previous)
  // Once startup is done, closing every tab is saved as an empty workspace.
  const empty = run({ boot: {}, tabs: [], workspaceReady: true })
  assert.deepEqual(decodeWorkspace(empty, services), { tabs: [], activeTabId: 0 })
})

test('automatic workspace and session drafts exclude credential statements', () => {
  for (const sql of ["alter role app password 'hunter2'", "CREATE USER a PASSWORD 'hunter2'", "select 'secret hunter2'"]) {
    assert.equal(draftSQL(sql), '')
    const saved = encodeWorkspace([{ id: 1, title: sql, sql, table: { where: sql } }], 1)
    assert.equal(saved.includes('hunter2'), false)
  }
  assert.equal(draftSQL('select 1'), 'select 1')
})

test('invalid saved batch never becomes a request for all remaining shards', () => {
  for (const batch of ['', -1, 0.1, null, 'x']) {
    const saved = encodeWorkspace([{ id: 1, sql: 'select 1', migration: { batch } }], 1)
    assert.equal(decodeWorkspace(saved, services).tabs[0].migration.batch, '')
  }
  for (const batch of [0, 3, '4']) {
    const saved = encodeWorkspace([{ id: 1, sql: 'select 1', migration: { batch } }], 1)
    assert.equal(decodeWorkspace(saved, services).tabs[0].migration.batch, Number(batch))
  }
})

test('workspace keeps automatic and manually renamed console titles distinct', () => {
  const saved = encodeWorkspace([{ id: 1, title: 'select :n', sql: 'select :n', autoTitle: true }, { id: 2, title: 'SQL 5', sql: 'select 2', autoTitle: false }], 1)
  assert.deepEqual(decodeWorkspace(saved, services).tabs.map(t => t.autoTitle), [true, false])
})
