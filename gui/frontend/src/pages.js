// Terox Desktop — pages. Generated from the former single main.js; see README.
import { displaySelector } from './shard-selection.js'
import { BindQuery, CompleteCommand, DeleteSavedQuery, GuardedCommand, History, PickFile, QueryParams, RunTool, SaveQuery, SavedQueries } from '../wailsjs/go/main/App'
import { parseSelector, renderSidebar, renderTargetSummary, syncSelectorFromTree } from './connections.js'
import { DEFAULT_TAB_TITLE, addQueryTab, openSQLTab, stopWatch, syncActiveTabContext, utf8Length } from './editor.js'
import { toggleMigrationMode } from './migration.js'
import { blockViews, renderBlocks, toBlocks } from './results.js'
import { renderContent, showAddCluster, showSettings } from './shell.js'
import { activeTab, editors, executionTarget, request, state, toolGroups } from './state.js'
import { tableSQL } from './tableview.js'
import { warmCatalog } from './structure.js'
import { errorMessage, escapeHTML, icon, queryTitle, quoteCommandArg, showModal } from './ui.js'

function tabSQL(tab) {
  return tab?.table ? tableSQL(tab.table) : tab?.sql || ''
}

function maintenanceView() {
  const current = tabSQL(activeTab())
  const actions = [['copy','Импорт / экспорт','Данные через COPY'],['backend','Сессии','Остановить запрос или соединение'],['heal','Индексы','Найти и исправить INVALID'],['analyze','План запроса','EXPLAIN ANALYZE'],['include','SQL из файла','Выполнение без обёртки']]
  const detail = {
    copy: `<article class="operation-card"><div><b>Client-side COPY</b><span>Операция выполняется на одном выбранном шарде. Локальный путь видит только Terox — сервер PostgreSQL его не получает.</span></div>
        <select id="copy-direction"><option value="to">Выгрузить TO</option><option value="from">Загрузить FROM</option></select>
        <input id="copy-source" placeholder="schema.table или (select …)" spellcheck="false"/>
        <select id="copy-format"><option>csv</option><option>tsv</option><option>text</option></select>
        <div class="file-row"><input id="copy-file" readonly placeholder="Выберите локальный файл"/><button class="secondary" id="pick-copy">Выбрать…</button></div>
        <button class="run" id="run-copy">Выполнить COPY</button>
      </article>`,
    backend: `<article class="operation-card"><div><b>Управление backend</b><span>Cancel мягко останавливает текущий запрос. Terminate разрывает соединение и требует отдельного подтверждения.</span></div>
        <input id="backend-pid" type="number" min="1" placeholder="PID из Activity"/>
        <div class="operation-actions"><button class="secondary" id="cancel-pid">Cancel query</button><button class="danger-button" id="terminate-pid">Terminate backend</button></div>
      </article>`,
    heal: `<article class="operation-card"><div><b>INVALID-индексы</b><span>Сначала Terox повторно проверит каждый шард. Удаление выполняется через DROP INDEX CONCURRENTLY и ограничивается migration_timeout.</span></div>
        <div class="operation-actions"><button class="secondary" id="scan-heal">Найти</button><button class="danger-button" id="apply-heal">Heal --apply</button></div>
      </article>`,
    analyze: `<article class="operation-card"><div><b>EXPLAIN ANALYZE</b><span>Запрос реально выполняется. По умолчанию используется canary на первом шарде; волатильные внешние эффекты не откатываются.</span></div>
        <textarea id="analyze-sql" spellcheck="false" placeholder="SELECT …">${escapeHTML(current)}</textarea>
        <select id="analyze-scope"><option value="--first">Первый шард (canary)</option><option value="--all">Все выбранные</option><option value="--outliers">Выбросы</option></select>
        <button class="run" id="run-analyze">Выполнить и разобрать план</button>
      </article>`,
    include: `<article class="operation-card"><div><b>Raw SQL file</b><span>Файл отправляется дословно. Terox не добавляет транзакцию, role или серверные timeout — ими полностью управляет содержимое файла.</span></div>
        <div class="file-row"><input id="include-file" readonly placeholder="Выберите .sql"/><button class="secondary" id="pick-include">Выбрать…</button></div>
        <div class="operation-actions"><button class="secondary" id="preview-include">Dry-run</button><button class="danger-button" id="apply-include">Выполнить файл</button></div>
      </article>`,
  }[state.maintenanceAction]
  return `<div class="maintenance-layout">
    <aside class="operation-nav">${actions.map(([id,title,description]) => `<button data-operation="${id}" class="${state.maintenanceAction === id ? 'active' : ''}"><b>${title}</b><span>${description}</span></button>`).join('')}</aside>
    <section class="operation-detail">${detail}</section>
    <section class="result-card tool-result">${state.maintenanceBusy ? '<div class="empty-state" role="status"><span class="spinner"></span><strong>Операция выполняется…</strong><span>Можно перейти в другой раздел. Результат останется здесь.</span></div>' : state.maintenanceError ? `<div class="error-state"><span>!</span><div><strong>Операция не выполнена</strong><p>${escapeHTML(state.maintenanceError)}</p></div></div>` : state.maintenanceResult ? `<div class="tool-blocks" id="maintenance-blocks"></div>` : '<div class="empty-state"><div class="empty-glyph">⌁</div><strong>Выберите операцию</strong><span>Заполненные поля сохраняются при переходах между разделами.</span></div>'}</section>
  </div>`
}

function formDraftKey(input) {
  return input.hasAttribute('data-tool-args') ? `tool:${input.closest('[data-tool-card]').dataset.toolCard}` : input.id
}

function captureFormDrafts() {
  document.querySelectorAll('.operation-detail input, .operation-detail select, .operation-detail textarea, [data-tool-args], #command-line, #command-search').forEach((input) => {
    const key = formDraftKey(input)
    if (key) state.formDrafts[key] = input.value
  })
}

function bindFormDrafts() {
  document.querySelectorAll('.operation-detail input, .operation-detail select, .operation-detail textarea, [data-tool-args], #command-line, #command-search').forEach((input) => {
    const key = formDraftKey(input)
    if (Object.hasOwn(state.formDrafts, key)) input.value = state.formDrafts[key]
    const save = () => { state.formDrafts[key] = input.value }
    input.addEventListener('input', save)
    input.addEventListener('change', save)
  })
}

function bindMaintenanceView() {
  bindFormDrafts()
  renderBlocks(document.querySelector('#maintenance-blocks'), state.maintenanceBlocks)
  if (state.maintenanceBusy) document.querySelectorAll('.maintenance-layout button, .operation-detail input, .operation-detail select, .operation-detail textarea').forEach((input) => { input.disabled = true })
  document.querySelectorAll('[data-operation]').forEach((button) => button.addEventListener('click', () => { state.maintenanceAction = button.dataset.operation; state.maintenanceError = ''; state.maintenanceResult = ''; renderContent() }))
  document.querySelector('#copy-direction')?.addEventListener('change', () => { document.querySelector('#copy-file').value = ''; state.formDrafts['copy-file'] = '' })
  document.querySelector('#pick-copy')?.addEventListener('click', async () => {
    const direction = document.querySelector('#copy-direction').value
    const path = await PickFile(direction === 'to' ? 'save' : 'open', document.querySelector('#copy-format').value)
    if (path) {
      state.formDrafts['copy-file'] = path
      const input = document.querySelector('#copy-file')
      if (input) input.value = path
    }
  })
  document.querySelector('#run-copy')?.addEventListener('click', runCopy)
  document.querySelector('#cancel-pid')?.addEventListener('click', () => signalBackend(false))
  document.querySelector('#terminate-pid')?.addEventListener('click', () => signalBackend(true))
  document.querySelector('#scan-heal')?.addEventListener('click', scanHeal)
  document.querySelector('#apply-heal')?.addEventListener('click', applyHeal)
  document.querySelector('#run-analyze')?.addEventListener('click', runAnalyze)
  document.querySelector('#pick-include')?.addEventListener('click', async () => {
    const path = await PickFile('open', 'sql')
    if (path) {
      state.formDrafts['include-file'] = path
      const input = document.querySelector('#include-file')
      if (input) input.value = path
    }
  })
  document.querySelector('#preview-include')?.addEventListener('click', () => runInclude(false))
  document.querySelector('#apply-include')?.addEventListener('click', () => runInclude(true))
}

async function confirmMaintenance(options) {
  const { service, storage, selector, configEpoch, activeTabId, writeMode, page } = state
  const labels = state.shards.filter(shard => state.selectedPositions.has(shard.position)).map(shard => shard.label)
  if (!labels.length || !service || !storage) return false
  const scope = `${service}/${storage} · ${displaySelector(selector)} (${labels.join(', ')})`
  if (!await showModal({ ...options, text: `${scope}\n${options.text}` })) return false
  if (state.service !== service || state.storage !== storage || state.selector !== selector ||
      state.configEpoch !== configEpoch || state.activeTabId !== activeTabId || state.writeMode !== writeMode || state.page !== page) {
    state.maintenanceError = 'Цель или режим изменились. Проверьте шарды и повторите подтверждение.'
    renderContent()
    return false
  }
  return { service, storage, selector, writeMode }
}

async function guarded(command, confirmation = '', target = state) {
  if (!state.service || !state.storage || !state.selectedPositions.size) throw new Error('Выберите подключение и шарды слева')
  return GuardedCommand({ service: target.service, storage: target.storage, selector: target.selector, command, confirmation, writeMode: target.writeMode })
}

async function showMaintenanceResult(action) {
  if (state.maintenanceBusy) return
  state.maintenanceError = ''; state.maintenanceResult = ''
  if (!state.storage || !state.selectedPositions.size) {
    state.maintenanceError = 'Выберите подключение и шарды слева'; renderContent(); return
  }
  captureFormDrafts()
  const origin = { service: state.service, storage: state.storage, selector: state.selector, configEpoch: state.configEpoch }
  state.maintenanceBusy = true
  try {
    const pending = action()
    if (state.page === 'maintenance') renderContent()
    const done = await pending
    if (origin.configEpoch !== state.configEpoch) return
    state.maintenanceResult = done.text || 'Готово'
    state.maintenanceBlocks = toBlocks(done.blocks, state.maintenanceResult, origin, done.generation)
  } catch (error) { if (origin.configEpoch === state.configEpoch) state.maintenanceError = errorMessage(error) }
  finally {
    state.maintenanceBusy = false
    if (state.page === 'maintenance') renderContent()
  }
}

async function runCopy() {
  let target
  const direction = document.querySelector('#copy-direction').value
  const source = document.querySelector('#copy-source').value.trim()
  const format = document.querySelector('#copy-format').value
  const file = document.querySelector('#copy-file').value
  if (!source || !file) return
  if (direction === 'from') {
    if (!state.writeMode) { state.maintenanceError = 'Для COPY FROM включите режим записи.'; renderContent(); return }
    if (!(target = await confirmMaintenance({ title: 'Загрузить данные в таблицу?', text: `${file}\n→ ${source}\nТолько на одном выбранном шарде.`, phrase: 'load', confirmLabel: 'Загрузить', danger: true }))) return
  } else {
    target = await confirmMaintenance({ title: 'Выгрузить данные в файл?', text: `${source}\n→ ${file}\nЕсли файл существует, его содержимое будет заменено.`, confirmLabel: 'Выгрузить', danger: true })
    if (!target) return
  }
  const command = `\\copy ${source} ${direction} ${quoteCommandArg(file)} ${format}${direction === 'to' ? ' force' : ''}`
  await showMaintenanceResult(() => guarded(command, direction === 'from' ? 'load' : 'overwrite', target))
}

async function signalBackend(terminate) {
  let target
  const pid = Number(document.querySelector('#backend-pid').value)
  if (!pid) return
  if (terminate && !(target = await confirmMaintenance({ title: 'Разорвать соединение backend?', text: `PID ${pid} на одном выбранном шарде.`, phrase: 'yes', confirmLabel: 'Terminate', danger: true }))) return
  await showMaintenanceResult(() => guarded(`\\${terminate ? 'terminate' : 'cancel'} ${pid}`, terminate ? 'yes' : '', target))
}

async function scanHeal() {
  await showMaintenanceResult(() => RunTool({ service: state.service, storage: state.storage, selector: state.selector, command: '\\heal' }))
}

async function applyHeal() {
  let target
  if (!state.writeMode) { state.maintenanceError = 'Сначала включите режим записи.'; renderContent(); return }
  if (!(target = await confirmMaintenance({ title: 'Удалить INVALID-индексы?', text: 'Terox повторно проверит список и выполнит DROP INDEX CONCURRENTLY. Нужен положительный migration_timeout.', phrase: 'drop', confirmLabel: 'Удалить', danger: true }))) return
  await showMaintenanceResult(() => guarded('\\heal --apply', 'drop', target))
}

async function runAnalyze() {
  let target
  const sqlText = document.querySelector('#analyze-sql').value.trim()
  const scope = document.querySelector('#analyze-scope').value
  if (!sqlText || !(target = await confirmMaintenance({ title: 'Выполнить EXPLAIN ANALYZE?', text: 'Запрос действительно выполнится. Волатильные внешние эффекты нельзя откатить.', phrase: 'execute', confirmLabel: 'Выполнить', danger: true }))) return
  await showMaintenanceResult(() => guarded(`\\explain analyze ${scope} ${sqlText}`, 'execute', target))
}

async function runInclude(apply) {
  let target
  const path = document.querySelector('#include-file').value
  if (!path) return
  if (apply) {
    if (!state.writeMode) { state.maintenanceError = 'Сначала включите режим записи.'; renderContent(); return }
    if (!(target = await confirmMaintenance({ title: 'Выполнить raw SQL-файл?', text: path + '\nTerox НЕ добавит транзакцию, role или серверные таймауты.', phrase: 'include', confirmLabel: 'Выполнить', danger: true }))) return
  }
  const expected = state.includePreview?.path === path ? state.includePreview.checksum : ''
  const flags = expected ? '--allowed --expect ' + expected + ' ' : '--allowed '
  const command = '\\i ' + (apply ? flags : '') + quoteCommandArg(path)
  await showMaintenanceResult(async () => {
    if (apply) return guarded(command, 'include', target)
    const result = await RunTool({ service: state.service, storage: state.storage, selector: state.selector, command })
    state.includePreview = { path, checksum: result.fileChecksum }
    return result
  })
}

function commandsView() {
  return `<div class="actions-layout">
    <section class="action-catalog">
      <div class="library-head"><div><strong>Действия</strong><span>Найдите нужный инструмент или настройку · быстрый поиск из любого места — ⌘K</span></div></div>
      <input class="command-search" id="command-search" aria-label="Найти действие" placeholder="Например: блокировки, поиск записи, таймаут…" spellcheck="false"/>
      <div class="gui-action-list" id="capability-list"></div>
    </section>
    <details class="advanced-commands" ${state.commandAdvancedOpen ? 'open' : ''}>
      <summary>Консоль Terox · для опытных пользователей</summary>
      <div class="command-input"><div class="command-field"><input id="command-line" aria-label="Команда Terox" placeholder="Введите команду Terox: \\count, \\find, \\activity… · Tab — дополнить" spellcheck="false" autocomplete="off"/><div class="command-suggest hidden" id="command-suggest" role="listbox"></div></div><button class="run" id="run-command" ${state.commandBusy ? 'disabled' : ''}>${state.commandBusy ? 'Выполняется…' : 'Выполнить'}</button></div>
      ${state.commandError || state.commandResult ? `<section class="result-card tool-result" id="command-result">${state.commandError ? `<div class="error-state"><span>!</span><div><strong>Команда не выполнена</strong><p>${escapeHTML(state.commandError)}</p></div></div>` : `<div class="tool-blocks" id="command-blocks"></div>`}</section>` : ''}
    </details>
  </div>`
}

function bindCommandsView() {
  bindFormDrafts()
  renderBlocks(document.querySelector('#command-blocks'), state.commandBlocks)
  document.querySelector('#run-command').addEventListener('click', runCommandCenter)
  bindCommandCompletion(document.querySelector('#command-line'))
  document.querySelector('#command-search').addEventListener('input', renderCapabilityList)
  document.querySelector('#command-search').addEventListener('keydown', (event) => {
    if (event.key === 'Enter') { event.preventDefault(); document.querySelector('[data-gui-action]')?.click() }
    if (event.key === 'ArrowDown') { event.preventDefault(); document.querySelector('[data-gui-action]')?.focus() }
  })
  document.querySelector('.advanced-commands').addEventListener('toggle', (event) => { state.commandAdvancedOpen = event.currentTarget.open })
  loadCapabilities()
}

function loadCapabilities() {
  renderCapabilityList()
}

function guiActions() {
  const groups = { objects: 'Структура', data: 'Данные', diagnostics: 'Диагностика', plans: 'Планы' }
  const actions = Object.entries(toolGroups).flatMap(([group, entries]) => entries.map(([command, label, detail]) => ({
    id: `tool:${command}`, label, detail, group: groups[group], page: 'tools', toolGroup: group, command,
    aliases: [command, ...(command === 'find' ? ['locate', 'найти запись', 'поиск'] : command === 'statements' ? ['workload'] : [])],
  })))
  return [
    { id: 'settings', label: 'Настройки выполнения и редактора', detail: 'Таймауты, лимиты строк, автодополнение и ввод', group: 'Настройки', aliases: ['timeout', 'таймаут', 'maxrows', 'timing', 'impact', 'suggest', 'layout'] },
    { id: 'add', label: 'Добавить подключение', detail: 'Создать хранилище по диапазону серверов', group: 'Подключения', aliases: ['add', 'кластер'] },
    { id: 'migration', label: 'Режим миграции в консоли', detail: 'Весь текст вкладки — миграция: этапы по шардам, dry-run, применение по одному этапу', group: 'Операции', aliases: ['migrate', 'mig', 'миграция'] },
    { id: 'library', label: 'История и сохранённые запросы', detail: 'Найти запрос и открыть в новой вкладке', group: 'Запросы', page: 'library', focus: '#history-search', aliases: ['history', 'queries'] },
    { id: 'save', label: 'Сохранить текущий SQL', detail: 'Добавить запрос из активной вкладки в библиотеку', group: 'Запросы', aliases: ['save'] },
    { id: 'catalog', label: 'Обновить подсказки SQL', detail: 'Перечитать таблицы и функции выбранных шардов', group: 'Настройки', aliases: ['completion', 'каталог'] },
    ...actions,
    ...[
      ['copy', 'Импортировать или экспортировать данные', 'Данные таблицы или запроса через COPY', '#copy-source', ['copy']],
      ['backend', 'Остановить запрос или соединение по PID', 'Управление сессиями на выбранном шарде', '#backend-pid', ['cancel', 'terminate', 'сессии']],
      ['heal', 'Проверить недействительные индексы', 'Найти INVALID-индексы и подготовить исправление', '#scan-heal', ['heal']],
      ['analyze', 'Разобрать фактический план запроса', 'EXPLAIN ANALYZE с подтверждением выполнения SQL', '#analyze-sql', ['analyze']],
      ['include', 'Открыть SQL-файл для выполнения', 'Проверка и запуск файла без транзакционной обёртки', '#pick-include', ['include', 'i']],
    ].map(([operation, label, detail, focus, aliases]) => ({ id: `operation:${operation}`, label, detail, group: 'Операции', page: 'maintenance', operation, focus, aliases })),
  ]
}

function renderCapabilityList() {
  const node = document.querySelector('#capability-list')
  if (!node) return
  const needle = document.querySelector('#command-search')?.value.trim().toLowerCase() || ''
  const normalized = needle.replace(/^\\/, '')
  const entries = guiActions().filter((entry) => !normalized || `${entry.label} ${entry.detail} ${entry.group} ${entry.aliases.join(' ')}`.toLowerCase().includes(normalized))
  node.innerHTML = entries.length ? entries.map((entry) => `<button class="gui-action-row" data-gui-action="${escapeHTML(entry.id)}"><span class="gui-action-copy"><strong>${escapeHTML(entry.label)}</strong><small>${escapeHTML(entry.detail)}</small></span><span class="gui-action-group">${escapeHTML(entry.group)}</span></button>`).join('') : '<div class="library-empty">Действий не найдено. Попробуйте другое название.</div>'
  node.querySelectorAll('[data-gui-action]').forEach((button) => button.addEventListener('click', () => activateGUIAction(button.dataset.guiAction)))
}

function useCapability(name) {
  const action = guiActions().find((item) => item.id === name || item.aliases.includes(name))
  if (action) activateGUIAction(action.id)
}

function activateGUIAction(id) {
  const action = guiActions().find((item) => item.id === id)
  if (!action) return
  captureFormDrafts()
  if (['explain', 'advise', 'lint'].includes(action.command)) {
    const tab = activeTab()
    const editorState = tab?.table ? null : editors.sql?.state || tab?.editorSession?.state
    const selection = editorState?.selection.main
    const selected = selection && !selection.empty ? editorState.sliceDoc(selection.from, selection.to) : ''
    const sqlText = (selected || editorState?.doc.toString() || tabSQL(tab)).trim()
    if (sqlText) state.formDrafts[`tool:${action.command}`] = sqlText
  }
  if (id === 'settings') { showSettings(); return }
  if (id === 'add') { showAddCluster(); return }
  if (id === 'save') { showSaveQueryDialog(); return }
  if (id === 'migration') { document.querySelector('[data-page="query"]')?.click(); if (!state.tabs.length) addQueryTab(); if (!activeTab()?.migration?.on) toggleMigrationMode(); return }
  if (id === 'catalog') { warmCatalog(); return }
  stopWatch()
  state.page = action.page
  if (action.toolGroup) state.toolGroup = action.toolGroup
  if (action.operation) state.maintenanceAction = action.operation
  document.querySelectorAll('[data-page]').forEach((item) => item.classList.toggle('active', item.dataset.page === action.page))
  renderContent()
  requestAnimationFrame(() => {
    if (state.page !== action.page) return
    const card = action.command ? document.querySelector(`[data-tool-card="${action.command}"]`) : null
    const target = card?.querySelector('[data-tool-args], [data-run-tool]') || (action.focus ? document.querySelector(action.focus) : null)
    card?.scrollIntoView({ block: 'nearest' })
    target?.focus()
  })
}

async function runCommandCenter() {
  if (state.commandBusy) return
  const command = document.querySelector('#command-line').value.trim()
  if (!command) return
  state.commandAdvancedOpen = true
  if (!state.service || !state.storage || !state.selectedPositions.size) { state.commandError = 'Выберите подключение и шарды слева'; renderContent(); return }
  captureFormDrafts()
  const req = { service: state.service, storage: state.storage, selector: state.selector, command }
  const epoch = state.configEpoch
  const isCurrent = () => epoch === state.configEpoch && state.service === req.service && state.storage === req.storage && state.selector === req.selector
  state.commandError = ''; state.commandResult = ''; state.commandBusy = true
  renderContent()
  try {
    const result = await RunTool(req)
    if (isCurrent()) { state.commandResult = result.text; state.commandBlocks = toBlocks(result.blocks, result.text, req, result.generation) }
  } catch (error) {
    if (isCurrent()) state.commandError = errorMessage(error)
  } finally {
    state.commandBusy = false
    if (state.page === 'commands') renderContent()
  }
}

function libraryView() {
  return `<div class="library-layout">
    <section class="library-panel">
      <div class="library-head"><div><strong>Сохранённые запросы</strong><span>Открыть в новой SQL-вкладке</span></div><button class="secondary" id="save-current" ${tabSQL(activeTab()).trim() ? '' : 'disabled'} title="Сохранить весь SQL текущей вкладки">Сохранить SQL</button></div>
      <input class="command-search" id="saved-query-search" aria-label="Найти сохранённый запрос" placeholder="Поиск по имени или SQL…" value="${escapeHTML(state.savedQueryFilter)}" spellcheck="false"/>
      <div class="library-list" id="saved-list"><div class="tree-loading">Загрузка…</div></div>
    </section>
    <section class="library-panel">
      <div class="library-head"><div><strong>История сервиса</strong><span>${state.service ? `${escapeHTML(state.service)} · последние 200 запросов` : 'Сначала выберите сервис в дереве'}</span></div><button class="secondary" id="refresh-library">Обновить</button></div>
      <input class="command-search" id="history-search" aria-label="Найти запрос в истории" placeholder="Поиск по SQL…" value="${escapeHTML(state.historyFilter)}" spellcheck="false"/>
      <div class="library-list" id="history-list"><div class="tree-loading">Загрузка…</div></div>
    </section>
    <div id="library-error" class="settings-error library-error ${state.libraryError ? '' : 'hidden'}">${escapeHTML(state.libraryError)}</div>
  </div>`
}

function bindLibraryView() {
  document.querySelector('#save-current').addEventListener('click', showSaveQueryDialog)
  document.querySelector('#saved-query-search').addEventListener('input', (event) => { state.savedQueryFilter = event.target.value; renderLibraryLists() })
  document.querySelector('#history-search').addEventListener('input', (event) => { state.historyFilter = event.target.value; renderLibraryLists() })
  document.querySelector('#refresh-library').addEventListener('click', loadLibrary)
  loadLibrary()
}

async function loadLibrary() {
  const version = ++state.libraryLoadSequence
  const service = state.service
  state.libraryError = ''
  if (state.history.length || state.savedQueries.length) {
    state.history = []
    state.savedQueries = []
    renderLibraryLists()
  }
  try {
    const [saved, history] = await Promise.all([
      SavedQueries(),
      service ? History(service, 200) : Promise.resolve([]),
    ])
    if (version !== state.libraryLoadSequence || service !== state.service) return
    state.savedQueries = saved || []; state.history = history || []
  } catch (error) {
    if (version !== state.libraryLoadSequence || service !== state.service) return
    state.libraryError = errorMessage(error)
  }
  renderLibraryLists()
}

function renderLibraryLists() {
  const saved = document.querySelector('#saved-list')
  const history = document.querySelector('#history-list')
  const error = document.querySelector('#library-error')
  if (error) { error.textContent = state.libraryError; error.classList.toggle('hidden', !state.libraryError) }
  const savedNeedle = state.savedQueryFilter.trim().toLocaleLowerCase()
  const historyNeedle = state.historyFilter.trim().toLocaleLowerCase()
  const savedItems = state.savedQueries.filter((item) => `${item.name}\n${item.sql}`.toLocaleLowerCase().includes(savedNeedle))
  const historyItems = state.history.map((sql, index) => ({ sql, index })).filter((item) => item.sql.toLocaleLowerCase().includes(historyNeedle))
  if (saved) saved.innerHTML = savedItems.length ? savedItems.map((item) => `<article class="library-item">
    <button data-open-saved="${escapeHTML(item.name)}"><b>${escapeHTML(item.name)}</b><code>${escapeHTML(item.sql)}</code></button><button class="delete-query" data-delete-saved="${escapeHTML(item.name)}" title="Удалить">${icon('close')}</button>
  </article>`).join('') : `<div class="library-empty">${savedNeedle ? 'По этому запросу ничего не найдено' : 'Сохранённых запросов пока нет'}</div>`
  if (history) history.innerHTML = historyItems.length ? historyItems.map(({ sql, index }) => `<article class="library-item history-item"><button data-open-history="${index}"><b>${escapeHTML(queryTitle(sql))}</b><code>${escapeHTML(sql)}</code></button></article>`).join('') : `<div class="library-empty">${historyNeedle ? 'По этому запросу ничего не найдено' : 'История этого сервиса пуста'}</div>`
  saved?.querySelectorAll('[data-open-saved]').forEach((button) => button.addEventListener('click', () => {
    const item = state.savedQueries.find((query) => query.name === button.dataset.openSaved)
    if (item) openSavedQuery(item)
  }))
  saved?.querySelectorAll('[data-delete-saved]').forEach((button) => button.addEventListener('click', async () => {
    const item = savedItems.find(query => query.name === button.dataset.deleteSaved)
    if (!item) return
    if (!await showModal({ title: 'Удалить сохранённый запрос?', text: button.dataset.deleteSaved, confirmLabel: 'Удалить', danger: true })) return
    try { await DeleteSavedQuery(item.name, item.sql); await loadLibrary() } catch (error) { state.libraryError = errorMessage(error); renderLibraryLists() }
  }))
  history?.querySelectorAll('[data-open-history]').forEach((button) => button.addEventListener('click', () => openSQLTab(state.history[Number(button.dataset.openHistory)], 'Из истории')))
}

async function openSavedQuery(item) {
  const target = executionTarget()
  const page = state.page
  const seq = state.openSavedSeq = (state.openSavedSeq || 0) + 1
  const current = () => seq === state.openSavedSeq && page === state.page && target === executionTarget()
  let params
  try { params = await QueryParams(item.sql) } catch (error) {
    if (current()) { state.libraryError = errorMessage(error); renderLibraryLists() }
    return
  }
  if (!current()) return
  if (!params?.length) { openSQLTab(item.sql, item.name, item); return }
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay'
  overlay.innerHTML = `<form class="modal param-modal"><div class="settings-head"><div><span class="eyebrow">SAVED QUERY</span><h3>${escapeHTML(item.name)}</h3><p>Числа подставляются как числа, остальные значения — как безопасные SQL-литералы.</p></div><button type="button" class="icon-button" data-close aria-label="Закрыть">${icon('close')}</button></div>
    <div class="param-fields">${params.map((name) => `<label class="setting-field"><span>:${escapeHTML(name)}</span><input data-param="${escapeHTML(name)}" autocomplete="off" spellcheck="false"/></label>`).join('')}</div>
    <div class="modal-actions"><button type="button" class="secondary" data-cancel>Отмена</button><button class="run" type="submit">Подставить и открыть</button></div></form>`
  document.body.appendChild(overlay)
  const close = () => overlay.remove()
  overlay.querySelector('[data-close]').addEventListener('click', close)
  overlay.querySelector('[data-cancel]').addEventListener('click', close)
  let binding = false
  overlay.querySelector('form').addEventListener('submit', async (event) => {
    event.preventDefault()
    if (binding || !overlay.isConnected) return
    if (!current()) { close(); return }
    binding = true
    const values = Object.create(null)
    overlay.querySelectorAll('[data-param]').forEach((input) => { values[input.dataset.param] = input.value })
    try {
      const bound = await BindQuery({ sql: item.sql, values })
      if (overlay.isConnected && current()) { close(); openSQLTab(bound, item.name, item) }
    } catch (error) {
      if (overlay.isConnected && current()) { state.libraryError = errorMessage(error); renderLibraryLists() }
    } finally { close() }
  })
  overlay.querySelector('[data-param]')?.focus()
}

function showSaveQueryDialog() {
  const tab = activeTab()
  const sqlText = tabSQL(tab).trim()
  if (!sqlText || document.querySelector('.modal-overlay')) return
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay'
  const initialName = DEFAULT_TAB_TITLE.test(tab.title) ? '' : tab.title
  overlay.innerHTML = `<form class="modal"><h3>Сохранить запрос</h3><p>Сохраняется весь SQL вкладки «${escapeHTML(tab.title)}». Его можно будет открыть из истории в GUI и из CLI.</p><label class="setting-field"><span>Имя запроса</span><input id="save-name" value="${escapeHTML(initialName)}" placeholder="Например, recent_items" required autocomplete="off" spellcheck="false"/></label><div class="settings-error hidden" data-save-error></div><div class="modal-actions"><button type="button" class="secondary" data-cancel>Отмена</button><button type="submit" class="run" data-save>Сохранить</button></div></form>`
  document.body.appendChild(overlay)
  overlay.querySelector('[data-cancel]').addEventListener('click', () => overlay.remove())
  overlay.querySelector('form').addEventListener('submit', (event) => { event.preventDefault(); saveCurrentQuery(overlay, sqlText, tab) })
  overlay.addEventListener('keydown', (event) => { if (event.key === 'Escape') { event.preventDefault(); overlay.remove() } })
  overlay.querySelector('#save-name').focus()
  overlay.querySelector('#save-name').select()
}

async function saveCurrentQuery(overlay, sqlText, tab) {
  const name = overlay.querySelector('#save-name').value.trim()
  if (!name || !sqlText) return
  const saveButton = overlay.querySelector('[data-save]')
  if (saveButton.disabled) return
  saveButton.disabled = true
  const errorNode = overlay.querySelector('[data-save-error]')
  errorNode.classList.add('hidden')
  try {
    const existing = (await SavedQueries()).find((item) => item.name === name)
    if (!overlay.isConnected) return
    if (tab.savedSource?.name === name && tab.savedSource.sql !== existing?.sql && existing?.sql !== sqlText) {
      throw new Error('Сохранённый запрос изменён или удалён. Откройте актуальную версию либо сохраните под другим именем.')
    }
    if (existing && existing.sql !== sqlText && !await showModal({ title: 'Заменить сохранённый запрос?', text: `Имя «${name}» уже используется. Сохранённый SQL будет заменён содержимым текущей вкладки.\n\nТекущая версия:\n${existing.sql}`, confirmLabel: 'Заменить', danger: true })) return
    if (!overlay.isConnected) return
    await SaveQuery(name, sqlText, existing?.sql ?? '')
    tab.savedSource = { name, sql: sqlText }
    overlay.remove()
    await loadLibrary()
  } catch (error) {
    errorNode.textContent = errorMessage(error)
    errorNode.classList.remove('hidden')
  } finally { saveButton.disabled = false }
}

function toolView(group) {
  if (group === 'tools') group = state.toolGroup
  const tools = toolGroups[group] ?? []
  const origin = state.lastTool?.req ?? state
  return `<div class="tools-layout">
    <section class="tool-column">
      <div class="page-head"><strong>Инструменты</strong><span>То же ядро и те же правила агрегации, что в CLI</span></div>
      <div class="tool-category-nav segmented">${[['objects','Объекты'],['data','Данные'],['diagnostics','Диагностика'],['plans','Планы']].map(([id,title]) => `<button data-tool-group="${id}" class="${group === id ? 'active' : ''}">${title}</button>`).join('')}</div>
      <div class="tool-grid">${tools.map(([command, title, description, placeholder, initial]) => `
      <article class="tool-card" data-tool-card="${command}">
        <div class="tool-copy"><strong>${escapeHTML(title)}<code>\\${command}</code></strong><span>${escapeHTML(description)}</span></div>
        <div class="tool-action">${placeholder ? `<input data-tool-args value="${escapeHTML(initial)}" placeholder="${escapeHTML(placeholder)}" spellcheck="false"/>` : ''}
        <button class="tool-run" data-run-tool="${command}">Запустить</button></div>
      </article>`).join('')}</div>
    </section>
    <section class="result-card tool-result" id="tool-result">${state.toolError
      ? `<div class="error-state"><span>!</span><div><strong>Инструмент завершился с ошибкой</strong><p>${escapeHTML(state.toolError)}</p></div></div>`
      : state.toolResult ? `<div class="result-head"><div><strong>Результат Terox</strong><span>для ${escapeHTML(origin.service)}/${escapeHTML(origin.storage)}/${escapeHTML(displaySelector(origin.selector))} <i id="tool-refreshed"></i></span></div>${state.lastTool && canRefreshTool(state.lastTool.req.command) ? `<label class="tool-refresh" title="Перезапускать этот инструмент, пока открыт раздел и не меняется цель">Обновлять <select id="tool-refresh">${[[0, 'выкл'], [2, '2 с'], [5, '5 с'], [15, '15 с'], [60, '1 мин']].map(([value, label]) => `<option value="${value}" ${state.toolRefresh.seconds === value ? 'selected' : ''}>${label}</option>`).join('')}</select></label>` : ''}${foundTargetIsCurrent() ? '<button class="secondary" id="open-found-query">SQL на найденном шарде</button>' : ''}</div><div class="tool-blocks" id="tool-blocks"></div>`
      : '<div class="empty-state"><div class="empty-glyph">⌘</div><strong>Выберите инструмент</strong><span>Результат появится здесь — в том же виде, что и в консоли Terox.</span></div>'}
    </section>
  </div>`
}

function bindToolView() {
  bindFormDrafts()
  renderBlocks(document.querySelector('#tool-blocks'), state.toolBlocks)
  document.querySelector('#tool-refresh')?.addEventListener('change', (event) => setToolRefresh(Number(event.target.value)))
  document.querySelector('#open-found-query')?.addEventListener('click', openFoundQuery)
  document.querySelectorAll('[data-tool-group]').forEach((button) => button.addEventListener('click', () => {
    state.toolGroup = button.dataset.toolGroup
    state.toolRunSeq = (state.toolRunSeq || 0) + 1
    state.toolResult = ''; state.toolError = ''; state.lastTool = null
    setToolRefresh(0)
    renderContent()
  }))
  document.querySelectorAll('[data-run-tool]').forEach((button) => button.addEventListener('click', () => runTool(button)))
  document.querySelectorAll('[data-tool-args]').forEach((input) => input.addEventListener('keydown', (event) => {
    if (event.key === 'Enter') runTool(input.closest('.tool-card').querySelector('[data-run-tool]'))
  }))
}

async function runTool(button) {
  if (!state.storage || !state.selectedPositions.size) { state.toolError = 'Выберите подключение и шарды слева'; renderContent(); return }
  const card = button.closest('.tool-card')
  const command = button.dataset.runTool
  const args = card.querySelector('[data-tool-args]')?.value.trim() || (command === 'doctor' ? '--all' : '')
  const req = { service: state.service, storage: state.storage, selector: state.selector, command: `\\${command}${args ? ` ${args}` : ''}` }
  const tabId = state.activeTabId
  const seq = state.toolRunSeq = (state.toolRunSeq || 0) + 1
  const { page, configEpoch, toolGroup } = state
  const isCurrent = () => page === state.page && toolGroup === state.toolGroup && configEpoch === state.configEpoch && seq === state.toolRunSeq && state.activeTabId === tabId && state.service === req.service && state.storage === req.storage && state.selector === req.selector
  button.disabled = true; button.textContent = 'Выполняется…'
  state.toolError = ''; state.toolResult = ''; state.foundTarget = null; state.lastTool = null
  try {
    const result = await RunTool(req)
    if (!isCurrent()) return
    state.toolResult = result.text
    state.toolBlocks = toBlocks(result.blocks, result.text, req, result.generation)
    state.lastTool = { req }
    setToolRefresh(state.toolRefresh.seconds)
    if ((command === 'find' || command === 'locate') && result.selector && result.selector !== state.selector) {
      stopWatch()
      state.selectedPositions = parseSelector(result.selector, state.shards)
      syncSelectorFromTree(); syncActiveTabContext(); renderSidebar(); renderTargetSummary(); warmCatalog()
    }
    if ((command === 'find' || command === 'locate') && result.selector && state.selectedPositions.size === 1) state.foundTarget = { service: req.service, storage: req.storage, selector: state.selector, tabId }
  } catch (error) {
    if (!isCurrent()) return
    state.toolError = errorMessage(error)
  } finally { button.disabled = false; button.textContent = 'Запустить' }
  if (state.page === 'tools') renderContent()
}

const REFRESHABLE_TOOLS = new Set(['ping', 'activity', 'locks', 'blockers', 'longtx', 'statements', 'workload', 'sizes', 'count'])

function toolName(command) {
  return String(command || '').trim().split(/\s+/)[0].replace(/^\\/, '').toLowerCase()
}

function canRefreshTool(command) {
  const name = toolName(command)
  if (!REFRESHABLE_TOOLS.has(name)) return false
  // Repeating snapshot would silently replace the baseline for diff.
  return !(['statements', 'workload'].includes(name) && command.trim().split(/\s+/)[1]?.toLowerCase() === 'snapshot')
}

function setToolRefresh(seconds) {
  clearInterval(state.toolRefresh.timer)
  state.toolRefresh.timer = null
  state.toolRefresh.seconds = seconds
  if (seconds && state.lastTool && canRefreshTool(state.lastTool.req.command)) state.toolRefresh.timer = setInterval(refreshTool, seconds * 1000)
}

// Re-runs the last read-only tool in place. It stops by itself as soon as the
// page or the target changes, so it can never poll a cluster nobody looks at.
async function refreshTool() {
  const last = state.lastTool, refresh = state.toolRefresh
  const current = last && state.page === 'tools' && last.req.service === state.service && last.req.storage === state.storage && last.req.selector === state.selector
  if (!current) {
    setToolRefresh(0)
    const select = document.querySelector('#tool-refresh')
    if (select) select.value = '0'
    return
  }
  if (refresh.busy || !refresh.timer) return
  const { configEpoch, activeTabId } = state
  const { timer } = refresh
  const isCurrent = () => state.lastTool === last && state.page === 'tools' && refresh.timer === timer &&
    configEpoch === state.configEpoch && activeTabId === state.activeTabId &&
    last.req.service === state.service && last.req.storage === state.storage && last.req.selector === state.selector
  refresh.busy = true
  try {
    const result = await RunTool(last.req)
    if (!isCurrent()) return
    const blocks = toBlocks(result.blocks, result.text, last.req, result.generation)
    const views = blockViews.get(state.toolBlocks)
    if (views && views.length === blocks.length) blockViews.set(blocks, views)
    state.toolResult = result.text; state.toolBlocks = blocks
    renderBlocks(document.querySelector('#tool-blocks'), blocks)
    const stamp = document.querySelector('#tool-refreshed')
    if (stamp) stamp.textContent = `· обновлено ${new Date().toLocaleTimeString('ru')}`
  } catch (error) {
    if (!isCurrent()) return
    setToolRefresh(0)
    state.toolError = errorMessage(error)
    if (state.page === 'tools') renderContent()
  } finally { refresh.busy = false }
}

function foundTargetIsCurrent() {
  const target = state.foundTarget
  return Boolean(target && target.service === state.service && target.storage === state.storage && target.selector === state.selector && target.tabId === state.activeTabId)
}

function openFoundQuery() {
  if (!foundTargetIsCurrent()) return
  openSQLTab('', `Консоль · ${displaySelector(state.selector)}`)
}

// The command line completes like the terminal terox: command names, tables,
// columns and pkey shorthands come from the same completer in the core.
function bindCommandCompletion(input) {
  const list = document.querySelector('#command-suggest')
  let items = [], active = -1, timer = 0, request = 0
  let stillCurrent = () => false
  const hide = () => {
    clearTimeout(timer)
    request++
    items = []; active = -1; list.classList.add('hidden'); list.innerHTML = ''
  }
  const paint = () => list.querySelectorAll('[data-suggest]').forEach((row) => {
    const on = Number(row.dataset.suggest) === active
    row.classList.toggle('active', on)
    if (on) row.scrollIntoView({ block: 'nearest' })
  })
  const accept = (index) => {
    const item = items[index]
    if (!item || !stillCurrent()) { hide(); return }
    const at = input.selectionStart
    input.value = input.value.slice(0, at) + item.suffix + input.value.slice(input.selectionEnd)
    input.setSelectionRange(at + item.suffix.length, at + item.suffix.length)
    state.formDrafts['command-line'] = input.value
    hide()
    if (!item.suffix.endsWith(' ')) load()
  }
  const load = () => {
    // Invalidate immediately, not when the next debounce timer fires.
    hide()
    const version = request
    const target = executionTarget()
    const { value, selectionStart, selectionEnd } = input
    const current = () => version === request && document.activeElement === input &&
      value === input.value && selectionStart === input.selectionStart && selectionEnd === input.selectionEnd &&
      target === executionTarget()
    timer = setTimeout(async () => {
      if (!current()) return
      const before = value.slice(0, selectionStart)
      if (!before.trim()) { hide(); return }
      let answer
      try { answer = await CompleteCommand({ service: state.service, storage: state.storage, selector: state.selector || 'all', line: value, cursor: utf8Length(before) }) } catch (_) { if (current()) hide(); return }
      if (!current()) return
      stillCurrent = current
      const prefix = answer.replace ? Array.from(before).slice(-answer.replace).join('') : ''
      items = (answer.suffixes || []).filter((suffix) => suffix !== '').slice(0, 60).map((suffix) => ({ suffix, label: prefix + suffix }))
      if (!items.length) { hide(); return }
      active = 0
      list.innerHTML = items.map((item, index) => `<button type="button" class="command-option" data-suggest="${index}" tabindex="-1"><b>${escapeHTML(prefix)}</b>${escapeHTML(item.suffix)}</button>`).join('')
      list.querySelectorAll('[data-suggest]').forEach((row) => row.addEventListener('mousedown', (event) => { event.preventDefault(); accept(Number(row.dataset.suggest)) }))
      list.classList.remove('hidden')
      paint()
    }, 90)
  }
  input.addEventListener('input', load)
  input.addEventListener('blur', hide)
  input.addEventListener('keydown', (event) => {
    const open = items.length > 0
    if (event.key === 'Tab') {
      event.preventDefault()
      if (open) accept(active < 0 ? 0 : active)
      else load()
      return
    }
    if (open && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
      event.preventDefault()
      active = (active + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
      paint()
      return
    }
    if (event.key === 'Escape') {
      if (open) { event.preventDefault(); event.stopPropagation() }
      hide(); return
    }
    if (event.key === 'Enter') {
      event.preventDefault()
      if (open && active >= 0 && items[active].suffix.trim()) { accept(active); return }
      hide()
      runCommandCenter()
    }
  })
}

export { REFRESHABLE_TOOLS, activateGUIAction, applyHeal, bindCommandCompletion, bindCommandsView, bindFormDrafts, bindLibraryView, bindMaintenanceView, bindToolView, captureFormDrafts, commandsView, formDraftKey, foundTargetIsCurrent, guarded, guiActions, libraryView, loadCapabilities, loadLibrary, maintenanceView, openFoundQuery, openSavedQuery, refreshTool, renderCapabilityList, renderLibraryLists, runAnalyze, runCommandCenter, runCopy, runInclude, runTool, saveCurrentQuery, scanHeal, setToolRefresh, showMaintenanceResult, showSaveQueryDialog, signalBackend, toolName, toolView, useCapability }
