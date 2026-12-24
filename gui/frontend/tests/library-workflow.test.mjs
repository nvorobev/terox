import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { appSource } from './app-source.mjs'

const source = appSource
function extract(name) {
  const start = source.search(new RegExp(`^(?:async )?function ${name}\\(`, 'm'))
  assert.notEqual(start, -1)
  return source.slice(start, source.indexOf('\n}', start) + 2)
}

test('filtering history opens the matching original query, not the filtered list index', () => {
  const opened = []
  const historyNode = {
    innerHTML: '',
    buttons: [],
    querySelectorAll() {
      this.buttons = [...this.innerHTML.matchAll(/data-open-history="(\d+)"/g)].map((match) => ({
        dataset: { openHistory: match[1] },
        addEventListener(type, handler) { this.click = handler },
      }))
      return this.buttons
    },
  }
  const context = vm.createContext({
    state: {
      savedQueries: [], savedQueryFilter: '', libraryError: '',
      history: ['select * from users;', 'select * from items;', 'select * from archive;'],
      historyFilter: 'ITEMS',
    },
    document: { querySelector: (selector) => selector === '#history-list' ? historyNode : null },
    escapeHTML: String,
    queryTitle: String,
    openSQLTab(sql) { opened.push(sql) },
  })
  vm.runInContext(extract('renderLibraryLists'), context)
  context.renderLibraryLists()
  assert.equal(historyNode.buttons.length, 1)
  historyNode.buttons[0].click()
  assert.deepEqual(opened, ['select * from items;'])
})

test('late history from the previous service cannot replace the current service history', async () => {
  const pending = new Map()
  let renders = 0
  const state = { service: 'items', libraryLoadSequence: 0, savedQueries: [], history: [], libraryError: '' }
  const context = vm.createContext({
    state,
    SavedQueries: async () => [],
    History(service) { return new Promise((resolve) => pending.set(service, resolve)) },
    renderLibraryLists() { renders++ },
    errorMessage: String,
  })
  vm.runInContext(extract('loadLibrary'), context)
  const first = context.loadLibrary()
  state.service = 'archive'
  const second = context.loadLibrary()
  pending.get('archive')(['select * from archive;'])
  await second
  pending.get('items')(['select * from items;'])
  await first
  assert.deepEqual(state.history, ['select * from archive;'])
  assert.equal(renders, 1)
})
