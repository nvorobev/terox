// Terox Desktop — connections. Generated from the former single main.js; see README.
import { displaySelector, updateShardSelection, filterShards, changeVisibleShards, parseSelector } from './shard-selection.js'
import { DeleteShardSet, DisableWrite, EnableWrite, ImportShardSet, SaveShardSet, ShardHealth, ShardSets, Shards } from '../wailsjs/go/main/App'
import { nextTabTitle, refreshTabLabels, renderRunning, restoreResultView, stopWatch, syncActiveTabContext } from './editor.js'
import { loadStages } from './migration.js'
import { renderResult, updateResultProvenance } from './results.js'
import { renderContent, scheduleWorkspaceSave } from './shell.js'
import { activeTab, selectedStorage, state } from './state.js'
import { invalidateCatalog, warmCatalog } from './structure.js'
import { askText, errorMessage, escapeHTML, humanError, icon, plural, showModal, toggleSet } from './ui.js'

function renderSidebar() {
  const services = state.boot?.services ?? []
  document.querySelector('#service-count').textContent = services.length
  document.querySelector('#services').innerHTML = services.length ? services.map((service) => {
    const serviceOpen = state.expandedServices.has(service.name)
    return `<div class="service-group ${serviceOpen ? 'open' : ''}">
      <button class="service-name" data-toggle-service="${escapeHTML(service.name)}"><span class="tree-caret">${icon('chevron')}</span>${icon('db')}<span class="service-title">${escapeHTML(service.name)}</span><em>${service.storages.length}</em></button>
      <div class="storage-list">${service.storages.map((storage) => storageTree(service, storage)).join('')}</div>
    </div>`
  }).join('') : '<div class="tree-loading">Подключений пока нет. Нажмите +, чтобы добавить кластер.</div>'
  document.querySelectorAll('[data-toggle-service]').forEach((button) => button.addEventListener('click', () => {
    toggleSet(state.expandedServices, button.dataset.toggleService)
    renderSidebar()
  }))
  document.querySelectorAll('[data-storage]').forEach((button) => button.addEventListener('click', () => selectTarget(button.dataset.service, button.dataset.storage, true)))
  document.querySelectorAll('[data-shard-position]').forEach((input) => input.addEventListener('click', (event) => toggleShard(Number(input.dataset.shardPosition), input.checked, event.shiftKey)))
  document.querySelectorAll('[data-shard-only]').forEach((button) => button.addEventListener('click', () => toggleShard(Number(button.dataset.shardOnly), true, false, true)))
  document.querySelector('[data-shard-expand]')?.addEventListener('click', showShardPicker)
  const shardSearch = document.querySelector('[data-tree-shard-search]')
  shardSearch?.addEventListener('input', (event) => {
    state.shardAnchor = null
    state.shardSearch = { target: `${state.service}/${state.storage}`, query: event.target.value }
    const cursor = event.target.selectionStart
    const scroll = document.querySelector('.pane-connections #services')?.scrollTop
    renderSidebar()
    const input = document.querySelector('[data-tree-shard-search]')
    input?.focus(); input?.setSelectionRange(cursor, cursor)
    if (scroll !== undefined) document.querySelector('.pane-connections #services').scrollTop = scroll
  })
  shardSearch?.addEventListener('keydown', (event) => {
    if (event.key !== 'Enter') return
    event.preventDefault()
    applyShardQuery(event.target.value)
  })
  document.querySelectorAll('[data-select-all]').forEach((button) => button.addEventListener('click', () => selectAllShards(button.dataset.selectAll)))
  const setsKey = `${state.service}/${state.storage}`
  document.querySelectorAll('[data-shard-set]').forEach((button) => button.addEventListener('click', async () => {
    const set = state.shardSets.list[Number(button.dataset.shardSet)]
    if (!set) return
    try { parseSelector(set.selector, state.shards) } catch (error) {
      await showModal({ title: `Набор «${set.name}» не подходит`, text: `${displaySelector(set.selector)}: ${errorMessage(error)}\nВ ${setsKey} сейчас ${state.shards.length} ${plural(state.shards.length, 'шард', 'шарда', 'шардов')}. Удалите набор и сохраните заново.`, confirmLabel: 'Понятно' })
      return
    }
    applyShardQuery(set.selector)
  }))
  document.querySelectorAll('[data-set-conflict]').forEach(button => button.addEventListener('click', () => {
    resolveSetConflict(state.shardSets.conflicts[Number(button.dataset.setConflict)])
  }))
  document.querySelectorAll('[data-shard-set-remove]').forEach((button) => button.addEventListener('click', async () => {
    const set = state.shardSets.list[Number(button.dataset.shardSetRemove)]
    if (!set) return
    try { await DeleteShardSet(state.service, state.storage, set.name, set.selector) } catch (error) { await showModal({ title: 'Набор не удалён', text: humanError(error), confirmLabel: 'Закрыть' }) }
    loadShardSets()
  }))
  document.querySelector('[data-shard-set-add]')?.addEventListener('click', async () => {
    const { service, storage, selector, configEpoch, shardSets } = state
    const name = await askText({ title: 'Сохранить набор шардов', text: `${setsKey} · шарды ${displaySelector(selector)}\nНабор доступен и в CLI: \\s @имя`, placeholder: 'Например, canary' })
    if (!name || configEpoch !== state.configEpoch || state.service !== service || state.storage !== storage) return
    const expected = shardSets?.key === setsKey ? shardSets.list.find(set => set.name === name)?.selector || '' : ''
    try { await SaveShardSet(service, storage, name, selector, expected) } catch (error) {
      await showModal({ title: 'Набор не сохранён', text: humanError(error), confirmLabel: 'Закрыть' })
    }
    loadShardSets()
  })
  renderContext()
}

function storageTree(service, storage) {
  const key = `${service.name}/${storage.name}`
  const selected = service.name === state.service && storage.name === state.storage
  const open = state.expandedStorages.has(key)
  const shards = selected ? state.shards : []
  const query = state.shardSearch?.target === key ? state.shardSearch.query : ''
  const visible = filterShards(shards, query)
  const branch = !shards.length ? '<span class="shard-hint">Загружаю шарды…</span>' : `
      ${shards.length > 1 ? `<div class="shard-controls"><div class="shard-search-line"><input class="shard-search" data-tree-shard-search value="${escapeHTML(query)}" placeholder="Поиск или селектор: 0..3,7" aria-label="Поиск шардов или селектор" title="Enter — применить как селектор (0..3,7 или имя) либо выбрать найденные" spellcheck="false"/><button class="shard-expand" data-shard-expand title="Открыть большой список шардов">Развернуть</button></div>
      <div class="shard-tools"><span><b>${state.selectedPositions.size}</b> из ${shards.length}</span><button data-select-all="all">${query.trim() ? 'Найденные' : 'Все'}</button><button data-select-all="none">Снять</button><button data-select-all="invert" title="Инвертировать выбор">Инверт.</button></div></div>` : ''}
      <div class="shard-list">${visible.map((shard) => {
        const on = state.selectedPositions.has(shard.position)
        const health = selected && state.health?.key === key ? state.health.byLabel.get(shard.label) : null
        const down = health && !health.ok
        return `<div class="shard-choice-row ${on ? 'checked' : ''} ${down ? 'down' : ''}" title="${escapeHTML(shard.label)} · ${escapeHTML(shard.database)}&#10;${escapeHTML(shard.host)}:${shard.port}${health ? `&#10;${down ? `недоступен: ${escapeHTML(humanError(health.error))}` : `ping ${health.latencyMs} ms`}` : ''}">
        <label class="shard-leaf">
          <input type="checkbox" data-shard-position="${shard.position}" ${on ? 'checked' : ''}/><span class="checkmark">✓</span>
          <span class="shard-pos">${shard.position}</span><b>${escapeHTML(shard.label)}</b>${down ? '<span class="shard-down" aria-label="недоступен">нет связи</span>' : ''}${shard.label === shard.database ? '' : `<small>${escapeHTML(shard.database)}</small>`}
        </label>${shards.length > 1 ? `<button class="shard-only" data-shard-only="${shard.position}" title="Выбрать только ${escapeHTML(shard.label)}" aria-label="Выбрать только ${escapeHTML(shard.label)}">только</button>` : ''}</div>`
      }).join('')}${visible.length ? '' : '<span class="shard-hint">Шарды не найдены</span>'}</div>
      ${shards.length > 1 ? `<div class="shard-sets">${(state.shardSets.key === key ? state.shardSets.list : []).map((set, index) => `<span class="shard-set ${set.selector === state.selector ? 'active' : ''}"><button data-shard-set="${index}" title="Выбрать шарды ${escapeHTML(displaySelector(set.selector))}">${escapeHTML(set.name)}</button><button class="shard-set-remove" data-shard-set-remove="${index}" title="Удалить набор «${escapeHTML(set.name)}»" aria-label="Удалить набор ${escapeHTML(set.name)}">×</button></span>`).join('')}<button class="shard-set-add" data-shard-set-add title="Сохранить текущий выбор как именованный набор" ${state.selectedPositions.size ? '' : 'disabled'}>${icon('plus')}<span>набор</span></button></div>
      ${(state.shardSets.key === key ? state.shardSets.conflicts || [] : []).map((set, index) =>
        `<button class="shard-set-add" data-set-conflict="${index}">Конфликт: ${escapeHTML(set.name)} · сохранить под другим именем</button>`).join('')}
      <span class="shard-hint">⇧ клик — диапазон · Enter в поле — выбрать найденные</span>` : ''}`
  return `<div class="storage-node ${open ? 'open' : ''} ${selected ? 'current' : ''}">
    <button class="storage ${selected ? 'selected' : ''}" data-service="${escapeHTML(service.name)}" data-storage="${escapeHTML(storage.name)}" title="${escapeHTML(storage.user)}@${escapeHTML(storage.hostTemplate)}">
      <span class="tree-caret">${icon('chevron')}</span><span class="env-dot ${storage.prod ? 'prod' : ''}"></span>
      <span class="storage-name">${escapeHTML(storage.name)}</span>${storage.prod ? '<span class="prod-label">PROD</span>' : ''}
      ${selected && state.health?.key === key && [...state.health.byLabel.values()].some((item) => !item.ok) ? `<span class="health-bad" title="Часть выбранных шардов недоступна">${[...state.health.byLabel.values()].filter((item) => !item.ok).length} нет связи</span>` : ''}<span class="shard-count">${selected && shards.length ? `${state.selectedPositions.size}/${storage.count}` : storage.count}</span>
    </button>
    ${open && selected ? `<div class="shard-branch">${branch}</div>` : ''}
  </div>`
}

function renderContext() {
  const storage = selectedStorage()
  const context = document.querySelector('#context')
  context.innerHTML = storage ? `
    <span class="env-dot ${storage.prod ? 'prod' : ''}"></span><span>${escapeHTML(state.service)}</span><i>/</i><b>${escapeHTML(state.storage)}</b>
    ${storage.prod ? '<span class="context-prod">PROD</span>' : ''}` : '<span class="context-empty">Выберите подключение</span>'
  context.title = storage ? `${state.service}/${state.storage}` : 'Выберите подключение слева'
  document.querySelector('#timeout-chip').innerHTML = `${icon('clock')}<span>${escapeHTML(state.boot?.statementTimeout || '—')}</span>`
  renderWriteMode()
}

function renderWriteMode() {
  const button = document.querySelector('#write-mode')
  if (!button) return
  button.classList.toggle('enabled', state.writeMode)
  button.innerHTML = state.writeMode
    ? `${icon('unlock')}<span>Запись</span>`
    : `${icon('lock')}<span>Только чтение</span>`
  button.title = state.writeMode ? 'Записи разрешены в текущем storage. Нажмите, чтобы выключить.' : 'Нажмите, чтобы разрешить защищённые записи'
  const frame = document.querySelector('.window')
  frame?.classList.toggle('write-on', state.writeMode)
  frame?.classList.toggle('is-prod', Boolean(selectedStorage()?.prod))
  const status = document.querySelector('#status-mode')
  if (status) status.textContent = state.writeMode ? `Запись: ${state.storage || 'включена'}` : 'Только чтение'
}

async function toggleWriteMode() {
  if (state.writeMode) {
    state.writeMode = false
    if (activeTab()) activeTab().writeMode = false
    renderWriteMode()
    syncWriteLeases()
    return
  }
  const storage = selectedStorage()
  const tab = activeTab()
  if (!storage || !tab) return
  const { service, storage: name, configEpoch, activateTabSeq } = state
  const current = () => activeTab() === tab && state.activateTabSeq === activateTabSeq &&
    state.service === service && state.storage === name && state.configEpoch === configEpoch
  const ok = await showModal({
    title: storage?.prod ? 'Включить запись на PROD?' : 'Включить режим записи?',
    text: storage?.prod
      ? `Запросы записи для ${state.service}/${state.storage} будут доступны, но каждая операция всё равно потребует отдельного подтверждения.`
      : 'Terox будет применять к записям роль и защитные таймауты. Каждая операция потребует подтверждения.',
    confirmLabel: 'Включить запись', danger: Boolean(storage?.prod),
  })
  if (!ok || !current()) return
  // The core must agree first: without its lease every write is refused anyway.
  try { await EnableWrite(service, name) } catch (error) {
    await showModal({ title: 'Запись не включена', text: humanError(error), confirmLabel: 'Закрыть', danger: true })
    return
  }
  state.leases.add(service + '/' + name)
  if (!current()) {
    await syncWriteLeases()
    return
  }
  state.writeMode = tab.writeMode = true
  renderWriteMode()
}

// Keeps the core's write leases equal to the storages that still have a tab
// with write mode on. Granting happens only from a user action or the
// write_mode_default of a fresh tab; this mostly releases.
async function syncWriteLeases() {
  // Recompute after each bridge call. A tab may have closed while the
  // grant was pending. Only one reconciliation can touch leases at a time.
  if (state.syncingLeases) return
  state.syncingLeases = true
  const failed = new Set()
  try {
    for (;;) {
      const wanted = new Set(state.tabs.filter(tab => tab.writeMode && tab.storage).map(tab => tab.service + '/' + tab.storage))
      const revoke = [...state.leases].find(key => !wanted.has(key) && !failed.has(key))
      const key = revoke || [...wanted].find(key => !state.leases.has(key) && !failed.has(key))
      if (!key) return
      const [service, storage] = key.split('/')
      try {
        if (revoke) {
          await DisableWrite(service, storage)
          state.leases.delete(key)
        } else {
          await EnableWrite(service, storage)
          state.leases.add(key)
        }
      } catch (_) { failed.add(key) }
    }
  } finally { state.syncingLeases = false }
}

async function confirmWrite(plan, sql, impact = '', target = '') {
  const warning = plan.nonTransactional
    ? 'Оператор нельзя выполнить в транзакции: серверные statement_timeout и lock_timeout недоступны.'
    : `Terox обернёт запрос в транзакцию с statement_timeout=${state.boot.statementTimeout}.`
  const accepted = await showModal({
    title: plan.prod ? 'Подтверждение записи на PROD' : 'Подтверждение записи',
    text: `${target ? `Цель: ${target}\n` : ''}${warning}\nШардов: ${plan.targetCount}. ${plan.warnings?.join(' ') || ''}${impact ? `\n\n${impact}` : ''}\n\n${sql.slice(0, 500)}${sql.length > 500 ? '\n… (показаны первые 500 символов)' : ''}`,
    phrase: plan.confirmation,
    confirmLabel: 'Выполнить запись', danger: true,
  })
  return accepted ? plan.confirmation : ''
}

async function selectTarget(service, storage, toggle = false) {
  const key = `${service}/${storage}`
  if (toggle && state.service === service && state.storage === storage) {
    toggleSet(state.expandedStorages, key)
    renderSidebar()
    return
  }
  state.expandedStorages.add(key)
  state.expandedServices.add(service)
  stopWatch()
  if (!state.tabs.length) {
    const id = state.nextTabId++
    state.tabs.push({ id, title: nextTabTitle(), sql: '', service, storage, selector: '', positions: [], writeMode: false, response: null, error: '' })
    state.activeTabId = id
    restoreResultView(null)
  }
  const current = activeTab()
  // Like the CLI, a change of service/storage always drops back to read-only.
  const switched = Boolean(current?.storage) && (current.service !== service || current.storage !== storage)
  if (switched && (current.sql?.trim() || state.response || state.error)) {
    current.response = state.response; current.error = state.error
    current.resultView = { filter: state.resultFilter, invert: state.resultFilterInvert, panel: state.resultPanel }
    const id = state.nextTabId++
    state.tabs.push({ id, title: nextTabTitle(), sql: '', service, storage, selector: '', positions: [], writeMode: false, response: null, error: '' })
    state.activeTabId = id
    restoreResultView(null)
  }
  state.shardSearch = null
  state.shardAnchor = null
  state.service = service
  state.storage = storage
  state.selector = ''
  state.response = null
  state.error = ''
  if (activeTab()) { activeTab().quick = null; activeTab().plan = null; activeTab().resultSet = null }
  state.shards = []
  state.selectedPositions = new Set()
  invalidateCatalog()
  state.writeMode = switched ? false : Boolean(activeTab()?.writeMode)
  syncActiveTabContext()
  syncWriteLeases()
  state.health = null
  clearInterval(state.healthTimer)
  const targetTabId = state.activeTabId
  // A pending activateQueryTab may also be loading shards into this empty tab.
  state.activateTabSeq = (state.activateTabSeq || 0) + 1
  const targetTab = activeTab()
  targetTab.selectionReset = false
  const generation = targetTab.targetGeneration = (targetTab.targetGeneration || 0) + 1
  const epoch = state.configEpoch
  const stale = () => state.configEpoch !== epoch || generation !== targetTab.targetGeneration ||
    state.activeTabId !== targetTabId || state.service !== service || state.storage !== storage
  renderSidebar()
  renderTargetSummary()
  renderContent()
  try {
    const shards = await Shards(service, storage)
    if (stale()) return
    state.shards = shards
  } catch (error) {
    if (stale()) return
    state.error = humanError(error)
  }
  syncSelectorFromTree()
  syncActiveTabContext()
  loadShardSets()
  renderSidebar()
  renderTargetSummary()
  await warmCatalog()
}

function visibleShards() {
  const filter = state.shardSearch
  if (filter?.target !== `${state.service}/${state.storage}`) return state.shards
  return filterShards(state.shards, filter.query)
}

function toggleShard(position, checked, range = false, only = false) {
  stopWatch()
  const target = `${state.service}/${state.storage}`
  const anchor = state.shardAnchor?.target === target && state.shardAnchor.tab === state.activeTabId ? state.shardAnchor.position : undefined
  state.selectedPositions = updateShardSelection(state.selectedPositions, visibleShards(), position, checked, anchor, range, only)
  if (!range || anchor === undefined || only) state.shardAnchor = { target, position, tab: state.activeTabId }
  shardSelectionChanged()
}

function selectAllShards(mode) {
  stopWatch()
  state.shardAnchor = null
  state.selectedPositions = changeVisibleShards(state.selectedPositions, visibleShards(), mode)
  shardSelectionChanged()
}

// Enter in the sidebar shard field: a selector ("0..3,7", a label, "all") wins;
// anything else selects exactly the shards the text search has found.
function applyShardQuery(value) {
  const query = String(value || '').trim()
  if (!query || !state.shards.length) return
  const found = filterShards(state.shards, query)
  if (!found.length) return
  const next = new Set(found.map(shard => shard.position))
  stopWatch()
  state.shardAnchor = null
  state.selectedPositions = next
  state.shardSearch = null
  shardSelectionChanged()
}

// A shard-set change must not rebuild the editor or throw the last result away:
// the result keeps its own provenance line and is only marked as stale.
let catalogWarmTimer

function shardSelectionChanged() {
  const tab = activeTab()
  if (tab) {
    tab.targetGeneration = (tab.targetGeneration || 0) + 1
    tab.quick = null
    tab.plan = null
  }
  syncSelectorFromTree()
  syncActiveTabContext()
  if (tab?.selectionReset && state.selectedPositions.size) {
    tab.selectionReset = false
    renderResult()
  }
  if (activeTab()?.migration?.on) loadStages()
  invalidateCatalog()
  const scroll = document.querySelector('#services')?.scrollTop
  renderSidebar(); renderTargetSummary(); refreshTabLabels(); updateResultProvenance()
  if (scroll !== undefined) document.querySelector('#services').scrollTop = scroll
  scheduleWorkspaceSave()
  clearTimeout(catalogWarmTimer)
  catalogWarmTimer = setTimeout(() => { warmCatalog(); loadHealth() }, 350)
}

// Sets live in ~/.config/terox/shardsets.yaml and are shared with the CLI
// (\s @name). Sets an older build kept in localStorage move there once.
// Re-read after each bridge call: another tab may have changed other entries.
function updateLegacySet(key, set, conflict) {
  const latest = JSON.parse(localStorage.getItem('terox.shardsets') || '{}')
  if (!Array.isArray(latest[key])) return
  const matches = item => item.name === set.name && item.selector === set.selector
  latest[key] = conflict
    ? latest[key].map(item => matches(item) ? { ...item, conflict: true } : item)
    : latest[key].filter(item => !matches(item))
  if (!latest[key].length) delete latest[key]
  localStorage.setItem('terox.shardsets', JSON.stringify(latest))
}

async function resolveSetConflict(set) {
  const { service, storage } = state
  const key = `${service}/${storage}`
  if (!set || state.shardSets.key !== key) return
  const name = await askText({ title: 'Сохранить локальный набор', text: `${key} · ${set.name} · шарды ${displaySelector(set.selector)}\nПри переносе имя было занято. Укажите свободное имя.` })
  if (!name || state.service !== service || state.storage !== storage) return
  try {
    if (!await ImportShardSet(service, storage, name, set.selector)) throw Error('Имя уже занято')
    updateLegacySet(key, set, false)
  } catch (error) {
    await showModal({ title: 'Набор не перенесён', text: humanError(error), confirmLabel: 'Закрыть' })
  }
  await loadShardSets()
}

async function loadShardSets() {
  const { service, storage } = state
  const key = `${service}/${storage}`
  const seq = state.setsSeq = (state.setsSeq || 0) + 1
  const current = () => seq === state.setsSeq && state.service === service && state.storage === storage
  if (!storage) return
  try {
    const conflicts = []
    let legacy = {}
    try { legacy = JSON.parse(localStorage.getItem('terox.shardsets') || '{}') || {} } catch (_) {}
    if (Array.isArray(legacy[key])) {
      for (const set of legacy[key]) {
        if (!current()) return
        // Never resurrect a conflicting legacy selector after the shared set is deleted.
        if (set.conflict) { conflicts.push(set); continue }
        try {
          const imported = await ImportShardSet(service, storage, set.name, set.selector)
          if (!imported) conflicts.push(set)
          updateLegacySet(key, set, !imported)
        } catch (_) { /* Keep failed entries for the next load. */ }
      }
    }
    if (!current()) return
    const list = await ShardSets(service, storage)
    if (!current()) return
    state.shardSets = { key, conflicts, list: (list || []).map(set => /^\d+$/.test(set.selector)
      ? { ...set, selector: `${set.selector}..${set.selector}` } : set) }
  } catch (_) {
    if (!current()) return
    state.shardSets = { key, list: [] }
  }
  renderSidebar()
}

// Pings the targeted shards so an unreachable one shows before a query fails
// on it. Refreshes every minute while the same storage stays selected.
async function loadHealth() {
  const seq = state.healthSeq = (state.healthSeq || 0) + 1
  clearInterval(state.healthTimer)
  state.healthTimer = 0
  if (!state.storage || !state.selectedPositions.size) { state.health = null; renderSidebar(); return }
  const target = { service: state.service, storage: state.storage, selector: state.selector }
  let localTimer = 0
  const check = async () => {
    if (seq !== state.healthSeq || state.service !== target.service || state.storage !== target.storage || state.selector !== target.selector) {
      if (localTimer) clearInterval(localTimer)
      return
    }
    try {
      const list = await ShardHealth(target)
      if (seq !== state.healthSeq || state.service !== target.service || state.storage !== target.storage || state.selector !== target.selector) return
      state.health = { key: `${target.service}/${target.storage}`, selector: target.selector, byLabel: new Map((list || []).map((item) => [item.label, item])), at: Date.now() }
    } catch (_) { return }
    const scroll = document.querySelector('#services')?.scrollTop
    renderSidebar()
    if (scroll !== undefined) document.querySelector('#services').scrollTop = scroll
  }
  await check()
  if (seq !== state.healthSeq) return
  localTimer = setInterval(check, 60000)
  state.healthTimer = localTimer
}



function syncSelectorFromTree() {
  const available = new Set(state.shards.map(shard => shard.position))
  // A stale saved selection cannot safely be reduced to a subset or expanded to all.
  for (const position of state.selectedPositions) {
    if (!available.has(position)) { state.selectedPositions.clear(); break }
  }
  const positions = [...state.selectedPositions].sort((a, b) => a - b)
  state.selector = positions.length && positions.length === state.shards.length ? 'all' : compactPositions(positions)
  const input = document.querySelector('#selector')
  if (input) input.value = state.selector
}

function showShardPicker() {
  if (!state.shards.length) return
  const { activeTabId, shards, configEpoch } = state
  const generation = activeTab()?.targetGeneration
  let draft = new Set(state.selectedPositions)
  let anchor
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay'
  overlay.innerHTML = `<div class="modal shard-picker-modal">
    <div class="picker-head"><div><h3>Выбор шардов</h3><p>${escapeHTML(state.service)}/${escapeHTML(state.storage)}</p></div><button class="icon-button" data-close aria-label="Закрыть">${icon('close')}</button></div>
    <div class="picker-actions"><input data-shard-search aria-label="Фильтр шардов" placeholder="Метка, база или диапазон: 0..3,7" spellcheck="false"/><button data-draft-all>Выбрать все</button><button data-draft-none>Снять все</button></div>
    <div class="picker-grid" data-picker-grid></div>
    <div class="picker-footer"><span data-picker-count></span><button class="secondary" data-cancel>Отмена</button><button class="run" data-apply>Применить</button></div>
  </div>`
  document.body.appendChild(overlay)
  const grid = overlay.querySelector('[data-picker-grid]')
  const render = (filter = '') => {
    const visible = filterShards(shards, filter)
    const filtered = Boolean(filter.trim())
    overlay.querySelector('[data-draft-all]').textContent = filtered ? 'Выбрать найденные' : 'Выбрать все'
    overlay.querySelector('[data-draft-none]').textContent = filtered ? 'Снять с найденных' : 'Снять все'
    grid.innerHTML = visible.map((shard) => `<div class="shard-choice-row" title="${escapeHTML(shard.label)} · ${escapeHTML(shard.database)}"><label class="picker-shard ${draft.has(shard.position) ? 'checked' : ''}">
      <input type="checkbox" data-picker-position="${shard.position}" ${draft.has(shard.position) ? 'checked' : ''}/><span class="checkmark">✓</span>
      <span><b>${escapeHTML(shard.label)}</b><small>№ ${shard.position}${shard.label === shard.database ? '' : ` · ${escapeHTML(shard.database)}`}</small></span>
    </label><button class="shard-only" data-picker-only="${shard.position}" title="Выбрать только ${escapeHTML(shard.label)}">только</button></div>`).join('') || '<span class="shard-hint">Шарды не найдены</span>'
    overlay.querySelector('[data-picker-count]').textContent = `Выбрано ${draft.size} из ${state.shards.length}`
    grid.querySelectorAll('[data-picker-position]').forEach((input) => input.addEventListener('click', (event) => {
      const position = Number(input.dataset.pickerPosition)
      draft = updateShardSelection(draft, visible, position, input.checked, anchor, event.shiftKey)
      if (!event.shiftKey || anchor === undefined) anchor = position
      render(overlay.querySelector('[data-shard-search]').value)
    }))
    grid.querySelectorAll('[data-picker-only]').forEach((button) => button.addEventListener('click', () => {
      anchor = Number(button.dataset.pickerOnly); draft = new Set([anchor]); render(overlay.querySelector('[data-shard-search]').value)
    }))
  }
  const close = () => overlay.remove()
  overlay.querySelector('[data-close]').addEventListener('click', close)
  overlay.querySelector('[data-cancel]').addEventListener('click', close)
  const search = overlay.querySelector('[data-shard-search]')
  search.addEventListener('input', () => { anchor = undefined; grid.scrollTop = 0; render(search.value) })
  const change = mode => {
    draft = changeVisibleShards(draft, filterShards(shards, search.value), mode)
    anchor = undefined
    render(search.value)
  }
  overlay.querySelector('[data-draft-all]').addEventListener('click', () => change('all'))
  overlay.querySelector('[data-draft-none]').addEventListener('click', () => change('none'))
  overlay.querySelector('[data-apply]').addEventListener('click', () => {
    if (activeTabId !== state.activeTabId || shards !== state.shards || configEpoch !== state.configEpoch ||
        generation !== activeTab()?.targetGeneration) return close()
    stopWatch()
    state.shardSearch = null
    state.selectedPositions = draft
    state.shardAnchor = null
    close()
    shardSelectionChanged()
  })
  search.value = state.shardSearch?.target === `${state.service}/${state.storage}` ? state.shardSearch.query : ''
  render(search.value)
  requestAnimationFrame(() => search.focus())
}

function compactPositions(positions) {
  if (!positions.length) return ''
  if (positions.length === 1) return [positions[0], positions[0]].join('..')
  const parts = []
  let start = positions[0], end = positions[0]
  const flush = () => parts.push(start === end ? String(start) : `${start}..${end}`)
  for (const position of positions.slice(1)) {
    if (position === end + 1) end = position
    else { flush(); start = end = position }
  }
  flush()
  return parts.join(',')
}

function renderTargetSummary() {
  const node = document.querySelector('#target-count')
  if (!node) return
  const storage = selectedStorage()
  node.textContent = storage ? `${state.selectedPositions.size}/${storage.count} ${plural(storage.count, 'шард', 'шарда', 'шардов')}` : ''
  node.classList.toggle('empty', Boolean(storage) && !state.selectedPositions.size)
  document.querySelector('#shard-picker').disabled = !storage
  document.querySelector('#shard-picker').title = storage ? `${state.service}/${state.storage} · ${state.selectedPositions.size ? displaySelector(state.selector) : 'шарды не выбраны'} — выбрать шарды` : 'Выберите подключение слева'
  document.querySelector('#write-mode').disabled = !storage
  const statusTarget = document.querySelector('#status-target')
  if (statusTarget) statusTarget.textContent = storage ? `${state.service}/${state.storage} · ${state.selectedPositions.size} из ${storage.count}` : 'Цель не выбрана'
  const statusTimeout = document.querySelector('#status-timeout')
  if (statusTimeout) statusTimeout.textContent = `statement ${state.boot?.statementTimeout || '—'}`
  renderRunning()
}

export { applyShardQuery, catalogWarmTimer, compactPositions, confirmWrite, loadHealth, loadShardSets, parseSelector, renderContext, renderSidebar, renderTargetSummary, renderWriteMode, selectAllShards, selectTarget, shardSelectionChanged, showShardPicker, storageTree, syncSelectorFromTree, syncWriteLeases, toggleShard, toggleWriteMode }
