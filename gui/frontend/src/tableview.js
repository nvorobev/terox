// Terox Desktop — tableview. A table opened as data: filter and sort run on
// the server, rows come in pages. Every request is a plain read with LIMIT,
// so a large table is safe to open.
import { splitStatements } from './sql-split.js'
import { openSQLTab, runSingle } from './editor.js'
import { renderResult, updateResultProvenance } from './results.js'
import { renderContent, scheduleWorkspaceSave } from './shell.js'
import { activeTab, operationOf, state } from './state.js'
import { qualifiedIdentifier } from './structure.js'
import { escapeHTML, icon } from './ui.js'

const PAGE = 100

function openTableData(schema, name) {
  openSQLTab('', name)
  const tab = activeTab()
  if (!tab) return
  tab.table = { schema, name, where: '', order: null, limit: PAGE }
  tab.sql = tableSQL(tab.table)
  renderContent()
  runTableQuery(tab)
}

function tableSQL(table) {
  const where = table.where.trim()
  const order = table.order ? ` ORDER BY ${quoteIdent(table.order.column)} ${table.order.desc ? 'DESC' : 'ASC'} NULLS LAST` : ''
  // A trailing SQL line comment must not swallow the closing parenthesis, ORDER BY or LIMIT.
  const whereClause = !where ? '' : where.includes('--') ? ` WHERE (${where}\n)` : ` WHERE ${where}`
  return `SELECT * FROM ${qualifiedIdentifier(table.schema, table.name)}${whereClause}${order} LIMIT ${table.limit}`
}

const quoteIdent = (name) => `"${String(name).replaceAll('"', '""')}"`

function tableOrderLabel(table) {
  return table.order ? `${table.order.column} ${table.order.desc ? '↓' : '↑'}${state.selectedPositions.size > 1 ? ' по шардам' : ''}` : 'клик по заголовку — сортировка на сервере'
}

function tableToolbarHTML(tab) {
  const table = tab.table
  return `<form class="table-filter" id="table-filter">
    <span class="table-filter-name">${icon('table')}<b>${escapeHTML(table.schema)}.${escapeHTML(table.name)}</b></span>
    <label class="table-where"><span>WHERE</span><input id="table-where" value="${escapeHTML(table.where)}" placeholder="status = 1 and created_at > now() - interval '1 day'" spellcheck="false" autocomplete="off"/></label>
    <span class="table-order">${escapeHTML(tableOrderLabel(table))}</span>
    <button type="submit" class="tool-button" title="Применить фильтр · Enter">${icon('search')}<span>Применить</span></button>
    <button type="button" class="tool-button" id="table-more" title="Загрузить ещё ${PAGE} строк с каждого шарда">Ещё ${PAGE}</button>
    <button type="button" class="tool-button" id="table-as-sql" title="Открыть этот запрос как обычную консоль">Как SQL</button>
  </form>`
}

function bindTableToolbar(tab) {
  const form = document.querySelector('#table-filter')
  if (!form) return
  const busy = () => tab !== activeTab() || operationOf(tab.id)
  const input = form.querySelector('#table-where')
  input.addEventListener('input', () => {
    if (!tab.table) return
    tab.table.where = input.value
    tab.table.limit = PAGE
    updateResultProvenance()
    scheduleWorkspaceSave()
  })
  form.addEventListener('submit', (event) => {
    event.preventDefault()
    if (busy()) return
    tab.table.where = input.value
    tab.table.limit = PAGE
    runTableQuery(tab)
  })
  form.querySelector('#table-more').addEventListener('click', () => {
    if (busy()) return
    tab.table.where = input.value
    tab.table.limit += PAGE
    runTableQuery(tab)
  })
  form.querySelector('#table-as-sql').addEventListener('click', () => {
    if (busy()) return
    tab.table.where = input.value
    tab.sql = tableSQL(tab.table)
    tab.table = null
    renderContent()
  })
}

// The WHERE text is the user's own SQL: it may not end the statement and
// start another one. The read itself is read-only like any console query.
function runTableQuery(tab) {
  const sqlText = tableSQL(tab.table)
  if (splitStatements(sqlText).length > 1) {
    tab.error = 'В фильтре не должно быть «;» — только условие WHERE'
    if (tab === activeTab()) { state.resultPanel = 'rows'; state.error = tab.error; renderResult() }
    return
  }
  tab.sql = sqlText
  if (tab !== activeTab()) return
  state.resultPanel = 'rows'
  scheduleWorkspaceSave()
  runSingle(sqlText)
}

// Each shard sorts and limits its own rows before merging.
function tableSort(tab, result, index) {
  if (tab !== activeTab() || operationOf(tab.id)) return true
  // Only a merged result has a synthetic first column. Any SQL name,
  // including "shard", can otherwise be a real attribute.
  if (index === 0 && result?.shards?.length > 1) return true
  const column = result?.columns?.[index]
  if (!column) return false
  const order = tab.table.order
  tab.table.order = order?.column === column ? (order.desc ? null : { column, desc: true }) : { column, desc: false }
  tab.table.limit = PAGE
  const label = document.querySelector('.table-order')
  if (label) label.textContent = tableOrderLabel(tab.table)
  runTableQuery(tab)
  return true
}

export { PAGE, bindTableToolbar, openTableData, quoteIdent, runTableQuery, tableSQL, tableSort, tableToolbarHTML }
