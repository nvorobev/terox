// Terox Desktop — structure. Generated from the former single main.js; see README.
import { displaySelector } from './shard-selection.js'
import { lineDiff } from './line-diff.js'
import { DatabaseTree, RelationColumns, RunTool, TableDDL, WarmCatalog } from '../wailsjs/go/main/App'
import { openSQLTab, refreshQuickTables } from './editor.js'
import { renderBlocks, toBlocks } from './results.js'
import { renderContent } from './shell.js'
import { editors, state } from './state.js'
import { openTableData } from './tableview.js'
import { errorHTML, errorMessage, escapeHTML, humanError, icon, plural, showContextMenu, showModal, toggleSet } from './ui.js'

function invalidateCatalog() {
  state.catalogRequest++
  state.treeRequest++
  state.databaseTree = null
  state.catalog = null
  renderCatalogStatus()
  renderDatabaseTree()
}

async function warmCatalog() {
  invalidateCatalog()
  if (!state.service || !state.storage || !state.selectedPositions.size) return
  const version = state.catalogRequest
  const target = JSON.stringify([state.service, state.storage, state.selector])
  const isCurrent = () => version === state.catalogRequest && target === JSON.stringify([state.service, state.storage, state.selector])
  try {
    const catalog = await WarmCatalog({ service: state.service, storage: state.storage, selector: state.selector })
    if (!isCurrent()) return
    state.catalog = catalog
  } catch (error) {
    if (!isCurrent()) return
    state.catalog = { ready: false, degraded: true, description: errorMessage(error) }
  }
  renderCatalogStatus()
  if (state.catalog?.ready) loadDatabaseTree()
  else renderDatabaseTree()
}

async function loadDatabaseTree(refresh = false) {
  if (!state.service || !state.storage || !state.selectedPositions.size) return
  const version = ++state.treeRequest
  const target = JSON.stringify([state.service, state.storage, state.selector])
  const isCurrent = () => version === state.treeRequest && target === JSON.stringify([state.service, state.storage, state.selector])
  try {
    const tree = await DatabaseTree({ refresh: refresh === true, service: state.service, storage: state.storage, selector: state.selector })
    if (!isCurrent()) return
    state.databaseTree = tree
    renderDatabaseTree()
  } catch (error) {
    if (!isCurrent()) return
    const node = document.querySelector('#database-tree')
    if (node) node.innerHTML = `<div class="tree-loading error">${errorHTML(error)}</div>`
  }
}

function renderDatabaseTree() {
  const node = document.querySelector('#database-tree')
  if (!node) return
  refreshQuickTables()
  if (!state.selectedPositions.size) { node.innerHTML = '<div class="tree-loading">Выберите шарды, чтобы открыть структуру базы</div>'; return }
  const filter = document.querySelector('#explorer-search')?.value.trim().toLowerCase() || ''
  const schemas = state.databaseTree?.schemas ?? []
  if (!schemas.length) {
    const message = state.catalog?.ready === false ? 'Не удалось загрузить каталог' : state.databaseTree ? 'Нет доступных таблиц' : 'Каталог загружается…'
    node.innerHTML = `<div class="tree-loading">${message}</div>`
    return
  }
  node.innerHTML = schemas.map((schema) => {
    const relations = schema.relations.filter((relation) => !filter || relation.name.toLowerCase().includes(filter) || schema.name.toLowerCase().includes(filter) || relation.columns?.some(column => column.name.toLowerCase().includes(filter)))
    if (filter && !relations.length) return ''
    const schemaOpen = filter || state.expandedSchemas.has(schema.name)
    return `<div class="schema-node ${schemaOpen ? 'open' : ''}">
      <button data-schema="${escapeHTML(schema.name)}"><span class="tree-caret">${icon('chevron')}</span><span class="schema-icon">${icon('schema')}</span><b>${escapeHTML(schema.name)}</b><em>${relations.length}</em></button>
      <div class="relation-list">${relations.map((relation) => relationTree(relation, filter)).join('')}</div>
    </div>`
  }).join('')
  if (!node.innerHTML) {
    node.innerHTML = '<div class="tree-loading">Ничего не найдено. Поиск по колонкам доступен для загруженных таблиц.</div>'
    return
  }
  node.querySelectorAll('[data-schema]').forEach((button) => button.addEventListener('click', () => { toggleSet(state.expandedSchemas, button.dataset.schema); renderDatabaseTree() }))
  node.querySelectorAll('[data-relation]').forEach((button) => button.addEventListener('click', (event) => {
    if (event.detail > 1) showTableInfo(button.dataset.schemaName, button.dataset.relation)
    else toggleRelation(button.dataset.schemaName, button.dataset.relation)
  }))
  node.querySelectorAll('[data-relation]').forEach((button) => button.addEventListener('contextmenu', (event) => { event.preventDefault(); showRelationActions(button.dataset.schemaName, button.dataset.relation, button) }))
  node.querySelectorAll('[data-object-menu]').forEach((button) => button.addEventListener('click', () => showRelationActions(button.dataset.schemaName, button.dataset.objectMenu, button)))
}

function relationTree(relation, filter) {
  const key = `${relation.schema}.${relation.name}`
  const byColumn = filter && !relation.name.toLowerCase().includes(filter) && !relation.schema.toLowerCase().includes(filter)
  const open = state.expandedRelations.has(key) || byColumn
  return `<div class="relation-node ${open ? 'open' : ''}">
    <div class="object-tree-row"><button data-relation="${escapeHTML(relation.name)}" data-schema-name="${escapeHTML(relation.schema)}" data-insert-relation="${escapeHTML(qualifiedIdentifier(relation.schema, relation.name))}"><span class="tree-caret">${icon('chevron')}</span><span class="relation-icon ${relation.kind === 'v' ? 'view' : ''}">${icon(relation.kind === 'v' ? 'view' : 'table')}</span><b>${escapeHTML(relation.name)}</b>${relation.coverage ? `<em class="coverage">${escapeHTML(relation.coverage)}</em>` : ''}</button><button class="object-menu-button" data-object-menu="${escapeHTML(relation.name)}" data-schema-name="${escapeHTML(relation.schema)}" title="Действия с таблицей" aria-label="Действия с ${escapeHTML(relation.name)}">${icon('more')}</button></div>
    <div class="column-list">${(relation.columns ?? []).filter((column) => !byColumn || column.name.toLowerCase().includes(filter)).map((column) => `<div><b>${escapeHTML(column.name)}</b><em>${escapeHTML(column.type)}</em></div>`).join('')}</div>
  </div>`
}

function qualifiedIdentifier(schema, relation) {
  return [schema, relation].map((part) => `"${String(part).replaceAll('"', '""')}"`).join('.')
}

function objectSQL(action, schema, relation) {
  if (action === 'rows') return `SELECT * FROM ${qualifiedIdentifier(schema, relation)} LIMIT 100;`
  const literal = (value) => `'${String(value).replaceAll("'", "''")}'`
  return `SELECT indexname, indexdef\nFROM pg_catalog.pg_indexes\nWHERE schemaname = ${literal(schema)} AND tablename = ${literal(relation)}\nORDER BY indexname;`
}

async function performObjectAction(action, schema, relation) {
  const qualified = qualifiedIdentifier(schema, relation)
  if (action === 'copy') {
    try { await navigator.clipboard.writeText(qualified) }
    catch (error) { await showModal({ title: 'Не удалось скопировать имя', text: `${qualified}\n${errorMessage(error)}`, confirmLabel: 'Закрыть' }) }
    return
  }
  // Metadata only: a table can be huge, so nothing here reads its rows.
  if (action === 'describe') { showTableInfo(schema, relation); return }
  if (action === 'insert') { insertIntoEditor(qualified); return }
  if (action === 'data') { openTableData(schema, relation); return }
  openSQLTab(objectSQL(action, schema, relation), `${action === 'rows' ? 'Данные' : 'Индексы'} · ${relation}`)
}

async function showTableInfo(schema, relation) {
  if (!state.storage || !state.selectedPositions.size) return
  const qualified = qualifiedIdentifier(schema, relation)
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay'
  overlay.innerHTML = `<div class="modal table-info-modal" role="dialog" aria-modal="true" aria-label="Структура таблицы">
    <div class="settings-head"><div><span class="eyebrow">Структура таблицы</span><h3>${escapeHTML(schema)}.${escapeHTML(relation)}</h3><p>${escapeHTML(state.service)}/${escapeHTML(state.storage)} · шарды ${escapeHTML(displaySelector(state.selector))} · только метаданные, строки таблицы не читаются</p></div><button type="button" class="icon-button" data-close aria-label="Закрыть">${icon('close')}</button></div>
    <div class="tool-blocks" data-info><div class="empty-state"><span class="spinner"></span><strong>Читаю описание…</strong></div></div>
    <div class="modal-actions"><button class="secondary" data-open-data>Данные</button><button class="secondary" data-ddl>DDL</button><button class="secondary" data-ddl-compare title="Сравнить определение таблицы на всех выбранных шардах">Сравнить по шардам</button><span class="spacer"></span><button class="secondary" data-copy-name>Скопировать имя</button><button class="secondary" data-insert-name>Вставить в редактор</button><button class="run" data-cancel>Закрыть</button></div>
  </div>`
  document.body.appendChild(overlay)
  const close = () => overlay.remove()
  overlay.querySelector('[data-close]').addEventListener('click', close)
  overlay.querySelector('[data-cancel]').addEventListener('click', close)
  overlay.addEventListener('mousedown', (event) => { if (event.target === overlay) close() })
  overlay.querySelector('[data-copy-name]').addEventListener('click', () => navigator.clipboard.writeText(qualified).catch(() => {}))
  overlay.querySelector('[data-open-data]').addEventListener('click', () => { close(); openTableData(schema, relation) })
  overlay.querySelector('[data-ddl]').addEventListener('click', () => showDDL(body, schema, relation, false))
  overlay.querySelector('[data-ddl-compare]').addEventListener('click', () => showDDL(body, schema, relation, true))
  overlay.querySelector('[data-insert-name]').addEventListener('click', () => { close(); insertIntoEditor(qualified) })
  const body = overlay.querySelector('[data-info]')
  try {
    const result = await RunTool({ service: state.service, storage: state.storage, selector: state.selector, command: `\\d ${qualified}` })
    if (overlay.isConnected && !body.ddlRequest) renderBlocks(body, toBlocks(result.blocks, result.text, null))
  } catch (error) {
    if (overlay.isConnected && !body.ddlRequest) body.innerHTML = `<div class="error-state"><span>!</span><div><strong>Не удалось прочитать описание</strong><p>${escapeHTML(errorMessage(error))}</p></div></div>`
  }
}

function showRelationActions(schema, relation, anchor) {
  const rect = anchor.getBoundingClientRect()
  const actions = [
    ['data', 'Данные: фильтр и сортировка на сервере'],
    ['describe', 'Структура: колонки, индексы, размер'],
    ['insert', 'Вставить имя в редактор'],
    ['copy', 'Скопировать полное имя'],
    ['indexes', 'SQL: индексы таблицы'],
  ]
  showContextMenu(
    rect.left,
    rect.bottom,
    `${schema}.${relation}`,
    actions.map(([action, label]) => ({ label, run: () => performObjectAction(action, schema, relation) })),
    () => anchor.focus(),
  )
}

async function toggleRelation(schema, relation) {
  const key = `${schema}.${relation}`
  if (state.expandedRelations.has(key)) { state.expandedRelations.delete(key); renderDatabaseTree(); return }
  state.expandedRelations.add(key)
  const schemaNode = state.databaseTree?.schemas?.find((item) => item.name === schema)
  const relationNode = schemaNode?.relations?.find((item) => item.name === relation)
  if (relationNode && !relationNode.columns?.length) {
    try { relationNode.columns = await RelationColumns({ service: state.service, storage: state.storage, selector: state.selector }, schema, relation) } catch (_) {}
  }
  renderDatabaseTree()
}

function insertIntoEditor(text) {
  if (state.page !== 'query') {
    state.page = 'query'
    document.querySelectorAll('[data-page]').forEach((item) => item.classList.toggle('active', item.dataset.page === 'query'))
    renderContent()
  }
  if (!editors.sql) { openSQLTab(text); return }
  const range = editors.sql.state.selection.main
  editors.sql.dispatch({ changes: { from: range.from, to: range.to, insert: text }, selection: { anchor: range.from + text.length } })
  editors.sql.focus()
}

function renderCatalogStatus() {
  const node = document.querySelector('#catalog-state')
  if (!node) return
  node.title = ''
  if (!state.selectedPositions.size) node.textContent = 'Выберите шарды для автодополнения'
  else if (!state.catalog) node.textContent = 'каталог загружается…'
  else if (!state.catalog.ready) { node.textContent = humanError(state.catalog.description || 'автодополнение недоступно'); node.title = state.catalog.description || '' }
  else node.textContent = `${state.catalog.relations} таблиц · ${state.catalog.functions} функций${state.catalog.degraded ? ' · частично' : ''}`
}

// DDL rebuilt from the catalog. With compare, every selected shard is read and
// shards are grouped by identical text; outliers are shown as a line diff
// against the majority.
async function showDDL(container, schema, relation, compare) {
  const request = Symbol('ddl')
  container.ddlRequest = request
  container.innerHTML = '<div class="empty-state"><span class="spinner"></span><strong>Читаю определение…</strong></div>'
  let list
  try { list = await TableDDL({ service: state.service, storage: state.storage, selector: compare ? state.selector : [Math.min(...state.selectedPositions), Math.min(...state.selectedPositions)].join('..') }, schema, relation) }
  catch (error) {
    if (container.ddlRequest === request) container.innerHTML = `<div class="error-state"><span>!</span><div><strong>DDL не получен</strong><p>${errorHTML(error)}</p></div></div>`
    return
  }
  if (container.ddlRequest !== request) return
  if (!list?.length || (!compare && !list[0]?.ddl && !list[0]?.error)) {
    container.innerHTML = '<div class="error-state"><span>!</span><div><strong>DDL не получен</strong><p>Нет ответа от выбранных шардов</p></div></div>'
    return
  }
  if (!compare) {
    const ddl = list[0]
    container.innerHTML = ddl?.error ? `<div class="error-state"><span>!</span><div><strong>DDL не получен</strong><p>${escapeHTML(humanError(ddl.error))}</p></div></div>` : `<div class="ddl-head"><span>Шард ${escapeHTML(ddl.shard)} · восстановлено из каталога</span><button class="result-mode" data-copy-ddl>${icon('copy')}<span>Копировать</span></button></div><pre class="ddl">${escapeHTML(ddl.ddl)}</pre>`
    container.querySelector('[data-copy-ddl]')?.addEventListener('click', () => navigator.clipboard.writeText(ddl.ddl).catch(() => {}))
    return
  }
  const failures = list.filter(item => item.error || !item.ddl)
  const groups = []
  for (const item of list) {
    if (item.error || !item.ddl) continue
    const key = item.error ? `error:${item.error}` : item.ddl
    let group = groups.find((entry) => entry.key === key)
    if (!group) groups.push(group = { key, item, shards: [] })
    group.shards.push(item.shard)
  }
  groups.sort((a, b) => b.shards.length - a.shards.length)
  const base = groups[0]
  if (failures.length || !base) {
    container.innerHTML = `<div class="compare-head differ"><b>Неполное сравнение DDL: получено ${list.length - failures.length} из ${list.length}</b></div>` +
      failures.map(item => `<p class="stage-warn">${escapeHTML(item.shard)}: ${escapeHTML(humanError(item.error || 'Нет определения'))}</p>`).join('') +
      groups.map(group => `<h4>${escapeHTML(group.shards.join(', '))}</h4><pre class="ddl">${escapeHTML(group.item.ddl)}</pre>`).join('')
    return
  }
  container.innerHTML = groups.length === 1
    ? `<div class="compare-head same"><b>Определение одинаковое на всех ${list.length} шардах</b></div><pre class="ddl">${escapeHTML(base.item.ddl || humanError(base.item.error))}</pre>`
    : `<div class="compare-head differ"><b>Определение различается: ${groups.length} ${plural(groups.length, 'вариант', 'варианта', 'вариантов')}</b><span>${base.shards.length > list.length / 2 ? 'большинство' : 'большинства нет, базовый вариант'} (${base.shards.length}): ${escapeHTML(base.shards.slice(0, 6).join(', '))}${base.shards.length > 6 ? ' …' : ''}</span></div>
      ${groups.slice(1).map((group) => `<section class="ddl-variant"><h4>${escapeHTML(group.shards.join(', '))}</h4>${group.item.error ? `<p class="stage-warn">${escapeHTML(humanError(group.item.error))}</p>` : `<pre class="ddl diff">${lineDiff(base.item.ddl || '', group.item.ddl).map((line) => `<span class="${line.kind}">${line.kind === 'added' ? '+ ' : line.kind === 'removed' ? '− ' : '  '}${escapeHTML(line.text)}</span>`).join('\n')}</pre>`}</section>`).join('')}`
}

// ⌘O: every table of the loaded structure. Enter opens its data,
// ⇧Enter its structure, ⌘Enter inserts the name into the editor.
function showTablePicker() {
  if (document.querySelector('.modal-overlay')) return
  const relations = (state.databaseTree?.schemas || []).flatMap((schema) => schema.relations.map((relation) => ({ schema: schema.name, name: relation.name, kind: relation.kind })))
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay palette-overlay'
  overlay.innerHTML = `<div class="palette" role="dialog" aria-modal="true" aria-label="Перейти к таблице">
    <div class="palette-input">${icon('table')}<input placeholder="${relations.length ? 'Таблица или схема…' : 'Сначала выберите подключение и шарды'}" autocomplete="off" spellcheck="false"/><button class="palette-esc" data-close tabindex="-1">esc</button></div>
    <div class="palette-list" role="listbox"></div>
    <div class="palette-hint">Enter — данные · ⇧Enter — структура · ⌘Enter — вставить имя</div>
  </div>`
  document.body.appendChild(overlay)
  const input = overlay.querySelector('input'), list = overlay.querySelector('.palette-list')
  let visible = [], active = 0
  const close = () => overlay.remove()
  const pick = (item, event) => {
    if (!item) return
    close()
    if (event?.shiftKey) showTableInfo(item.schema, item.name)
    else if (event?.metaKey || event?.ctrlKey) insertIntoEditor(qualifiedIdentifier(item.schema, item.name))
    else openTableData(item.schema, item.name)
  }
  const paint = () => list.querySelectorAll('[data-index]').forEach((row) => { const on = Number(row.dataset.index) === active; row.classList.toggle('active', on); if (on) row.scrollIntoView({ block: 'nearest' }) })
  const render = () => {
    const needle = input.value.trim().toLowerCase()
    visible = relations.filter((item) => !needle || `${item.schema}.${item.name}`.toLowerCase().includes(needle)).slice(0, 200)
    visible.sort((a, b) => Number(!b.name.toLowerCase().startsWith(needle)) - Number(!a.name.toLowerCase().startsWith(needle)))
    active = 0
    list.innerHTML = visible.length ? visible.map((item, index) => `<button class="palette-row" data-index="${index}" tabindex="-1"><span class="palette-copy"><strong>${escapeHTML(item.name)}</strong><small>${escapeHTML(item.schema)}</small></span><span class="palette-group">${item.kind === 'v' ? 'view' : 'table'}</span></button>`).join('') : '<div class="library-empty">Ничего не найдено</div>'
    list.querySelectorAll('[data-index]').forEach((row) => row.addEventListener('click', (event) => pick(visible[Number(row.dataset.index)], event)))
    paint()
  }
  overlay.querySelector('[data-close]').addEventListener('click', close)
  overlay.addEventListener('mousedown', (event) => { if (event.target === overlay) close() })
  input.addEventListener('input', render)
  input.addEventListener('keydown', (event) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); if (visible.length) { active = (active + (event.key === 'ArrowDown' ? 1 : -1) + visible.length) % visible.length; paint() } }
    else if (event.key === 'Enter') { event.preventDefault(); pick(visible[active], event) }
  })
  render()
  input.focus()
}

export { invalidateCatalog, insertIntoEditor, loadDatabaseTree, objectSQL, performObjectAction, qualifiedIdentifier, relationTree, renderCatalogStatus, renderDatabaseTree, showDDL, showRelationActions, showTableInfo, showTablePicker, toggleRelation, warmCatalog }
