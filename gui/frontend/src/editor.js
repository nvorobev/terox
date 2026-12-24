// Terox Desktop — editor. Generated from the former single main.js; see README.
import { displaySelector } from './shard-selection.js'
import { draftSQL } from './workspace.js'
import { splitStatements, statementAt } from './sql-split.js'
import { formatSQLRange } from './sql-format.js'
import { EditorState, EditorSelection } from '@codemirror/state'
import { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, drawSelection, dropCursor, rectangularSelection, crosshairCursor, placeholder } from '@codemirror/view'
import { history, indentWithTab, defaultKeymap, historyKeymap } from '@codemirror/commands'
import { autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap } from '@codemirror/autocomplete'
import { sql, PostgreSQL } from '@codemirror/lang-sql'
import { highlightSelectionMatches, searchKeymap } from '@codemirror/search'
import { syntaxHighlighting, indentOnInput, bracketMatching, syntaxTree } from '@codemirror/language'
import { classHighlighter } from '@lezer/highlight'
import { CancelQuery, CompleteSQL, Execute, ImpactPreview, Notify, PlanQuery, RunTool, Shards } from '../wailsjs/go/main/App'
import { editorAssists, goToTable, joinCompletion, scheduleDiagnostics } from './assist.js'
import { confirmWrite, loadHealth, loadShardSets, renderContext, renderSidebar, renderTargetSummary, syncSelectorFromTree, syncWriteLeases } from './connections.js'
import { bindMigrationBar, loadStages, migrationActive, migrationBarHTML, previewMigration, renderMigrationRunning, toggleMigrationMode } from './migration.js'
import { showSaveQueryDialog } from './pages.js'
import { bindParams } from './params.js'
import { explainCurrent } from './plan.js'
import { renderResult, toBlocks, updateResultProvenance } from './results.js'
import { renderContent, restoreEditorScroll, scheduleWorkspaceSave } from './shell.js'
import { activeTab, editors, executionTarget, operationOf, request, state } from './state.js'
import { invalidateCatalog, qualifiedIdentifier, renderCatalogStatus, warmCatalog } from './structure.js'
import { bindTableToolbar, tableToolbarHTML } from './tableview.js'
import { errorMessage, escapeHTML, humanError, icon, plural, queryTitle, stripANSI } from './ui.js'

function queryView() {
  if (!state.tabs.length) return emptyQueryView()
  const isTable = Boolean(activeTab()?.table)
  const migrating = !isTable && migrationActive()
  const tabProd = (tab) => Boolean(state.boot?.services?.find((item) => item.name === tab.service)?.storages?.find((item) => item.name === tab.storage)?.prod)
  return `
    <div class="query-layout">
      <section class="editor-card">
        <div class="editor-tabs">${state.tabs.map((tab) => `<button class="editor-tab ${tab.id === state.activeTabId ? 'active' : ''}" data-tab-id="${tab.id}" title="${escapeHTML(tabContextLabel(tab))} · двойной клик по названию — переименовать"><span class="tab-db ${tabProd(tab) ? 'prod' : ''} ${tab.storage ? '' : 'idle'}"></span><b>${escapeHTML(tab.title)}</b><small>${escapeHTML(tabTargetLabel(tab))}</small><i data-close-tab="${tab.id}" title="Закрыть вкладку · ⌘W">${icon('close')}</i></button>`).join('')}<button class="new-tab" id="new-tab" title="Новый SQL-редактор · ⌘T">${icon('plus')}</button>${state.closedTabs.length ? `<button class="new-tab" id="restore-tab" title="Восстановить закрытую вкладку · ⌘ ⇧ T" aria-label="Восстановить закрытую вкладку">${icon('undo')}</button>` : ''}</div>
        <div class="editor-toolbar">
          ${isTable ? `<button class="tool-button local-stop hidden" id="stop-query"></button>` : `
          ${migrating ? `<button class="run" id="apply-migration" title="Применить следующий этап раскатки на шардах из строки этапов"></button>
          <button class="tool-button" id="preview-migration" title="Dry-run: текст, таймауты и этапы без выполнения · ⌘↵">${icon('search')}<span>Проверить план</span><kbd>⌘↵</kbd></button>` : `<button class="run" id="run" title="F5 — выполнить выделенный SQL или весь текст"></button>
          <button class="tool-button" id="run-all" title="Выполнить все запросы вкладки по очереди · ⇧⌘↵">${icon('play')}<span>Все</span></button>`}
          <button class="tool-button local-stop hidden" id="stop-query"></button>
          <span class="toolbar-sep"></span>
          ${migrating ? '' : `<button class="tool-button" id="watch" title="Повторять запрос с заданным интервалом"></button>
          <button class="tool-button" id="save-query" title="Сохранить запрос · ⌘S">${icon('save')}<span>Сохранить</span></button>
          <button class="tool-button" id="explain" title="План запроса под курсором с разбором проблем — без выполнения · ⌘E">${icon('plan')}<span>План</span></button>`}
          <button class="tool-button" id="format-sql" title="Отформатировать выделение или весь текст · ⌥⇧F">${icon('format')}<span>Формат</span></button>
          <button class="tool-button ${migrating ? 'active-mode' : ''}" id="migration-mode" title="${migrating ? 'Выйти из режима миграции' : 'Режим миграции: весь текст вкладки применяется на выбранных шардах по этапам, с журналом и продолжением'}">${icon('migration')}<span>${migrating ? 'Режим миграции' : 'Миграция'}</span></button>`}
          <span class="spacer"></span>
          <span id="query-meta" class="query-meta"></span>
          <span id="catalog-state" class="catalog-state">каталог загружается…</span>
        </div>
        ${migrating ? migrationBarHTML(activeTab()) : ''}
        <div class="progress-track hidden" id="progress-track"><div id="progress-bar"></div></div>
        ${activeTab()?.table ? tableToolbarHTML(activeTab()) : '<div class="editor-wrap"><div id="sql-editor"></div></div>'}
        <form class="quick-bar ${migrating || activeTab()?.table ? 'hidden' : ''}" id="quick-bar" title="Поиск записи по шардам и подсчёт строк — те же \\find и \\count, что в CLI">
          <span class="quick-label">${icon('search')}<span>Быстро</span></span>
          <input id="quick-table" list="quick-tables" placeholder="schema.table" value="${escapeHTML(state.quick.table)}" aria-label="Таблица" spellcheck="false" autocomplete="off"/>
          <datalist id="quick-tables"></datalist>
          <input id="quick-where" placeholder="id или условие: 123 · item_id = 123 · status = 1" value="${escapeHTML(state.quick.where)}" aria-label="ID или условие" spellcheck="false" autocomplete="off"/>
          <button type="submit" class="tool-button" id="quick-find" title="Найти, на каких шардах есть запись · Enter">Найти шард</button>
          <button type="button" class="tool-button" id="quick-count" title="Посчитать строки по шардам и общий итог · ⇧Enter">Посчитать</button>
        </form>
      </section>
      <div class="horizontal-splitter" data-splitter title="Перетащите, чтобы изменить высоту панелей"></div>
      <section class="result-card" id="result-card">
        <div class="empty-state">
          <div class="empty-glyph">⌁</div>
          <strong>Результат появится здесь</strong>
          <span>Запрос выполнится на выбранных шардах параллельно и останется ограничен таймаутами Terox.</span>
        </div>
      </section>
    </div>`
}

function openSQLTab(sqlText, title = nextTabTitle(), savedSource = null) {
  const id = state.nextTabId++
  state.tabs.push({ id, title, savedSource, sql: sqlText, service: state.service, storage: state.storage, selector: state.selector, positions: [...state.selectedPositions], writeMode: false, response: null, error: '' })
  state.page = 'query'
  document.querySelectorAll('[data-page]').forEach((item) => item.classList.toggle('active', item.dataset.page === 'query'))
  activateQueryTab(id)
}

// All tabs closed: no editor, just a way to start again.
function emptyQueryView() {
  return `<div class="no-tabs">
    <div class="empty-state">
      <div class="empty-glyph">${icon('query')}</div>
      <strong>Нет открытых вкладок</strong>
      <span>Откройте новый запрос или выберите подключение слева — вкладка откроется сама.</span>
      <div class="no-tabs-actions"><button class="run" id="new-tab">${icon('plus')}<span>Новый запрос</span><kbd>⌘T</kbd></button>${state.closedTabs.length ? `<button class="secondary" id="restore-tab">${icon('undo')}<span>Вернуть закрытую</span><kbd>⌘⇧T</kbd></button>` : ''}</div>
    </div>
  </div>`
}

function bindQueryView() {
  if (!state.tabs.length) {
    document.querySelector('#new-tab').addEventListener('click', addQueryTab)
    document.querySelector('#restore-tab')?.addEventListener('click', restoreClosedTab)
    renderRunning()
    return
  }
  if (activeTab()?.table) bindTableToolbar(activeTab())
  else createSQLEditor()
  document.querySelector('#new-tab').addEventListener('click', addQueryTab)
  document.querySelector('#restore-tab')?.addEventListener('click', restoreClosedTab)
  document.querySelectorAll('[data-tab-id]').forEach((button) => button.addEventListener('click', (event) => {
    if (event.target.closest('[data-close-tab]')) return
    activateQueryTab(Number(button.dataset.tabId))
  }))
  document.querySelectorAll('[data-close-tab]').forEach((button) => button.addEventListener('click', () => closeQueryTab(Number(button.dataset.closeTab))))
  document.querySelector('#run')?.addEventListener('click', runCurrent)
  document.querySelector('#run-all')?.addEventListener('click', runAll)
  document.querySelector('#explain')?.addEventListener('click', () => explainCurrent())
  document.querySelector('#format-sql')?.addEventListener('click', formatEditor)
  document.querySelector('#migration-mode')?.addEventListener('click', toggleMigrationMode)
  if (migrationActive()) bindMigrationBar(activeTab())
  document.querySelectorAll('[data-tab-id] b').forEach((label) => label.addEventListener('dblclick', (event) => { event.stopPropagation(); renameTab(Number(label.parentElement.dataset.tabId), label) }))
  bindQuickBar()
  document.querySelector('#save-query')?.addEventListener('click', showSaveQueryDialog)
  document.querySelector('#stop-query').addEventListener('click', () => cancelQuery(state.activeTabId))
  document.querySelector('#watch')?.addEventListener('click', toggleWatch)
  renderCatalogStatus()
  if (migrationActive() || state.response || state.error || activeTab()?.selectionReset || activeTab()?.quick || activeTab()?.plan) renderResult()
  renderRunning()
  focusEmptyEditor(editors.sql)
}

// A restored draft must not capture keystrokes meant for a different control.
// Only an empty console takes focus, and only if nobody moved it meanwhile.
function focusEmptyEditor(editor) {
  if (!editor || editor.state.doc.length) return
  requestAnimationFrame(() => {
    if (editor !== editors.sql || !editor.dom.isConnected || editor.state.doc.length) return
    if (document.activeElement !== document.body || document.querySelector('.modal-overlay')) return
    editor.focus()
  })
}

function onSQLEditorUpdate(tab, update) {
  if (!update.docChanged && !update.selectionSet) return
  stopWatch()
  if (update.docChanged) {
    const sql = update.state.doc.toString()
    if (tab) {
      tab.sql = sql
      if (tab.autoTitle) tab.title = queryTitle(sql)
    }
    // Native quit can destroy the WebView without beforeunload. Never
    // leave a text edit waiting for the selection debounce.
    scheduleWorkspaceSave({ immediate: true })
    try { sessionStorage.setItem('terox.sql', draftSQL(sql)) } catch (_) {}
    if (tab?.migration?.on) loadStages(tab)
    updateResultProvenance()
  } else {
    scheduleWorkspaceSave()
  }
  renderRunning()
}

function createSQLEditor() {
  const tab = activeTab()
  const value = tab?.sql ?? ''
  const session = tab?.editorSession
  editors.sqlTab = tab
  const runKey = { key: 'Mod-Enter', run: () => { runCurrent(); return true } }
  const runAllKey = { key: 'Shift-Mod-Enter', run: () => { runAll(); return true } }
  const runF5 = { key: 'F5', run: () => { runCurrent(); return true } }
  const cancelKey = { key: 'Mod-.', run: () => { const own = Boolean(operationOf(state.activeTabId)); if (own) cancelQuery(state.activeTabId); return own } }
  editors.sql = new EditorView({
    parent: document.querySelector('#sql-editor'),
    state: session?.state.doc.toString() === value ? session.state : EditorState.create({ doc: value, extensions: [
      lineNumbers(), highlightActiveLineGutter(), history(), drawSelection(), dropCursor(),
      indentOnInput(), bracketMatching(), closeBrackets(), rectangularSelection(), crosshairCursor(),
      highlightActiveLine(), highlightSelectionMatches(), syntaxHighlighting(classHighlighter),
      sql({ dialect: PostgreSQL }), EditorView.lineWrapping,
      placeholder('Введите SQL…'),
      EditorView.inputHandler.of(autoLayoutInput),
      EditorView.domEventHandlers({ keydown: formatShortcut }),
      autocompletion({ override: [teroxCompletion], activateOnTyping: true, maxRenderedOptions: 14 }),
      ...editorAssists(),
      keymap.of([runF5, runAllKey, runKey, cancelKey, { key: 'F12', run: (view) => goToTable(view) }, { key: 'Mod-e', run: () => { explainCurrent(); return true } }, indentWithTab, ...closeBracketsKeymap, ...defaultKeymap, ...historyKeymap, ...completionKeymap, ...searchKeymap]),
      EditorView.updateListener.of(update => onSQLEditorUpdate(tab, update)),
      EditorView.theme({
        '&': { height: '100%' }, '.cm-scroller': { overflow: 'auto' },
        '.cm-content': { minHeight: '100%' }, '.cm-tooltip-autocomplete': { zIndex: '50' },
      }),
    ]}),
  })
  restoreEditorScroll(editors.sql, session)
  scheduleDiagnostics(editors.sql)
  if (!session && tab?.savedSelection) {
    try { editors.sql.dispatch({ selection: EditorSelection.fromJSON(tab.savedSelection) }) } catch (_) {}
    delete tab.savedSelection
  }
}

// Recognize legacy SQL tab names so restored tabs still get automatic titles.
const DEFAULT_TAB_TITLE = /^(?:Консоль|SQL) (\d+)$/

// Number visible tabs independently of the persistent IDs used to reopen closed tabs.
function nextTabTitle() {
  const numbers = state.tabs.map((tab) => Number((DEFAULT_TAB_TITLE.exec(tab.title) || [])[1] || 0))
  return `Консоль ${Math.max(0, ...numbers) + 1}`
}

function ensureQueryTabs() {
  if (state.tabs.length) return
  const id = state.nextTabId++
  state.tabs.push({ id, title: nextTabTitle(), sql: draftSQL(sessionStorage.getItem('terox.sql') || ''), service: state.service, storage: state.storage, selector: state.selector, positions: [...state.selectedPositions], writeMode: Boolean(state.boot?.writeModeDefault), response: null, error: '' })
  state.activeTabId = id
}

function addQueryTab() {
  const id = state.nextTabId++
  state.tabs.push({ id, title: nextTabTitle(), sql: '', service: state.service, storage: state.storage, selector: state.selector, positions: [...state.selectedPositions], writeMode: false, response: null, error: '' })
  activateQueryTab(id)
}

async function activateQueryTab(id) {
  if (id === state.activeTabId) return
  const tab = state.tabs.find((item) => item.id === id)
  if (!tab) return
  const seq = state.activateTabSeq = (state.activateTabSeq || 0) + 1
  stopWatch()
  const current = activeTab()
  if (current) {
    current.response = state.response; current.error = state.error
    current.resultView = { filter: state.resultFilter, invert: state.resultFilterInvert, panel: state.resultPanel }
  }
  state.activeTabId = id
  state.response = tab.response || null; state.error = tab.error || ''
  restoreResultView(tab)
  state.writeMode = Boolean(tab.writeMode)
  const changed = tab.service !== state.service || tab.storage !== state.storage
  state.service = tab.service || ''; state.storage = tab.storage || ''
  state.selector = tab.selector || ''
  state.selectedPositions = new Set(tab.positions || [])
  if (changed) state.shardSearch = ''
  if (changed || !state.shards.length) {
    state.shards = []
    // Do not allow a new target to run until its shard list has been restored.
    state.selectedPositions.clear()
    invalidateCatalog()
    renderSidebar(); renderContext(); renderTargetSummary(); renderContent()
    if (tab.service && tab.storage) {
      try {
        const shards = await Shards(tab.service, tab.storage)
        if (seq !== state.activateTabSeq || state.activeTabId !== id) return
        state.shards = shards
        state.selectedPositions = new Set(tab.positions || [])
      } catch (error) {
        if (seq !== state.activateTabSeq || state.activeTabId !== id) return
        state.error = errorMessage(error)
      }
    }
  }
  syncSelectorFromTree(); renderSidebar(); renderContext(); renderTargetSummary(); renderContent()
  if (changed && state.service && state.storage) {
    if (typeof loadShardSets === 'function') loadShardSets()
    if (typeof loadHealth === 'function') loadHealth()
  }
  warmCatalog()
}

function restoreResultView(tab) {
  state.resultFilter = tab?.resultView?.filter || ''
  state.resultFilterInvert = Boolean(tab?.resultView?.invert)
  state.resultPanel = tab?.resultView?.panel || 'rows'
}

function closeQueryTab(id) {
  if (operationOf(id)) return
  const index = state.tabs.findIndex((tab) => tab.id === id)
  if (index < 0) return
  if (state.watchTabId === id) stopWatch()
  const tab = state.tabs[index]
  if (state.activeTabId === id) { tab.response = state.response; tab.error = state.error }
  if (state.activeTabId === id) tab.resultView = { filter: state.resultFilter, invert: state.resultFilterInvert, panel: state.resultPanel }
  tab.writeMode = false
  tab.targetGeneration = (tab.targetGeneration || 0) + 1
  if (tab.quick?.loading) tab.quick = null
  if (tab.plan?.loading) tab.plan = null
  state.closedTabs.push(tab)
  if (state.closedTabs.length > 10) state.closedTabs.shift()
  state.tabs.splice(index, 1)
  syncWriteLeases()
  if (!state.tabs.length) {
    // The last tab is gone: the editor and its result go with it. The
    // connection and shard choice in the sidebar stay for the next tab.
    state.activeTabId = 0
    state.writeMode = false
    renderContext()
    state.response = null; state.error = ''
    // renderContent captures the live cursor and undo stack before destroying the view.
    renderContent()
    return
  }
  if (state.activeTabId === id) {
    const nextId = state.tabs[Math.max(0, index - 1)].id
    state.activeTabId = 0
    activateQueryTab(nextId)
    return
  }
  renderContent()
}

function restoreClosedTab() {
  const tab = state.closedTabs.pop()
  if (!tab) return
  state.tabs.push(tab)
  state.page = 'query'
  document.querySelectorAll('[data-page]').forEach((item) => item.classList.toggle('active', item.dataset.page === 'query'))
  return activateQueryTab(tab.id)
}

function syncActiveTabContext() {
  const tab = activeTab()
  if (!tab) return
  tab.service = state.service; tab.storage = state.storage; tab.selector = state.selector; tab.positions = [...state.selectedPositions]
  tab.writeMode = state.writeMode
}

async function teroxCompletion(context) {
  if (!state.boot?.suggest || !state.catalog?.ready) return null
  const join = await joinCompletion(context)
  if (join) return join
  const doc = context.state.doc.toString()
  const before = doc.slice(0, context.pos)
  const word = context.matchBefore(/[\w$."]*/)
  if (!context.explicit && (!word || word.from === word.to) && !/[.\s]$/.test(before)) return null
  try {
    const result = await CompleteSQL({ ...request(doc), cursor: utf8Length(before) })
    return {
      from: byteOffsetToCodeUnit(doc, result.replaceStart),
      options: (result.candidates ?? []).map((item) => ({
        label: item.label, apply: item.insert, detail: [item.detail, item.coverage].filter(Boolean).join(' '),
        type: ({ relation: 'class', column: 'property', function: 'function', schema: 'namespace', keyword: 'keyword' })[item.kind] || 'text',
        boost: item.kind === 'column' ? 3 : item.kind === 'relation' ? 2 : 0,
      })),
      validFor: /^[\w$."Ѐ-ӿ]*$/,
    }
  } catch (_) { return null }
}

function utf8Length(value) { return new TextEncoder().encode(value).length }

function byteOffsetToCodeUnit(value, offset) {
  const encoder = new TextEncoder()
  let bytes = 0
  for (let i = 0; i < value.length;) {
    const code = value.codePointAt(i)
    const char = String.fromCodePoint(code)
    const next = bytes + encoder.encode(char).length
    if (next > offset) return i
    bytes = next; i += char.length
  }
  return value.length
}

function renameTab(id, label) {
  const tab = state.tabs.find((item) => item.id === id)
  if (!tab || !label.isConnected) return
  const input = document.createElement('input')
  input.className = 'tab-rename'; input.value = tab.title; input.maxLength = 60; input.spellcheck = false
  label.replaceWith(input)
  let done = false
  const finish = (commit) => {
    if (done) return
    done = true
    const value = input.value.trim()
    if (commit && value) { tab.title = value; tab.autoTitle = false; scheduleWorkspaceSave() }
    renderContent()
  }
  input.addEventListener('click', (event) => event.stopPropagation())
  input.addEventListener('keydown', (event) => {
    event.stopPropagation()
    if (event.key === 'Enter') { event.preventDefault(); finish(true) }
    if (event.key === 'Escape') { event.preventDefault(); finish(false) }
  })
  input.addEventListener('keyup', (event) => event.preventDefault())
  input.addEventListener('blur', () => finish(true))
  input.focus(); input.select()
}

function tabContextLabel(tab) {
  return tab.service ? `${tab.service}/${tab.storage} · ${tab.positions?.length ? displaySelector(tab.selector) : 'шарды не выбраны'}` : 'подключение не выбрано'
}

function tabTargetLabel(tab) {
  return tab.storage ? `${tab.storage} · ${tab.positions?.length ? (tab.selector === 'all' ? 'все' : displaySelector(tab.selector)) : '—'}` : ''
}

function refreshTabLabels() {
  document.querySelectorAll('[data-tab-id]').forEach((node) => {
    const tab = state.tabs.find((item) => item.id === Number(node.dataset.tabId))
    if (!tab) return
    node.title = `${tabContextLabel(tab)} · двойной клик по названию — переименовать`
    const target = node.querySelector('small')
    if (target) target.textContent = tabTargetLabel(tab)
  })
}

// ---------- quick find / count on the SQL page ----------
function refreshQuickTables() {
  const list = document.querySelector('#quick-tables')
  if (!list) return
  list.innerHTML = (state.databaseTree?.schemas ?? []).flatMap((schema) => schema.relations.map((relation) => `<option value="${escapeHTML(qualifiedIdentifier(schema.name, relation.name))}"></option>`)).join('')
}

function bindQuickBar() {
  const form = document.querySelector('#quick-bar')
  if (!form) return
  const table = form.querySelector('#quick-table'), where = form.querySelector('#quick-where')
  table.addEventListener('input', () => { state.quick.table = table.value; localStorage.setItem('terox.quick.table', table.value.trim()) })
  where.addEventListener('input', () => { state.quick.where = where.value })
  where.addEventListener('keydown', (event) => { if (event.key === 'Enter' && event.shiftKey) { event.preventDefault(); runQuick('count') } })
  form.addEventListener('submit', (event) => { event.preventDefault(); if (!where.value.trim() && document.activeElement === table) where.focus(); else runQuick('find') })
  form.querySelector('#quick-count').addEventListener('click', () => runQuick('count'))
  refreshQuickTables()
}

async function runQuick(kind) {
  const tab = activeTab()
  if (!tab || tab.quick?.loading) return
  const table = state.quick.table.trim(), where = state.quick.where.trim()
  const epoch = state.configEpoch
  const generation = tab.targetGeneration
  const show = (quick) => {
    if (state.configEpoch !== epoch || generation !== tab.targetGeneration) return
    tab.quick = quick
    if (state.activeTabId === tab.id) { state.resultPanel = 'quick'; renderResult() }
  }
  if (!state.storage || !state.selectedPositions.size) return show({ kind, error: 'Выберите подключение и шарды слева' })
  if (!table) { document.querySelector('#quick-table')?.focus(); return }
  if (kind === 'find' && !where) { document.querySelector('#quick-where')?.focus(); return }
  const req = { service: state.service, storage: state.storage, selector: state.selector, command: `\\${kind} ${table}${where ? ` ${where}` : ''}` }
  show({ kind, command: req.command, loading: true })
  try {
    const result = await RunTool(req)
    show({ kind, command: req.command, target: `${req.service}/${req.storage} · ${displaySelector(req.selector)}`, blocks: toBlocks(result.blocks, result.text, req, result.generation), origin: req, found: kind === 'find' && result.selector && result.selector !== req.selector ? result.selector : '' })
  } catch (error) {
    show({ kind, command: req.command, error: errorMessage(error) })
  }
}

async function runQuery(override, watch = false, submittedDocument) {
  if (operationOf(state.activeTabId) || !state.storage || !state.selectedPositions.size) return
  const selection = editors.sql?.state.selection.main
  const selected = selection && !selection.empty ? editors.sql.state.sliceDoc(selection.from, selection.to) : ''
  const sql = (typeof override === 'string' ? override : selected || editors.sql?.state.doc.toString() || '').trim()
  if (!sql) return
  const origin = activeTab()
  if (!origin) return
  const req = { ...request(sql) }
  const epoch = state.configEpoch
  origin.resultSet = null
  origin.lastRun = { sql, document: submittedDocument ?? editors.sql?.state.doc.toString() ?? sql, service: req.service, storage: req.storage, selector: req.selector }
  const operation = {
    kind: 'query', tabId: origin.id, runId: `tab-${origin.id}-${Date.now()}`, phase: 'planning', cancelRequested: false, stopping: false,
    progress: { done: 0, total: state.selectedPositions.size, failed: 0 },
    partial: [],
  }
  state.operations.set(origin.id, operation)
  if (state.resultPanel === 'plan' || state.resultPanel === 'quick') state.resultPanel = 'rows'
  let response = null
  let queryError = ''
  state.response = null
  state.error = ''
  origin.response = null; origin.error = ''
  renderRunning()
  const started = performance.now()
  renderResult()
  try {
    const stale = () => operation.cancelRequested || epoch !== state.configEpoch
    const plan = await PlanQuery(req)
    if (stale()) return
    req.generation = plan.generation
    if (plan.refused) throw new Error(plan.refusal)
    let confirmation = ''
    if (plan.isWrite) {
      if (watch) throw new Error('В режиме повтора доступны только запросы на чтение.')
      let impact = ''
      if (state.boot?.impact) {
        try { impact = stripANSI(await ImpactPreview(req)) } catch (error) { impact = `Impact preview недоступен: ${errorMessage(error)}` }
      }
      if (stale()) return
      confirmation = await confirmWrite(plan, sql, impact, `${req.service}/${req.storage} · шарды ${displaySelector(req.selector)}`)
      if (!confirmation || stale()) return
    }
    operation.phase = 'executing'
    response = await Execute({ ...req, confirmation, runId: operation.runId })
    if (plan.isWrite) { state.databaseTree = null; state.catalog = null; warmCatalog() }
    if (!stale() && (origin.autoTitle ?? (DEFAULT_TAB_TITLE.test(origin.title) && !origin.savedSource && !origin.table))) {
      // Never persist bound values in a tab name. Use the original document.
      const title = queryTitle(origin.sql || origin.lastRun.document)
      if (!origin.autoTitle || origin.title !== title) {
        origin.autoTitle = true
        origin.title = title
        scheduleWorkspaceSave({ immediate: true })
      }
    }
  } catch (error) {
    queryError = errorMessage(error)
  } finally {
    state.operations.delete(origin.id)
    if (operation.cancelRequested && !response && !queryError) queryError = 'Запуск отменён'
    if (epoch !== state.configEpoch) { renderRunning(); return false }
    origin.response = response; origin.error = queryError
    if (response || queryError) maybeNotify(origin, origin.title, queryError ? `Ошибка: ${humanError(queryError)}` : `${response.rows?.length ?? 0} строк · ${response.shards?.length ?? 0} ${plural(response.shards?.length ?? 0, 'шард', 'шарда', 'шардов')}${response.shards?.some((item) => item.state !== 'ok') ? ' · есть ошибки' : ''}`, started)
    if (state.activeTabId === origin.id) {
      state.response = response; state.error = queryError
      const meta = document.querySelector('#query-meta')
      if (meta) meta.textContent = response ? '' : `${Math.round(performance.now() - started)} ms`
      renderResult()
    }
    renderRunning()
  }
  return Boolean(response && !queryError && !operation.cancelRequested && !response.cancelled && !response.partial &&
    !response.shards?.some((shard) => shard.error || shard.state !== 'ok'))
}

// ⌘↵: the selection if there is one, otherwise only the statement under the
// cursor. A selection with several statements runs them one after another.
function runCurrent() {
  const tab = activeTab()
  if (!tab || tab.batch || !editors.sql) return
  if (tab.migration?.on) return previewMigration()
  const selection = editors.sql.state.selection.main
  if (!selection.empty) {
    const source = editors.sql.state.sliceDoc(selection.from, selection.to)
    const parts = splitStatements(source)
    return parts.length > 1 ? runMany(parts.map((part) => part.text)) : runSingle(source)
  }
  const source = editors.sql.state.doc.toString()
  return runSingle(statementAt(source, selection.head)?.text ?? source)
}

// ⇧⌘↵: every statement of the buffer, each with its own result.
function runAll() {
  if (!editors.sql || activeTab()?.batch) return
  if (activeTab()?.migration?.on) return previewMigration()
  const source = editors.sql.state.doc.toString()
  const parts = splitStatements(source)
  return parts.length > 1 ? runMany(parts.map((part) => part.text)) : runSingle(source)
}

async function runSingle(sqlText) {
  const target = executionTarget()
  const tab = activeTab()
  if (!tab || tab.binding || tab.batch || operationOf(tab.id) || !state.storage || !state.selectedPositions.size) return
  const submittedDocument = editors.sql?.state.doc.toString() ?? sqlText
  let bound = sqlText
  if (!tab.table) {
    tab.binding = true
    try { bound = await bindParams(sqlText) }
    finally { tab.binding = false }
  }
  if (bound === null || tab !== activeTab() || target !== executionTarget()) return
  return runQuery(bound, false, submittedDocument)
}

function currentStatementSQL() {
  if (!editors.sql) return ''
  const selection = editors.sql.state.selection.main
  const source = editors.sql.state.doc.toString()
  return (selection.empty ? statementAt(source, selection.head)?.text ?? source : editors.sql.state.sliceDoc(selection.from, selection.to)).trim()
}

// On macOS, Option+Shift can produce printable text. CodeMirror must consume the shortcut even
// when formatting makes no edits.
function formatShortcut(event) {
  if (!event.altKey || !event.shiftKey || event.ctrlKey || event.metaKey || event.isComposing) return false
  if (event.code !== 'KeyF' && event.key?.toLowerCase() !== 'f') return false
  formatEditor()
  return true
}

function formatEditor() {
  if (!editors.sql) return
  const selection = editors.sql.state.selection.main
  const from = selection.empty ? 0 : selection.from
  const to = selection.empty ? editors.sql.state.doc.length : selection.to
  const source = editors.sql.state.doc.toString()
  let formatted
  try { formatted = formatSQLRange(source, from, to) } catch (_) { return }
  if (formatted !== source.slice(from, to)) {
    const end = from + formatted.length
    const range = selection.empty ? { anchor: end }
      : selection.anchor === from ? { anchor: from, head: end } : { anchor: end, head: from }
    editors.sql.dispatch({ changes: { from, to, insert: formatted }, selection: range, userEvent: 'input.format' })
  }
  editors.sql.focus()
}

async function runMany(statements) {
  const tab = activeTab()
  if (!tab || tab.binding || tab.batch || operationOf(tab.id) || !state.storage || !state.selectedPositions.size) return
  const submittedDocument = editors.sql?.state.doc.toString()
  tab.batch = { index: 0, total: statements.length }
  const target = executionTarget()
  const epoch = state.configEpoch
  const collected = []
  try {
    for (const [index, sqlText] of statements.entries()) {
      if (target !== executionTarget()) break
      tab.batch.index = index + 1
      const bound = await bindParams(sqlText)
      if (bound === null || target !== executionTarget()) break
      const success = await runQuery(bound, false, submittedDocument)
      if (epoch !== state.configEpoch) return
      collected.push({ sql: sqlText, response: tab.response, error: tab.error, lastRun: tab.lastRun })
      // A stopped statement ends the whole sequence, whether it came back as an
      // error or as a cancelled partial result.
      if (!success) break
    }
  } finally { tab.batch = null }
  if (epoch !== state.configEpoch) return
  if (collected.length > 1) { tab.resultSet = collected; tab.resultIndex = collected.length - 1 }
  if (state.activeTabId === tab.id) { renderResult(); renderRunning() }
}

async function cancelQuery(owner) {
  if (owner === undefined) {
    await Promise.all([...state.operations.keys()].map((key) => cancelQuery(key)))
    return
  }
  const operation = operationOf(owner)
  if (!operation || operation.stopping) return
  stopWatch()
  operation.cancelRequested = true
  operation.stopping = true
  operation.stopError = ''
  renderRunning()
  if (operation.phase !== 'executing') return
  try {
    // The bridge call may arrive before Execute registers its cancel function.
    for (let attempt = 0; attempt < 20 && operationOf(owner) === operation; attempt++) {
      if (await CancelQuery(operation.runId || '')) return
      await new Promise((resolve) => setTimeout(resolve, 50))
    }
    if (operationOf(owner) === operation) throw new Error('Остановка ещё не подтверждена. Повторите попытку.')
  } catch (error) {
    if (operationOf(owner) === operation) { operation.stopError = errorMessage(error); operation.stopping = false; renderRunning() }
  }
}

async function toggleWatch() {
  if (state.watchTimer) {
    stopWatch()
    renderRunning(); return
  }
  if (!activeTab() || activeTab().binding || activeTab().batch || operationOf(state.activeTabId) || !state.selectedPositions.size || !editors.sql?.state.doc.toString().trim()) return
  const target = executionTarget()
  const interval = await askWatchInterval()
  if (!interval || target !== executionTarget()) return
  state.watchInterval = interval
  state.watchTabId = state.activeTabId
  const watchTabId = state.watchTabId
  // Watch repeats exactly what ⌘↵ would run now: the selection or the statement under the cursor.
  const selection = editors.sql.state.selection.main
  const source = editors.sql.state.doc.toString()
  const text = selection.empty ? statementAt(source, selection.head)?.text ?? source : editors.sql.state.sliceDoc(selection.from, selection.to)
  const tab = activeTab()
  let watched
  tab.binding = true
  try { watched = await bindParams(text) }
  finally { tab.binding = false }
  if (state.watchTabId !== watchTabId) return
  if (watched === null || activeTab() !== tab || state.page !== 'query' || target !== executionTarget()) {
    stopWatch(); renderRunning(); return
  }
  const success = await runQuery(watched, true, source)
  if (state.watchTabId !== watchTabId || state.page !== 'query') return
  if (!success || target !== executionTarget()) { stopWatch(); renderRunning(); return }
  state.watchTimer = setInterval(async () => {
    if (target !== executionTarget()) { stopWatch(); renderRunning(); return }
    if (operationOf(watchTabId)) return
    if (!await runQuery(watched, true, source) && state.watchTabId === watchTabId) { stopWatch(); renderRunning() }
  }, interval)
  renderRunning()
}

function stopWatch() {
  if (state.watchTimer) clearInterval(state.watchTimer)
  state.watchTimer = null
  state.watchTabId = 0
}

function askWatchInterval() {
  return new Promise((resolve) => {
    const overlay = document.createElement('div')
    overlay.className = 'modal-overlay'
    overlay.innerHTML = `<div class="modal"><div class="modal-icon">◷</div><h3>Повторять запрос</h3><p>Повторяется только запрос на чтение: выделенный SQL или оператор под курсором. При изменении текста, выделения, шардов или переходе в другой раздел повторение остановится.</p><label class="confirm-phrase">Интервал — например 2s или 1m<input value="${state.watchInterval}ms" spellcheck="false"/></label><div class="modal-actions"><button class="secondary" data-cancel>Отмена</button><button class="run" data-confirm>Запустить Watch</button></div></div>`
    document.body.appendChild(overlay)
    const finish = (value) => { overlay.remove(); resolve(value) }
    overlay.querySelector('[data-cancel]').addEventListener('click', () => finish(0))
    overlay.querySelector('[data-confirm]').addEventListener('click', () => {
      const parsed = parseInterval(overlay.querySelector('input').value)
      if (parsed > 0) finish(parsed)
    })
    overlay.querySelector('input').addEventListener('keydown', (event) => { if (event.key === 'Enter') overlay.querySelector('[data-confirm]').click() })
    requestAnimationFrame(() => overlay.querySelector('input').select())
  })
}

function parseInterval(value) {
  const match = String(value).trim().match(/^(\d+(?:\.\d+)?)\s*(ms|s|m)?$/i)
  if (!match) return 0
  const factor = ({ ms: 1, s: 1000, m: 60000 })[(match[2] || 's').toLowerCase()]
  const ms = Number(match[1]) * factor
  // setInterval uses a signed 32-bit delay. Overflow can turn days into 1 ms.
  return ms > 0 && ms <= 2147483647 ? Math.max(100, ms) : 0
}

function renderRunning() {
  const run = document.querySelector('#run')
  const track = document.querySelector('#progress-track')
  const globalStop = document.querySelector('#global-stop')
  const operation = operationOf(state.activeTabId)
  const own = Boolean(operation)
  const hasTarget = Boolean(state.storage && state.selectedPositions.size)
  const selection = editors.sql?.state.selection.main
  const hasSQL = Boolean(editors.sql?.state.doc.toString().trim())
  const batching = Boolean(activeTab()?.batch)
  if (run) {
    run.disabled = own || batching || !hasTarget || !hasSQL
    run.innerHTML = own ? '<span class="spinner"></span><span>Выполняется</span>' : `${icon('play')}<span>${selection && !selection.empty ? 'Выполнить выделение' : 'Выполнить'}</span><kbd>⌘↵</kbd>`
    run.title = !hasTarget ? 'Выберите подключение и шарды слева' : '⌘↵ или F5 — выделенный фрагмент либо запрос под курсором'
  }
  const all = document.querySelector('#run-all')
  if (all) all.disabled = own || batching || !hasTarget || !hasSQL
  if (state.page === 'query') track?.classList.toggle('hidden', !own)
  // The titlebar stop button covers operations the current view does not show.
  const elsewhere = [...state.operations.keys()].filter((owner) => !(state.page === 'query' && owner === state.activeTabId))
  if (globalStop) {
    globalStop.classList.toggle('hidden', !elsewhere.length)
    globalStop.disabled = elsewhere.every((owner) => operationOf(owner)?.stopping)
    globalStop.innerHTML = `${icon('stop')}<span>Остановить${elsewhere.length > 1 ? ` · ${elsewhere.length}` : ''}</span>`
    globalStop.title = 'Остановить операции в других вкладках и разделах'
  }
  const localStop = document.querySelector('#stop-query')
  if (localStop) {
    localStop.classList.toggle('hidden', !own)
    localStop.disabled = Boolean(operation?.stopping)
    localStop.innerHTML = `${icon('stop')}<span>${operation?.stopping ? 'Останавливается…' : 'Остановить'}</span><kbd>⌘.</kbd>`
    localStop.title = operation?.stopError || 'Остановить запрос этой вкладки · ⌘ .'
  }
  document.querySelectorAll('[data-tab-id]').forEach((tab) => {
    const id = Number(tab.dataset.tabId)
    const model = state.tabs.find(item => item.id === id)
    const title = tab.querySelector('b')
    if (model?.autoTitle && title && title.textContent !== model.title) title.textContent = model.title
    const busy = Boolean(operationOf(id))
    tab.querySelector('.tab-db')?.classList.toggle('spinner', busy)
    const close = tab.querySelector('[data-close-tab]')
    if (close) { close.style.visibility = busy ? 'hidden' : ''; close.title = 'Закрыть вкладку' }
  })
  const watch = document.querySelector('#watch')
  if (watch) { watch.disabled = (own && !state.watchTimer) || !hasSQL || !hasTarget; watch.innerHTML = state.watchTimer ? `${icon('stop')}<span>Повтор · ${state.watchInterval >= 1000 ? `${state.watchInterval / 1000}s` : `${state.watchInterval}ms`}</span>` : `${icon('repeat')}<span>Повторять</span>`; watch.classList.toggle('watching', Boolean(state.watchTimer)) }
  const save = document.querySelector('#save-query')
  if (save) save.disabled = !hasSQL
  const explainButton = document.querySelector('#explain')
  if (explainButton) explainButton.disabled = !hasSQL || !hasTarget
  const formatButton = document.querySelector('#format-sql')
  if (formatButton) formatButton.disabled = !hasSQL
  renderMigrationRunning()
  updateProgress()
}

function updateProgress() {
  const operation = state.page === 'query' ? operationOf(state.activeTabId) : null
  if (!operation?.progress) return
  const { done = 0, total = 1, failed = 0, shard = '' } = operation.progress
  const bar = document.querySelector('#progress-bar')
  const meta = document.querySelector('#query-meta')
  if (bar) bar.style.width = `${Math.max(2, done / total * 100)}%`
  const batch = state.page === 'query' ? activeTab()?.batch : null
  if (meta) meta.textContent = `${batch ? `запрос ${batch.index} из ${batch.total} · ` : ''}${done} из ${total} · ${failed ? `${failed} с ошибкой · ` : ''}${shard}`
}

function autoLayoutInput(view, from, to, text) {
  if (!state.boot?.autoKeymap || !/[А-Яа-яЁё]/.test(text)) return false
  const node = syntaxTree(view.state).resolveInner(from, -1)
  if (/String|Comment/i.test(node.name)) return false
  const converted = convertKeyboardLayout(text)
  if (converted === text) return false
  view.dispatch({ changes: { from, to, insert: converted }, selection: { anchor: from + converted.length }, userEvent: 'input.type' })
  return true
}

function convertKeyboardLayout(value) {
  const ru = 'йцукенгшщзхъфывапролджэячсмитьбюёЙЦУКЕНГШЩЗХЪФЫВАПРОЛДЖЭЯЧСМИТЬБЮЁ'
  const en = 'qwertyuiop[]asdfghjkl;\'zxcvbnm,.`QWERTYUIOP{}ASDFGHJKL:\"ZXCVBNM<>~'
  return [...value].map((char) => { const index = ru.indexOf(char); return index < 0 ? char : en[index] }).join('')
}


const NOTIFY_AFTER_MS = 10000

// Work that finished while the user looked elsewhere (another app, tab or
// section) gets a macOS notification. Short queries never notify.
function maybeNotify(tab, title, body, startedAt = 0) {
  const away = document.hidden || !document.hasFocus?.() || state.activeTabId !== tab.id || state.page !== 'query'
  if (!away) return
  if (startedAt && performance.now() - startedAt < NOTIFY_AFTER_MS) return
  Notify(title, body).catch(() => {})
}

export { DEFAULT_TAB_TITLE, NOTIFY_AFTER_MS, activateQueryTab, addQueryTab, askWatchInterval, autoLayoutInput, bindQueryView, bindQuickBar, byteOffsetToCodeUnit, cancelQuery, closeQueryTab, convertKeyboardLayout, createSQLEditor, currentStatementSQL, emptyQueryView, ensureQueryTabs, formatEditor, maybeNotify, nextTabTitle, openSQLTab, parseInterval, queryView, refreshQuickTables, refreshTabLabels, renameTab, renderRunning, restoreClosedTab, restoreResultView, runAll, runCurrent, runMany, runQuery, runQuick, runSingle, stopWatch, syncActiveTabContext, tabContextLabel, tabTargetLabel, teroxCompletion, toggleWatch, updateProgress, utf8Length }
