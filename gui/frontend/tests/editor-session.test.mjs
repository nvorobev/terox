import { draftSQL, encodeWorkspace, decodeWorkspace } from '../src/workspace.js'
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { EditorState } from '@codemirror/state'
import { PostgreSQL, sql } from '@codemirror/lang-sql'
import { syntaxTree } from '@codemirror/language'
import { history, undoDepth, undo } from '@codemirror/commands'
import { appSource } from './app-source.mjs'

const source = appSource
function fn(name) {
  const start = source.indexOf(`function ${name}(`)
  assert.notEqual(start, -1)
  return source.slice(start, source.indexOf('\n}', start) + 2)
}

test('reopening a SQL editor retains selection, undo history and scroll position', () => {
  let editorState = EditorState.create({ doc: 'select 1;', extensions: [history()] })
  editorState = editorState.update({ changes: { from: 7, to: 8, insert: '42' }, selection: { anchor: 7, head: 9 } }).state
  const tab = { sql: editorState.doc.toString() }
  let mounted
  const context = vm.createContext({
    activeTab: () => tab,
    document: { querySelector: () => ({}) },
    editors: { sql: null, sqlTab: null }, editorAssists: () => [], scheduleDiagnostics() {}, goToTable: () => false,
    EditorView: class {
      constructor(options) { this.state = options.state; this.scrollDOM = {}; this.dom = { isConnected: true }; mounted = this }
    },
    requestAnimationFrame: callback => callback(),
  })
  vm.runInContext(['captureEditorSession', 'restoreEditorScroll', 'createSQLEditor'].map(fn).join('\n'), context)
  tab.editorSession = context.captureEditorSession({ state: editorState, scrollDOM: { scrollTop: 320, scrollLeft: 12 } })
  context.createSQLEditor()

  assert.equal(mounted.state, editorState)
  assert.equal(mounted.state.selection.main.from, 7)
  assert.equal(mounted.state.selection.main.to, 9)
  assert.equal(undoDepth(mounted.state), 1)
  assert.equal(mounted.scrollDOM.scrollTop, 320)
  assert.equal(mounted.scrollDOM.scrollLeft, 12)
  undo({ state: mounted.state, dispatch: transaction => { mounted.state = transaction.state } })
  assert.equal(mounted.state.doc.toString(), 'select 1;')
})

test('a new workspace starts empty and a saved user draft is restored verbatim', () => {
  for (const draft of [null, '', 'select customer_id from customers;']) {
    const state = { tabs: [], nextTabId: 1, selectedPositions: new Set(), boot: {} }
    const context = vm.createContext({ state, draftSQL, sessionStorage: { getItem: () => draft } })
    vm.runInContext(source.slice(source.indexOf('const DEFAULT_TAB_TITLE'), source.indexOf('\n', source.indexOf('const DEFAULT_TAB_TITLE'))) + '\n' + fn('nextTabTitle') + '\n' + fn('ensureQueryTabs'), context)
    context.ensureQueryTabs()
    assert.equal(state.tabs[0].sql, draft || '')
    assert.equal(state.tabs[0].title, 'Консоль 1')
  }
})

function draftEditor(initial) {
  const other = 'select current_database(), pg_sleep(2);'
  let stored = encodeWorkspace([{ id: 1, sql: initial }, { id: 2, sql: other }], 1)
  const restart = () => decodeWorkspace(stored, [])
  const state = { ...restart(), boot: {}, workspaceReady: true }
  const tab = state.tabs[0]
  const editor = { state: EditorState.create({ doc: initial }), scrollDOM: {} }
  let timer
  const context = vm.createContext({
    state, editors: { sql: editor, sqlTab: tab }, draftSQL, encodeWorkspace,
    stopWatch() {}, renderRunning() {}, updateResultProvenance() {},
    sessionStorage: { setItem() {} },
    localStorage: { setItem(key, value) { if (key === 'terox.workspace') stored = value } },
    clearTimeout() { timer = null }, setTimeout(fn) { timer = fn; return 1 },
  })
  vm.runInContext('let workspaceSaveTimer;\n' + ['captureEditorSession', 'persistWorkspace', 'scheduleWorkspaceSave', 'onSQLEditorUpdate'].map(fn).join('\n'), context)
  function edit(spec) {
    const transaction = editor.state.update(spec)
    editor.state = transaction.state
    context.onSQLEditorUpdate(tab, { state: editor.state, docChanged: transaction.docChanged, selectionSet: Boolean(transaction.selection) })
  }
  return { edit, restart, other, pending: () => Boolean(timer) }
}

test('native close before debounce does not restore a deleted SQL suffix', () => {
  const sql = 'select current_database() as db, id, title from accounts order by id;'
  const draft = draftEditor(sql + 'j')
  draft.edit({ selection: { anchor: sql.length + 1 } })
  assert.equal(draft.pending(), true)
  draft.edit({ changes: { from: sql.length, to: sql.length + 1 } })

  // Native quit can skip beforeunload. Read storage without running timers.
  const restored = draft.restart()
  assert.deepEqual(restored.tabs.map(t => t.sql), [sql, draft.other])
  assert.equal(restored.activeTabId, 1)
  assert.equal(restored.tabs[0].savedSelection.ranges[0].anchor, sql.length)
  assert.equal(draft.pending(), false)
})

test('immediate SQL drafts keep literal j and still exclude credentials', () => {
  const draft = draftEditor('')
  const sql = "select 'о'; -- keep ;j"
  draft.edit({ changes: { from: 0, insert: sql } })
  assert.equal(draft.restart().tabs[0].sql, sql)
  draft.edit({ changes: { from: 0, to: sql.length, insert: "alter role app password 'hidden'" } })
  assert.equal(draft.restart().tabs[0].sql, '')
})

test('keyboard layout correction applies to typed Cyrillic but not restored SQL', () => {
  const state = { boot: { autoKeymap: true } }
  const context = vm.createContext({ syntaxTree, state })
  vm.runInContext(['autoLayoutInput', 'convertKeyboardLayout'].map(fn).join('\n'), context)
  const view = {
    state: EditorState.create({ doc: 'select 1;', extensions: [sql({ dialect: PostgreSQL })] }),
    dispatch(spec) { this.state = this.state.update(spec).state },
  }
  assert.equal(context.autoLayoutInput(view, 9, 9, 'о'), true)
  assert.equal(view.state.doc.toString(), 'select 1;j')
  assert.equal(context.autoLayoutInput(view, 10, 10, 'я'), true)
  assert.equal(view.state.doc.toString(), 'select 1;jz')
  state.boot.autoKeymap = false
  assert.equal(context.autoLayoutInput(view, 9, 9, 'о'), false)
  for (const text of ['select 1;', 'select 1;j', 'select 1;о', 'select 1;z']) {
    assert.equal(draftEditor(text).restart().tabs[0].sql, text)
  }
})

test('closing the last query tab survives immediate native quit', () => {
  let stored = encodeWorkspace([{ id: 1, sql: 'select 1;j' }], 1)
  const context = vm.createContext({
    state: { boot: {}, workspaceReady: true, page: 'query', tabs: [], activeTabId: 0 },
    document: { querySelector: () => ({}) }, editors: {}, encodeWorkspace,
    captureFormDrafts() {}, queryView() {}, bindQueryView() {}, bindVerticalSplitter() {}, renderRunning() {},
    clearTimeout() {}, setTimeout() {}, localStorage: { setItem(_, value) { stored = value } },
  })
  vm.runInContext('let workspaceSaveTimer;\n' + ['renderContent', 'scheduleWorkspaceSave', 'persistWorkspace'].map(fn).join('\n'), context)
  context.renderContent()
  assert.deepEqual(decodeWorkspace(stored, []), { tabs: [], activeTabId: 0 })
})

test('restored SQL does not take focus from other controls', () => {
  const body = {}
  let modal, frame, focused = 0
  const document = { body, activeElement: body, querySelector: () => modal }
  const editor = { state: { doc: 'select 1;' }, dom: { isConnected: true }, focus() { focused++ } }
  const editors = { sql: editor }
  const context = vm.createContext({ editors, document, requestAnimationFrame(fn) { frame = fn } })
  vm.runInContext(fn('focusEmptyEditor'), context)
  context.focusEmptyEditor(editor)
  assert.equal(frame, undefined)
  editor.state.doc = ''
  for (const change of [
    () => { document.activeElement = {} },
    () => { modal = {} },
    () => { editors.sql = {} },
    () => { editor.state.doc = 'select 2;' },
    () => { editor.dom.isConnected = false },
  ]) {
    context.focusEmptyEditor(editor)
    change()
    frame()
    assert.equal(focused, 0)
    document.activeElement = body
    modal = null
    editors.sql = editor
    editor.state.doc = ''
    editor.dom.isConnected = true
  }
  context.focusEmptyEditor(editor)
  frame()
  assert.equal(focused, 1)
})

test('reload after invalid startup restores drafts without selecting a target', async () => {
  const state = { boot: null }
  const content = {}
  const context = vm.createContext({
    state, decodeWorkspace, document: { querySelector: () => content },
    escapeHTML: String, errorMessage: String, chooseInitialTarget() {},
    renderSidebar() {}, renderNotices() {}, renderTargetSummary() {}, renderContent() {},
    localStorage: { getItem: () => encodeWorkspace([{ id: 7, sql: 'select 42;' }], 7) },
    ReloadConfig: async () => ({ services: [], writeModeDefault: true }),
  })
  vm.runInContext('async ' + fn('loadWorkspace') + '\nasync ' + fn('reload'), context)
  await context.loadWorkspace(async () => { throw Error('invalid yaml') })
  assert.match(content.innerHTML, /invalid yaml/)
  assert.ok(!state.workspaceReady)
  await context.reload()
  assert.ok(state.workspaceReady)
  assert.equal(state.tabs[0].sql, 'select 42;')
  assert.equal(state.selectedPositions.size, 0)
  assert.equal(state.writeMode, false)
  assert.equal(state.nextTabId, 8)
})
