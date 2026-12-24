import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { appSource } from './app-source.mjs'

const source = appSource
const groupsSource = source.slice(source.indexOf('const toolGroups ='), source.indexOf('\nconst app ='))
function extract(name) {
  const start = source.search(new RegExp(`^(?:async )?function ${name}\\(`, 'm'))
  assert.notEqual(start, -1)
  return source.slice(start, source.indexOf('\n}', start) + 2)
}

test('GUI action catalogue contains useful tools once, without terminal navigation or editor commands', () => {
  const context = vm.createContext({})
  vm.runInContext(`${groupsSource}\n${extract('guiActions')}`, context)
  const actions = context.guiActions()
  const ids = actions.map((action) => action.id)
  assert.equal(new Set(ids).size, ids.length)
  for (const name of ['use', 'c', 'shard', 'shards', 'l', 'editor', 'e', 'quit', 'help', 'g', 'gx', 'grep', 'export', 'x']) {
    assert.equal(actions.some((action) => action.id === name || action.id === `tool:${name}`), false, name)
  }
  assert.equal(actions.filter((action) => action.aliases.includes('find') || action.aliases.includes('locate')).length, 1)
  assert.equal(actions.filter((action) => action.aliases.includes('statements') || action.aliases.includes('workload')).length, 1)
  assert.ok(actions.some((action) => action.id === 'settings'))
})

test('opening plan action carries selected SQL to its form and never executes a database command', () => {
  let focused = false
  let executions = 0
  const state = { page: 'query', formDrafts: {} }
  const input = { focus() { focused = true } }
  const card = { querySelector: () => input, scrollIntoView() {} }
  const context = vm.createContext({
    state,
    editors: { sql: { state: { selection: { main: { empty: false, from: 0, to: 9 } }, sliceDoc: () => 'select 7;', doc: { toString: () => 'select 7; select 8;' } } } },
    activeTab: () => ({ sql: 'select 7; select 8;' }),
    captureFormDrafts() {}, stopWatch() {}, renderContent() {},
    document: { querySelectorAll: () => [], querySelector: () => card },
    requestAnimationFrame(callback) { callback() },
    Execute() { executions++ }, RunTool() { executions++ },
  })
  vm.runInContext(`${groupsSource}\n${extract('guiActions')}\n${extract('activateGUIAction')}`, context)
  context.activateGUIAction('tool:explain')
  assert.equal(state.page, 'tools')
  assert.equal(state.toolGroup, 'plans')
  assert.equal(state.formDrafts['tool:explain'], 'select 7;')
  assert.equal(focused, true)
  assert.equal(executions, 0)
})
