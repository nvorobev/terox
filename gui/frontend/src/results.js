// Terox Desktop — results. Generated from the former single main.js; see README.
import { displaySelector } from './shard-selection.js'
import { sortGridRows, prepareGridView } from './grid-model.js'
import { gridHTML, bindGrid, openCellValue } from './result-grid.js'
import { compareShards, differsFromMajority } from './shard-compare.js'
import { diffResults } from './result-diff.js'
import { ExportResult, GuardedCommand } from '../wailsjs/go/main/App'
import { parseSelector, toggleShard } from './connections.js'
import { bindMigrationResult, migrationResultHTML } from './migration.js'
import { renderPlan } from './plan.js'
import { activeTab, editors, operationOf, state } from './state.js'
import { tableSort, tableSQL } from './tableview.js'
import { errorMessage, escapeHTML, icon, plural, showContextMenu, showModal, stripANSI } from './ui.js'

// ---------- structured tool output ----------
function toBlocks(blocks, text, origin = null, generation) {
  const list = blocks?.length ? blocks : [{ kind: 'text', text: stripANSI(text || '') }]
  // PIDs and shard labels only mean something on the cluster they were read from.
  list.origin = origin && { ...origin, configEpoch: state.configEpoch, generation }
  return list
}

function blocksOriginShard(blocks) {
  const origin = blocks.origin
  if (!origin || origin.configEpoch !== state.configEpoch || origin.service !== state.service || origin.storage !== state.storage) return { valid: false, shard: null }
  let positions = null
  try { positions = parseSelector(origin.selector, state.shards) } catch (_) {}
  return { valid: true, generation: origin.generation, shard: positions?.size === 1 ? state.shards.find((item) => positions.has(item.position)) || null : null }
}

const blockViews = new WeakMap()

function renderBlocks(container, blocks) {
  if (!container || !blocks) return
  let views = blockViews.get(blocks)
  if (!views) { views = blocks.map(() => ({ widths: {}, sort: null, selection: null })); blockViews.set(blocks, views) }
  container.innerHTML = blocks.map((block, index) => {
    if (block.kind !== 'table') return `<pre class="tool-text">${escapeHTML(stripANSI(block.text))}</pre>`
    const view = prepareGridView(views[index], block.columns || [], block)
    const rows = sortGridRows(block.rows || [], view.sort)
    const actionable = (block.columns || []).some((name) => ['pid', 'shard', '_terox_shard'].includes(String(name).toLowerCase()))
    return `<section class="tool-table" data-block="${index}"><div class="tool-table-head"><span>${rows.length} ${plural(rows.length, 'строка', 'строки', 'строк')}</span>${actionable ? '<span class="tool-table-hint">правый клик по строке — действия</span>' : ''}<span class="grid-stats" data-grid-stats></span><span class="spacer"></span><button class="result-mode" data-copy-cells disabled title="Копировать диапазон: клик, Shift + клик, ⌘C">${icon('copy')}<span>Копировать</span></button></div>${gridHTML(block.columns || [], rows, view, escapeHTML)}</section>`
  }).join('')
  container.querySelectorAll('[data-block]').forEach((node) => {
    const index = Number(node.dataset.block)
    const block = blocks[index], view = views[index]
    const rows = sortGridRows(block.rows || [], view.sort)
    bindGrid(node, rows, view, () => renderBlocks(container, blocks), openCellValue)
    node.addEventListener('contextmenu', (event) => {
      const cell = event.target.closest('[data-grid-row]')
      if (!cell) return
      event.preventDefault()
      const row = rows[Number(cell.dataset.gridRow)]
      showContextMenu(event.clientX, event.clientY, row.slice(0, 2).join(' · '), blockRowActions(block, row, blocksOriginShard(blocks)))
    })
  })
}

function shardByLabel(value) {
  const text = String(value ?? '')
  const matches = state.shards.filter(shard => text === shard.label ||
    (shard.database && text === `${shard.label}/${shard.database}`))
  return matches.length === 1 ? matches[0] : null
}

function blockRowActions(block, row, origin) {
  const columns = (block.columns || []).map((name) => String(name).toLowerCase())
  const shardColumn = columns.findIndex((name) => name === 'shard' || name === '_terox_shard')
  const pidColumn = columns.indexOf('pid')
  // The shard comes from the row, or from the single shard the table was read
  // from — never from whatever happens to be selected now.
  const shard = !origin?.valid ? null : shardColumn >= 0 ? shardByLabel(row[shardColumn]) : origin.shard
  const { service, storage, configEpoch } = state
  const current = () => state.configEpoch === configEpoch && state.service === service && state.storage === storage
  const items = []
  if (shard && shardColumn >= 0 && state.shards.length > 1) items.push({ label: `Выбрать только шард ${shard.label}`, run: () => current() && toggleShard(shard.position, true, false, true) })
  if (shard && pidColumn >= 0 && /^\d+$/.test(String(row[pidColumn]))) {
    const pid = Number(row[pidColumn])
    items.push({ label: `Отменить запрос · PID ${pid}`, run: () => current() && signalBackendOn(shard, pid, false, origin.generation) })
    items.push({ label: `Завершить соединение · PID ${pid}`, danger: true, run: () => current() && signalBackendOn(shard, pid, true, origin.generation) })
  }
  items.push({ label: 'Копировать строку', run: () => navigator.clipboard.writeText(row.join('\t')).catch(() => {}) })
  return items
}

async function signalBackendOn(shard, pid, terminate, generation) {
  const { service, storage, configEpoch } = state
  if (terminate && !await showModal({ title: 'Разорвать соединение backend?', text: `PID ${pid} на шарде ${shard.label}.`, phrase: 'yes', confirmLabel: 'Terminate', danger: true })) return
  try {
    if (state.configEpoch !== configEpoch || state.service !== service || state.storage !== storage) return
    const result = await GuardedCommand({ service, storage, generation, selector: [shard.position, shard.position].join('..'), command: `\\${terminate ? 'terminate' : 'cancel'} ${pid}`, confirmation: terminate ? 'yes' : '', writeMode: state.writeMode })
    await showModal({ title: terminate ? 'Соединение завершено' : 'Запрос отменён', text: stripANSI(result.text).trim() || `PID ${pid} · ${shard.label}`, confirmLabel: 'Готово' })
  } catch (error) {
    await showModal({ title: 'Сигнал не отправлен', text: errorMessage(error), confirmLabel: 'Закрыть', danger: true })
  }
}

function renderQuick(container, quick) {
  if (quick.loading) { container.innerHTML = `<div class="empty-state"><span class="spinner"></span><strong>${quick.kind === 'count' ? 'Считаю строки…' : 'Ищу по шардам…'}</strong><span>${escapeHTML(quick.command)}</span></div>`; return }
  if (quick.error) { container.innerHTML = `<div class="error-state"><span>!</span><div><strong>${quick.kind === 'count' ? 'Подсчёт не выполнен' : 'Поиск не выполнен'}</strong><p>${escapeHTML(quick.error)}</p></div></div>`; return }
  let found = null
  const sameTarget = quick.origin && quick.origin.service === state.service && quick.origin.storage === state.storage
  try { if (quick.found && sameTarget) found = parseSelector(quick.found, state.shards) } catch (_) {}
  const single = found?.size === 1 ? state.shards.find((shard) => found.has(shard.position)) : null
  container.innerHTML = `<div class="quick-head"><code>${escapeHTML(quick.command)}</code><span>${escapeHTML(quick.target || '')}</span><span class="spacer"></span>${single ? `<button class="secondary" data-quick-go>Перейти на шард ${escapeHTML(single.label)}</button>` : ''}</div><div class="tool-blocks" data-quick-blocks></div>`
  renderBlocks(container.querySelector('[data-quick-blocks]'), quick.blocks)
  container.querySelector('[data-quick-go]')?.addEventListener('click', () => toggleShard(single.position, true, false, true))
}

function renderResult() {
  const card = document.querySelector('#result-card')
  if (!card) return
  const tab = activeTab()
  if (!tab) return
  if (tab.migration?.on) { card.innerHTML = migrationResultHTML(tab.migration); bindMigrationResult(card, tab); return }
  const result = state.response
  const quick = tab.quick
  const plan = tab.plan
  const busy = Boolean(operationOf(state.activeTabId))
  const live = busy && !result && !state.error ? operationOf(state.activeTabId) : null
  if (live?.partial?.length && (!state.resultPanel || state.resultPanel === 'rows' || state.resultPanel === 'shards' || state.resultPanel === 'compare')) {
    renderLive(card, live)
    return
  }
  if (!result && !state.error && !quick && !plan) {
    if (tab.selectionReset && !state.selectedPositions.size && !busy) {
      card.innerHTML = '<div class="empty-state"><strong>Состав шардов изменился</strong><span>Выберите шарды заново.</span></div>'
      return
    }
    card.innerHTML = `<div class="empty-state"><div class="${busy ? 'spinner' : 'empty-glyph'}">${busy ? '' : '⌁'}</div><strong>${busy ? 'Выполняется запрос…' : 'Результат появится здесь'}</strong><span>${busy ? 'Можно остановить выполнение кнопкой в этой вкладке.' : !state.selectedPositions.size ? 'Выберите шарды слева, затем введите SQL и нажмите ⌘↵.' : '⌘↵ — запрос под курсором или выделение · ⇧⌘↵ — все запросы вкладки.'}</span></div>`
    return
  }
  const allRows = result?.rows ?? []
  const columns = result?.columns ?? []
  const shards = result?.shards ?? []
  let comparison = null
  if (result && shards.length > 1) {
    if (tab._compareCache?.result !== result) {
      tab._compareCache = { result, value: compareShards(columns, allRows, shards, result.arrayInfo, result.columnTypes, result.isWrite) }
    }
    comparison = tab._compareCache.value
    if (comparison) {
      comparison.incomplete = result.truncated || result.partial || result.cancelled || shards.some(shard => shard.state !== 'ok')
      comparison.expected = shards.length
      comparison.schemaMismatch = result.schemaMismatch
    }
  }
  let panel = state.resultPanel
  if (panel === 'quick' && !quick) panel = 'rows'
  if (panel === 'plan' && !plan) panel = 'rows'
  if (panel === 'compare' && !comparison) panel = 'rows'
  if (panel === 'shards' && !result) panel = 'rows'
  let changes = null
  if (result && tab.pinned && tab.pinned.response !== result) {
    if (tab._changesCache?.result !== result || tab._changesCache?.pinned !== tab.pinned.response) {
      tab._changesCache = {
        result,
        pinned: tab.pinned.response,
        value: diffResults(tab.pinned.response, result),
      }
    }
    changes = tab._changesCache.value
    if ([result, tab.pinned.response].some(r => r.partial || r.cancelled || r.truncated || r.shards?.some(s => s.state !== 'ok'))) changes = { incomplete: true }
  }
  if (panel === 'changes' && !changes) panel = 'rows'
  if (panel !== 'quick' && panel !== 'plan' && !result && !state.error && !busy) panel = plan ? 'plan' : 'quick'
  const needle = state.resultFilter.toLowerCase()
  const view = tab.gridView ||= { widths: {}, sort: null, selection: null }
  if (result) prepareGridView(view, columns, result)
  // ORDER BY and pagination in table tabs are local to each shard.
  view.perShard = Boolean(tab.table && shards.length > 1)
  view.onSort = tab.table ? (column) => tableSort(tab, result, column) : null
  if (tab.table) {
    if (tab.table.order) {
      const index = columns.indexOf(tab.table.order.column)
      view.sort = index >= 0 ? { column: index, direction: tab.table.order.desc ? -1 : 1 } : null
    } else {
      view.sort = null
    }
  }
  const filteredRows = !needle ? allRows : allRows.filter((row) => {
    const matches = row.some((cell) => String(cell ?? '').toLowerCase().includes(needle))
    return state.resultFilterInvert ? !matches : matches
  })
  const rows = tab.table ? filteredRows : sortGridRows(filteredRows, view.sort, result?.columnTypes)
  const cancelled = shards.filter(item => item.state === 'cancelled').length
  const succeeded = shards.filter(item => item.state === 'ok').length
  const failed = shards.length - succeeded - cancelled
  const shardSummary = `Статус по шардам: ошибок ${failed}${cancelled ? ', отменено ' + cancelled : ''}`
  const duration = result && state.boot?.timing ? `${result.durationMs} ms` : ''
  const stateLabel = (item) => item.error || ({ ok: 'Успешно', cancelled: 'Остановлено', error: 'Ошибка', failed: 'Ошибка' })[item.state] || item.state
  const slowest = Math.max(1, ...shards.map((item) => item.durationMs || 0))
  const lastRun = tab.lastRun
  const set = tab.resultSet?.length > 1 ? tab.resultSet : null
  // A failed SELECT is not an empty result. Keep the shard tab for details
  // and do not suppress successful rows when only some shards failed.
  const failedRead = !result?.isWrite && shards.length > 0 && succeeded === 0 && !allRows.length
  const cause = failedRead && (shards.find(item => item.error && item.state !== 'cancelled') || shards[0])
  const readError = cause ? [cause.label, cause.sqlState, stateLabel(cause)].filter(Boolean).join(' · ') : ''
  const problem = state.error || readError
  const rowsBody = problem
    ? `<div class="error-state"><span>!</span><div><strong>${result?.cancelled ? 'Запрос остановлен' : 'Запрос не выполнен'}</strong><p>${escapeHTML(problem)}</p></div></div>`
    : !result ? '<div class="empty-state"><span class="spinner"></span><strong>Выполняется запрос…</strong></div>' : `
    <div class="result-head">
      <div class="result-badges"><input class="result-filter" id="result-filter" value="${escapeHTML(state.resultFilter)}" placeholder="Фильтр строк…" aria-label="Фильтр строк"/><label class="invert-filter"><input type="checkbox" id="invert-filter" ${state.resultFilterInvert ? 'checked' : ''}/> Исключить</label><span class="row-count">${rows.length === allRows.length ? `${rows.length} ${plural(rows.length, 'строка', 'строки', 'строк')}` : `${rows.length} из ${allRows.length}`}</span></div>
      <div class="result-badges"><span class="grid-stats" data-grid-stats></span><button class="result-mode ${tab.pinned ? 'pinned' : ''}" id="pin-result" title="${tab.pinned ? 'Закреплён результат от ' + tab.pinned.at + '. Нажмите, чтобы закрепить текущий' : 'Закрепить результат, чтобы после следующего запуска увидеть, что изменилось'}">${icon('pin')}<span>${tab.pinned ? 'Закреплено' : 'Закрепить'}</span></button><button class="result-mode" data-copy-cells disabled title="Копировать диапазон: клик, Shift + клик, ⌘C">${icon('copy')}<span>Копировать</span></button><button class="result-mode" id="export-csv" title="Экспорт показанных строк в CSV">${icon('download')}<span>CSV</span></button><button class="result-mode" id="export-json" title="Экспорт показанных строк в JSON">${icon('download')}<span>JSON</span></button><button class="result-mode" id="toggle-expanded">${state.boot?.expanded ? 'Таблица' : 'По записи'}</button></div>
    </div>
    ${columns.length ? resultRowsHTML(columns, rows) : allRows.length ? '<div class="no-rows">Результат без столбцов</div>' : '<div class="no-rows">Команда завершилась без табличного результата</div>'}`
  const body = panel === 'plan' ? '<div class="plan-view" data-plan></div>'
    : panel === 'quick' ? '<div class="quick-result" data-quick></div>'
    : panel === 'compare' ? compareHTML(comparison)
    : panel === 'changes' ? changesHTML(changes, tab.pinned)
    : panel === 'shards' ? `<div class="table-scroll shard-table"><table><thead><tr><th>Шард</th><th>База</th><th>Строки</th><th>Время</th><th>Статус</th></tr></thead><tbody>${shards.map((item) => `<tr class="${escapeHTML(item.state)}"><td>${escapeHTML(item.label)}</td><td>${escapeHTML(item.database)}</td><td>${item.rows || item.affected || 0}</td><td><span class="duration-bar"><i style="width:${Math.max(2, (item.durationMs || 0) / slowest * 100)}%"></i></span>${item.durationMs} ms</td><td><span class="state-pill">${escapeHTML(stateLabel(item))}</span></td></tr>`).join('')}</tbody></table></div>`
    : rowsBody
  card.innerHTML = `
    <div class="result-bar">
      <div class="result-tabs" role="tablist" aria-label="Результаты выполнения">
        ${result || state.error || busy ? `<button role="tab" aria-selected="${panel === 'rows'}" data-result-panel="rows">Данные <span class="${problem ? 'bad' : ''}">${problem ? '!' : allRows.length}</span></button>` : ''}
        ${result ? `<button role="tab" aria-selected="${panel === 'shards'}" data-result-panel="shards">Шарды <span class="${failed ? 'bad' : ''}">${succeeded}/${shards.length}</span></button>` : ''}
        ${changes ? `<button role="tab" aria-selected="${panel === 'changes'}" data-result-panel="changes" title="Что изменилось с закреплённого результата">Изменения <span class="${changes.comparable && (changes.added.length + changes.removed.length + changes.changed.length) ? 'bad' : ''}">${changes.comparable ? changes.added.length + changes.removed.length + changes.changed.length : '≠'}</span></button>` : ''}
        ${comparison ? `<button role="tab" aria-selected="${panel === 'compare'}" data-result-panel="compare" title="Сравнить результат между шардами">Сравнение ${comparisonBadge(comparison)}</button>` : ''}
        ${quick ? `<button role="tab" aria-selected="${panel === 'quick'}" data-result-panel="quick">${quick.kind === 'count' ? 'Count' : 'Поиск'}</button>` : ''}
        ${plan ? `<button role="tab" aria-selected="${panel === 'plan'}" data-result-panel="plan">План${plan.data ? ` <span class="${plan.data.groups.some((group) => group.findings.some((item) => item.severity !== 'INFO')) ? 'bad' : ''}">${plan.data.groups.reduce((sum, group) => sum + group.findings.length, 0)}</span>` : ''}</button>` : ''}
      </div>
      ${set ? `<div class="result-set" role="group" aria-label="Результаты запросов">${set.map((entry, index) => `<button class="${index === tab.resultIndex ? 'active' : ''} ${entry.error ? 'bad' : ''}" data-result-index="${index}" title="${escapeHTML(entry.sql.slice(0, 300))}">${index + 1}</button>`).join('')}</div>` : ''}
      ${shards.length > 1 ? `<button class="shard-strip" data-result-panel="shards" aria-label="${shardSummary}" title="${shardSummary}">${shards.slice(0, 160).map((item) => `<i class="${escapeHTML(item.state)}" title="${escapeHTML(item.label)} · ${escapeHTML(stateLabel(item))} · ${item.durationMs} ms"></i>`).join('')}</button>` : ''}
      <span class="spacer"></span>
      ${result?.cancelled ? '<span class="result-flag">Остановлено</span>' : ''}${result?.truncated || result?.partial || (succeeded > 0 && succeeded < shards.length) ? '<span class="result-flag">Неполный результат</span>' : ''}
      <span class="result-duration">${duration}</span>
    </div>
    ${body}
    ${lastRun && panel !== 'quick' && panel !== 'plan' ? `<div class="result-context"><span>${escapeHTML(lastRun.service)}/${escapeHTML(lastRun.storage)} · ${escapeHTML(displaySelector(lastRun.selector))}</span><span class="stale-result" id="stale-result"></span><details><summary>Выполненный SQL</summary><pre>${escapeHTML(lastRun.sql)}</pre></details></div>` : ''}`
  card.querySelectorAll('[data-result-panel]').forEach((button) => button.addEventListener('click', () => { state.resultPanel = button.dataset.resultPanel; renderResult() }))
  card.querySelectorAll('[data-result-index]').forEach((button) => button.addEventListener('click', () => {
    const entry = set[Number(button.dataset.resultIndex)]
    tab.resultIndex = Number(button.dataset.resultIndex)
    tab.response = state.response = entry.response; tab.error = state.error = entry.error; tab.lastRun = entry.lastRun
    if (state.resultPanel === 'quick' || state.resultPanel === 'plan') state.resultPanel = 'rows'
    renderResult()
  }))
  if (panel === 'quick') { renderQuick(card.querySelector('[data-quick]'), quick); return }
  if (panel === 'plan') { renderPlan(card.querySelector('[data-plan]'), plan); return }
  document.querySelector('#toggle-expanded')?.addEventListener('click', () => { state.boot.expanded = !state.boot.expanded; renderResult() })
  document.querySelector('#result-filter')?.addEventListener('input', (event) => {
    const start = event.target.selectionStart, end = event.target.selectionEnd
    state.resultFilter = event.target.value; view.selection = null; renderResult()
    requestAnimationFrame(() => { const input = document.querySelector('#result-filter'); input?.focus(); input?.setSelectionRange(start, end) })
  })
  document.querySelector('#invert-filter')?.addEventListener('change', (event) => { state.resultFilterInvert = event.target.checked; view.selection = null; renderResult() })
  document.querySelector('#export-csv')?.addEventListener('click', () => exportResult('csv', columns, rows))
  document.querySelector('#export-json')?.addEventListener('click', () => exportResult('json', columns, rows))
  document.querySelector('#pin-result')?.addEventListener('click', () => {
    tab.pinned = { response: result, sql: tab.lastRun?.sql || '', at: new Date().toLocaleTimeString('ru') }
    renderResult()
  })
  if (panel === 'rows' && result && !problem) bindGrid(card, rows, view, renderResult, openCellValue)
  updateResultProvenance()
}

function comparisonBadge(comparison) {
  if (comparison.incomplete) return '<span class="bad">?</span>'
  if (comparison.schemaMismatch) return '<span class="bad">≠</span>'
  return comparison.variants.length > 1 ? `<span class="bad">≠ ${comparison.variants.length}</span>` : '<span>=</span>'
}

function compareHTML(comparison) {
  const letter = (index) => String.fromCharCode(65 + index % 26)
  const total = comparison.shards.length
  if (comparison.schemaMismatch) {
    return '<div class="compare-head differ"><b>Схемы результатов различаются</b><span>Проверьте состав, порядок и типы столбцов. В общей таблице отсутствующий столбец выглядит как NULL.</span></div>'
  }
  let head = comparison.incomplete
    ? `<div class="compare-head differ"><b>Неполная выборка: ${total} из ${comparison.expected} шардов. Сравнение только полученных строк.</b></div>`
    : comparison.variants.length === 1
    ? `<div class="compare-head same"><b>Одинаковый результат на всех ${total} шардах</b><span>${comparison.variants[0].rows} ${plural(comparison.variants[0].rows, 'строка', 'строки', 'строк')} на каждом</span></div>`
    : `<div class="compare-head differ"><b>Результат различается: ${comparison.variants.length} ${plural(comparison.variants.length, 'вариант', 'варианта', 'вариантов')}</b>${comparison.variants.map((variant, index) => `<span class="variant v${Math.min(index, 3)}">${letter(index)} · ${variant.labels.length} ${plural(variant.labels.length, 'шард', 'шарда', 'шардов')}${variant.labels.length <= 4 ? `: ${escapeHTML(variant.labels.join(', '))}` : ''}</span>`).join('')}</div>`
  if (comparison.singleRow) {
    if (!comparison.incomplete && comparison.majority?.some(value => value === null)) {
      head += '<div class="compare-head differ">В части столбцов большинства нет.</div>'
    }
    const totals = comparison.totals.some((value) => value !== null)
    return `${head}<div class="table-scroll compare-table"><table><thead><tr><th>Шард</th>${comparison.dataColumns.map((name, column) => `<th class="${comparison.differing[column] ? 'differs' : ''}">${escapeHTML(name)}</th>`).join('')}</tr></thead><tbody>${comparison.shards.map((shard) => `<tr><td>${escapeHTML(shard.label)}</td>${comparison.dataColumns.map((_, column) => `<td class="${differsFromMajority(comparison, shard, column) ? 'differs' : ''}">${!shard.values ? '<i>нет строки</i>' : shard.values[column] == null ? '<i>NULL</i>' : escapeHTML(shard.values[column])}</td>`).join('')}</tr>`).join('')}</tbody>${totals ? `<tfoot><tr><td>Σ по шардам</td>${comparison.totals.map((value) => `<td>${value === null ? '' : escapeHTML(value)}</td>`).join('')}</tr></tfoot>` : ''}</table></div>`
  }
  const most = Math.max(1, ...comparison.shards.map((shard) => shard.rows))
  return `${head}<div class="table-scroll compare-table"><table><thead><tr><th>Шард</th><th>Строк</th><th>Вариант результата</th></tr></thead><tbody>${comparison.shards.map((shard) => `<tr><td>${escapeHTML(shard.label)}</td><td><span class="duration-bar"><i style="width:${Math.max(2, shard.rows / most * 100)}%"></i></span>${shard.rows}</td><td><span class="variant v${Math.min(shard.variant, 3)}">${letter(shard.variant)}</span></td></tr>`).join('')}</tbody></table></div>`
}

function updateResultProvenance() {
  const run = activeTab()?.lastRun
  const node = document.querySelector('#stale-result')
  if (!node || !run) return
  const otherTarget = run.service !== state.service || run.storage !== state.storage || run.selector !== state.selector
  const tab = activeTab()
  const otherText = (tab?.table ? tableSQL(tab.table) : editors.sql?.state.doc.toString() ?? tab?.sql) !== run.document
  node.textContent = otherTarget ? 'Результат для другого набора шардов' : otherText ? 'Результат предыдущего текста запроса' : ''
}

async function exportResult(format, columns, rows) {
  try {
    const result = state.response
    const kinds = new Map((result?.rows || []).map((row, i) => [row, result.jsonKinds?.[i] || '']))
    const incomplete = result?.partial || result?.truncated || result?.cancelled || result?.shards?.some(s => s.state !== 'ok')
    const summary = `Строк: ${rows.length} из ${result?.rows?.length ?? rows.length}${incomplete ? '. Результат неполный.' : ''}`
    if (incomplete && !await showModal({ title: 'Экспортировать только полученные строки?', text: summary, confirmLabel: 'Экспортировать' })) return
    const path = await ExportResult(format, columns, rows, rows.map(row => kinds.get(row) || ''))
    if (path) await showModal({ title: 'Результат экспортирован', text: `${summary}\n${path}`, confirmLabel: 'Готово' })
  } catch (error) { await showModal({ title: 'Экспорт не выполнен', text: errorMessage(error), confirmLabel: 'Закрыть', danger: true }) }
}

function resultRowsHTML(columns, rows) {
  if (state.boot?.expanded) return `<div class="expanded-scroll">${rows.length > EXPANDED_LIMIT ? `<div class="plan-note">Показаны первые ${EXPANDED_LIMIT} записей из ${rows.length}. Для всех строк переключитесь в таблицу.</div>` : ''}${rows.slice(0, EXPANDED_LIMIT).map((row, index) => `<article class="expanded-row"><strong>Запись ${index + 1}</strong>${columns.map((column, col) => `<div><b>${escapeHTML(column)}</b><span>${row[col] === null ? '<i>NULL</i>' : escapeHTML(row[col])}</span></div>`).join('')}</article>`).join('')}</div>`
  return gridHTML(columns, rows, activeTab().gridView, escapeHTML)
}

const EXPANDED_LIMIT = 500
const LIVE_ROW_LIMIT = 5000

let liveTimer = 0
// Shards answer one by one; repaint at most a few times per second.
function scheduleLiveRender(operation) {
  if (liveTimer) return
  liveTimer = setTimeout(() => {
    liveTimer = 0
    if (state.page === 'query' && operationOf(state.activeTabId) === operation && !state.response) renderResult()
  }, 150)
}

function renderLive(card, operation) {
  const parts = operation.partial
  const total = operation.progress?.total || parts.length
  const multi = total > 1
  const columns = [], indices = new Map()
  const mappings = parts.map(part => {
    const seen = new Map()
    return (part.columns || []).map(name => {
      const occurrence = (seen.get(name) || 0) + 1
      seen.set(name, occurrence)
      const key = JSON.stringify([name, occurrence])
      if (!indices.has(key)) { indices.set(key, columns.length); columns.push(name) }
      return indices.get(key)
    })
  })
  const rows = []
  for (const [index, part] of parts.entries()) {
    if (!mappings[index].length) continue
    for (const row of part.rows || []) {
      if (rows.length >= LIVE_ROW_LIMIT) break
      const aligned = Array(columns.length).fill(null)
      mappings[index].forEach((dest, src) => { aligned[dest] = row[src] ?? null })
      rows.push(multi ? [part.label, ...aligned] : aligned)
    }
  }
  if (multi && columns.length) {
    let name = columns.includes('shard') ? '_terox_shard' : 'shard'
    while (columns.includes(name)) name += '_'
    columns.unshift(name)
  }
  const cancelled = parts.filter(part => part.state === 'cancelled').length
  const failed = parts.filter(part => part.state !== 'ok' && part.state !== 'cancelled').length
  operation.liveView ||= { widths: {}, sort: null, selection: null }
  const view = prepareGridView(operation.liveView, columns, operation)
  const pending = Math.max(0, total - parts.length)
  card.innerHTML = `
    <div class="result-bar">
      <div class="result-tabs"><button role="tab" aria-selected="true">Данные <span>${rows.length}${rows.length >= LIVE_ROW_LIMIT ? '+' : ''}</span></button></div>
      <button class="shard-strip live" aria-label="Ответили ${parts.length} из ${total} шардов">${parts.map((part) => `<i class="${escapeHTML(part.state)}" title="${escapeHTML(part.label)} · ${part.state === 'ok' ? `${escapeHTML(String(part.rowCount ?? (Array.isArray(part.rows) ? part.rows.length : part.rows)))} строк · ${escapeHTML(String(part.durationMs ?? 0))} ms` : escapeHTML(part.error || part.state)}"></i>`).join('')}${Array.from({ length: Math.min(pending, 160) }, () => '<i class="pending"></i>').join('')}</button>
      <span class="spacer"></span>
      <span class="result-duration"><span class="spinner"></span> ответили ${parts.length} из ${total}${failed ? ` · ошибок: ${failed}` : ''}${cancelled ? ` · отменено: ${cancelled}` : ''}</span>
    </div>
    <div class="plan-note live-note">Строки приходят по мере ответа шардов (до 200 с каждого). Полный результат, сортировка, фильтр и экспорт — после завершения.</div>
    ${columns.length ? gridHTML(columns, rows, view, escapeHTML) : '<div class="empty-state"><span class="spinner"></span><strong>Ждём ответа шардов…</strong></div>'}`
  if (columns.length) bindGrid(card, rows, view, () => renderResult(), openCellValue)
}

function changesHTML(diff, pinned) {
  if (diff.typeMismatch) return '<div class="compare-head differ"><b>Типы столбцов изменились между запросами</b></div>'
  if (diff.schemaMismatch) return '<div class="compare-head differ"><b>Сравнение недоступно: схемы на шардах различаются</b></div>'
  if (diff.incomplete) return '<div class="compare-head differ"><b>Сравнение недоступно: один из результатов неполный</b></div>'
  if (!diff.comparable) return `<div class="compare-head differ"><b>Колонки изменились — сравнивать нечего</b><span>было: ${escapeHTML(diff.columnsBefore.join(', '))}</span></div>`
  const total = diff.added.length + diff.removed.length + diff.changed.length
  const cell = (value, changed) => `<td class="${changed ? 'differs' : ''}">${value == null ? '<i>NULL</i>' : escapeHTML(value)}</td>`
  const section = (title, kind, rows) => rows.length ? `<tr class="diff-section ${kind}"><td colspan="${diff.columns.length + 1}">${title} · ${rows.length}</td></tr>${rows.slice(0, 500).map((row) => `<tr class="${kind}"><td>${kind === 'added' ? '+' : '−'}</td>${row.map((value) => cell(value)).join('')}</tr>`).join('')}` : ''
  return `<div class="compare-head ${total ? 'differ' : 'same'}"><b>${total ? `Изменилось строк: ${total}` : 'Результат не изменился'}</b><span>с закреплённого в ${escapeHTML(pinned.at)}${diff.keyed ? ` · строки сопоставлены по ${escapeHTML(diff.columns.slice(0, diff.keyLength).join(' + '))}` : ' · сравнение строк целиком'}</span></div>
    <div class="table-scroll compare-table changes-table"><table><thead><tr><th></th>${diff.columns.map((name) => `<th>${escapeHTML(name)}</th>`).join('')}</tr></thead><tbody>
      ${diff.changed.length ? `<tr class="diff-section changed"><td colspan="${diff.columns.length + 1}">Изменились · ${diff.changed.length}</td></tr>${diff.changed.slice(0, 500).map((item) => `<tr class="changed"><td>~</td>${item.after.map((value, index) => item.cells.includes(index) ? `<td class="differs" title="было: ${escapeHTML(item.before[index] ?? 'NULL')}">${value == null ? '<i>NULL</i>' : escapeHTML(value)}</td>` : cell(value)).join('')}</tr>`).join('')}` : ''}
      ${section('Появились', 'added', diff.added)}
      ${section('Исчезли', 'removed', diff.removed)}
    </tbody></table></div>`
}

export { EXPANDED_LIMIT, LIVE_ROW_LIMIT, blockRowActions, blockViews, blocksOriginShard, changesHTML, compareHTML, exportResult, liveTimer, renderBlocks, renderLive, renderQuick, renderResult, resultRowsHTML, scheduleLiveRender, shardByLabel, signalBackendOn, toBlocks, updateResultProvenance }
