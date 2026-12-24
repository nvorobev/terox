// Terox Desktop — shell. Generated from the former single main.js; see README.
import { connectionHeight } from './shard-selection.js'
import { handleDialogKeyboard } from './dialog-keyboard'
import { encodeWorkspace, decodeWorkspace } from './workspace'
import { AddCluster, Bootstrap, PreviewCluster, ReloadConfig, Shards, Settings, UpdateSettings } from '../wailsjs/go/main/App'
import { compactPositions, loadShardSets, renderContext, renderSidebar, renderTargetSummary, showShardPicker, toggleWriteMode } from './connections.js'
import { activateQueryTab, addQueryTab, bindQueryView, cancelQuery, closeQueryTab, ensureQueryTabs, formatEditor, queryView, renderRunning, restoreClosedTab, runAll, runCurrent, stopWatch } from './editor.js'
import { activateGUIAction, bindCommandsView, bindLibraryView, bindMaintenanceView, bindToolView, captureFormDrafts, commandsView, guiActions, libraryView, maintenanceView, showSaveQueryDialog, toolView } from './pages.js'
import { explainCurrent } from './plan.js'
import { app, editors, state } from './state.js'
import { loadDatabaseTree, renderDatabaseTree, showTablePicker, warmCatalog } from './structure.js'
import { applyTheme, errorMessage, escapeHTML, icon, settingInput, showModal, toggleTheme } from './ui.js'

function shell() {
  const pages = [
    ['query', 'SQL-редактор'], ['tools', 'Инструменты: объекты, данные, диагностика, планы'],
    ['library', 'История и сохранённые запросы'], ['maintenance', 'Операции: COPY, сессии, индексы'],
  ]
  app.innerHTML = `
    <div class="window">
      <header class="titlebar">
        <div class="brand">terox</div>
        <button class="target-chip" id="shard-picker"><span class="context" id="context"></span><span class="target-count" id="target-count"></span>${icon('down')}</button>
        <button class="mode-chip" id="write-mode"></button>
        <button class="global-stop hidden" id="global-stop">${icon('stop')}<span>Остановить</span></button>
        <span class="spacer"></span>
        <button class="palette-trigger" id="open-palette" title="Найти действие, инструмент или настройку">${icon('search')}<span>Найти действие</span><kbd>⌘K</kbd></button>
        <span class="spacer"></span>
        <button class="timeout-chip" id="timeout-chip" title="Настроить таймауты"></button>
        <div class="title-actions">
          <button class="icon-button" id="inspector-toggle" aria-controls="connections-panel">${icon('sidebar')}</button>
          <button class="icon-button" id="theme-toggle" title="Переключить светлую/тёмную тему">${icon('theme')}</button>
          <button class="icon-button" id="settings" title="Настройки выполнения Terox">${icon('settings')}</button>
          <button class="icon-button" id="reload" title="Перечитать config.yaml">${icon('reload')}</button>
        </div>
      </header>
      <div class="workspace">
        <nav class="activitybar" aria-label="Разделы Terox">
          ${pages.map(([page, tip]) => `<button data-page="${page}" class="${page === 'query' ? 'active' : ''}" data-tip="${tip}" aria-label="${tip}">${icon(page)}</button>`).join('')}
          <span class="activity-spacer"></span>
          <button data-page="commands" data-tip="Действия и консоль Terox" aria-label="Действия и консоль Terox">${icon('commands')}</button>
        </nav>
        <aside class="sidebar" id="connections-panel">
          <section class="pane pane-connections">
            <div class="pane-head"><span>Подключения</span><span class="count" id="service-count">0</span><span class="spacer"></span><button class="icon-button" id="add-cluster" title="Добавить кластер">${icon('plus')}</button></div>
            <nav id="services"></nav>
          </section>
          <div class="connections-splitter" role="separator" aria-label="Высота панели подключений" aria-orientation="horizontal" tabindex="0" title="Потяните, чтобы изменить высоту. Двойной щелчок — сбросить"></div>
          <section class="pane pane-structure">
            <div class="pane-head"><span>Структура</span><span class="spacer"></span><button class="icon-button" id="refresh-tree" title="Обновить дерево">${icon('reload')}</button></div>
            <label class="explorer-search-wrap">${icon('search')}<input class="explorer-search" id="explorer-search" placeholder="Найти таблицу или колонку…" spellcheck="false"/></label>
            <div class="database-tree" id="database-tree"><div class="tree-loading">Выберите storage</div></div>
          </section>
        </aside>
        <div class="vertical-splitter" data-panel-split="left"></div>
        <main class="main">
          <div id="notices"></div>
          <section id="content" class="content"></section>
        </main>
      </div>
      <footer class="statusbar"><span class="status-ready"></span><span id="status-target">Цель не выбрана</span><span id="status-mode">Только чтение</span><span id="status-timeout">statement —</span><span class="spacer"></span><span class="status-hint">⌘↵ выполнить</span><span class="status-hint">⌘K действия</span></footer>
    </div>`

  document.querySelector('#reload').addEventListener('click', reload)
  document.querySelector('#add-cluster').addEventListener('click', showAddCluster)
  document.querySelector('#theme-toggle').addEventListener('click', toggleTheme)
  document.querySelector('#inspector-toggle').addEventListener('click', toggleInspector)
  document.querySelector('#settings').addEventListener('click', showSettings)
  document.querySelector('#write-mode').addEventListener('click', toggleWriteMode)
  document.querySelector('#global-stop').addEventListener('click', () => cancelQuery())
  document.querySelector('#shard-picker').addEventListener('click', showShardPicker)
  document.querySelector('#open-palette').addEventListener('click', showPalette)
  document.querySelector('#timeout-chip').addEventListener('click', showSettings)
  document.querySelector('#refresh-tree').addEventListener('click', () => loadDatabaseTree(true))
  document.querySelector('#explorer-search').addEventListener('input', renderDatabaseTree)
  bindPanelSplitters()
  applyInspectorVisibility()
  document.querySelectorAll('[data-page]').forEach((button) => button.addEventListener('click', () => {
    stopWatch()
    state.page = button.dataset.page
    document.querySelectorAll('[data-page]').forEach((item) => item.classList.toggle('active', item === button))
    renderContent()
  }))
}

function applyInspectorVisibility() {
  const hidden = localStorage.getItem('terox.sidebar') === 'hidden'
  document.querySelector('.workspace')?.classList.toggle('sidebar-hidden', hidden)
  const button = document.querySelector('#inspector-toggle')
  button.title = (hidden ? 'Показать' : 'Скрыть') + ' панель подключений слева · ⌘B'
  button.setAttribute('aria-label', button.title)
  button.setAttribute('aria-expanded', String(!hidden))
}

function toggleInspector() {
  localStorage.setItem('terox.sidebar', localStorage.getItem('terox.sidebar') === 'hidden' ? 'visible' : 'hidden')
  applyInspectorVisibility()
}

function bindPanelSplitters() {
  const workspace = document.querySelector('.workspace')
  const pane = document.querySelector('.pane-connections')
  const handle = document.querySelector('.connections-splitter')
  const side = pane.parentElement
  const key = 'terox.panel.connections'
  const dimensions = new window.ResizeObserver(() => {
    if (!side.clientHeight) return
    const percent = Math.round(100 * pane.offsetHeight / side.clientHeight)
    handle.setAttribute('aria-valuenow', String(percent))
  })
  dimensions.observe(side)
  dimensions.observe(pane)
  const resize = (desired) => {
    const height = connectionHeight(side.clientHeight, desired)
    const percent = 100 * height / side.clientHeight
    side.style.setProperty('--connections-height', 'max(180px, ' + percent + '%)')
    localStorage.setItem(key, String(percent))
  }
  const percent = Number(localStorage.getItem(key))
  if (percent > 0 && percent < 100) side.style.setProperty('--connections-height', 'max(180px, ' + percent + '%)')
  const reset = () => {
    localStorage.removeItem(key)
    side.style.removeProperty('--connections-height')
  }
  handle.addEventListener('dblclick', reset)
  handle.addEventListener('keydown', event => {
    if (event.key === 'Enter') reset()
    else if (['ArrowDown', 'ArrowUp'].includes(event.key)) resize(pane.offsetHeight + (event.key === 'ArrowDown' ? 32 : -32))
    else return
    event.preventDefault()
  })
  handle.addEventListener('pointerdown', event => {
    if (event.button !== 0) return
    // Otherwise WebKit selects text across panels during a drag.
    event.preventDefault()
    handle.focus({ preventScroll: true })
    handle.setPointerCapture(event.pointerId)
    const start = pane.offsetHeight
    const move = e => resize(start + e.clientY - event.clientY)
    handle.addEventListener('pointermove', move)
    handle.addEventListener('lostpointercapture', () => handle.removeEventListener('pointermove', move), { once: true })
  })
  const saved = Number(localStorage.getItem('terox.panel.left'))
  if (saved >= 220 && saved <= 520) workspace.style.setProperty('--sidebar-width', `${saved}px`)
  document.querySelectorAll('[data-panel-split]').forEach((splitter) => splitter.addEventListener('pointerdown', (event) => {
    if (event.button !== 0) return
    event.preventDefault()
    splitter.setPointerCapture(event.pointerId)
    const move = (moveEvent) => {
      const rect = workspace.getBoundingClientRect()
      const railWidth = document.querySelector('.activitybar').getBoundingClientRect().width
      const width = Math.max(220, Math.min(520, rect.width - railWidth - 480, moveEvent.clientX - rect.left - railWidth))
      workspace.style.setProperty('--sidebar-width', `${width}px`)
      localStorage.setItem('terox.panel.left', String(Math.round(width)))
    }
    const stop = () => { splitter.removeEventListener('pointermove', move); splitter.removeEventListener('pointerup', stop); splitter.removeEventListener('pointercancel', stop) }
    splitter.addEventListener('pointermove', move); splitter.addEventListener('pointerup', stop); splitter.addEventListener('pointercancel', stop)
  }))
}

function clusterFormValue(overlay) {
  return {
    service: overlay.querySelector('#cluster-service').value.trim(), storage: overlay.querySelector('#cluster-storage').value.trim(),
    firstHost: overlay.querySelector('#cluster-first').value.trim(), lastHost: overlay.querySelector('#cluster-last').value.trim(),
    port: Number(overlay.querySelector('#cluster-port').value), database: overlay.querySelector('#cluster-db').value.trim(),
    user: overlay.querySelector('#cluster-user').value.trim(), password: overlay.querySelector('#cluster-password').value,
    passwordEnv: overlay.querySelector('#cluster-password-env').value.trim(), passFile: overlay.querySelector('#cluster-passfile').value.trim(),
    prod: overlay.querySelector('#cluster-prod').checked, sslMode: overlay.querySelector('#cluster-ssl').value,
    migrationRole: overlay.querySelector('#cluster-role').value.trim(), confirmation: '',
  }
}

async function showAddCluster() {
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay'
  overlay.innerHTML = `<form class="modal settings-modal cluster-modal"><div class="settings-head"><div><span class="eyebrow">TEROX \add</span><h3>Новое подключение</h3><p>По первому и последнему host Terox выведет шаблон и число шардов.</p></div><button type="button" class="icon-button" data-close aria-label="Закрыть">${icon('close')}</button></div>
    <div class="settings-grid"><section><h4>Кластер</h4>
      ${settingInput('cluster-service','Service','','Например shop')}${settingInput('cluster-storage','Storage','','Например sharded')}
      ${settingInput('cluster-first','Первый host','','db-shop-node001.example.org')}${settingInput('cluster-last','Последний host','','Для одной БД оставьте пустым')}
      ${settingInput('cluster-port','Port',5432,'','number',1)}${settingInput('cluster-db','Database','master','Можно использовать {p}/{p1}')}
    </section><section><h4>Доступ и безопасность</h4>
      ${settingInput('cluster-user','User','','')}${settingInput('cluster-password','Password','','Лучше password_env или passfile','password')}
      ${settingInput('cluster-password-env','Password env','','Имя переменной окружения')}${settingInput('cluster-passfile','Passfile','','Путь к .pgpass')}
      ${settingInput('cluster-role','Migration role','','Необязательная роль записи')}
      <label class="setting-field"><span>sslmode</span><select id="cluster-ssl"><option>verify-full</option><option>verify-ca</option><option>require</option><option>disable</option></select></label>
      <label class="setting-check"><input id="cluster-prod" type="checkbox"/><span><b>Production</b><small>Включить PROD-барьеры</small></span></label>
    </section></div>
    <div class="cluster-preview" data-preview>Заполните поля и нажмите «Проверить».</div><div class="settings-error hidden" data-error></div>
    <div class="modal-actions"><button type="button" class="secondary" data-cancel>Отмена</button><button type="button" class="secondary" data-preview-button>Проверить</button><button type="submit" class="run">Добавить в config.yaml</button></div></form>`
  document.body.appendChild(overlay)
  const close = () => overlay.remove()
  overlay.querySelector('[data-close]').addEventListener('click', close); overlay.querySelector('[data-cancel]').addEventListener('click', close)
  const stillCurrent = req => {
    if (!overlay.isConnected) return false
    if (JSON.stringify(req) !== JSON.stringify(clusterFormValue(overlay))) throw Error('Настройки подключения изменились. Повторите проверку.')
    return true
  }
  const preview = async (req = clusterFormValue(overlay)) => {
    const result = await PreviewCluster(req)
    if (!stillCurrent(req)) return null
    overlay.querySelector('[data-preview]').textContent = `${result.hostTemplate} · ${result.count} shard(s) · ${result.first} … ${result.last}`
    return result
  }
  overlay.querySelector('[data-preview-button]').addEventListener('click', async () => { try { await preview() } catch (error) { const n=overlay.querySelector('[data-error]'); n.textContent=errorMessage(error); n.classList.remove('hidden') } })
  overlay.querySelector('form').addEventListener('submit', async (event) => {
    event.preventDefault()
    try {
      const req = clusterFormValue(overlay)
      const p = await preview(req)
      if (!p) return
      if (!await showModal({ title: 'Добавить подключение?', text: `${p.hostTemplate}\n${p.count} shard(s)\nБудет создана резервная копия config.yaml.`, phrase: 'add', confirmLabel: 'Добавить', danger: false })) return
      if (!stillCurrent(req)) return
      req.confirmation = 'add'
      const result = await AddCluster(req); close(); state.boot = await Bootstrap(); renderSidebar(); renderNotices(); renderTargetSummary(); renderContent()
      await showModal({ title: 'Подключение добавлено', text: `Резервная копия: ${result.backupPath}`, confirmLabel: 'Готово' })
    } catch (error) { const n=overlay.querySelector('[data-error]'); n.textContent=errorMessage(error); n.classList.remove('hidden') }
  })
}

async function showSettings() {
  let settings
  try { settings = await Settings() } catch (error) {
    await showModal({ title: 'Не удалось открыть настройки', text: errorMessage(error), confirmLabel: 'Закрыть', danger: true })
    return
  }
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay'
  const warnings = (state.boot?.findings ?? []).filter(item => item.severity === 'warning')
  const warningText = item => {
    switch (item.code) {
      case 'config-perms': return 'Файл конфигурации доступен другим пользователям. Если в нём есть пароли, ограничьте права до 0600.'
      case 'password-placeholder': return `${item.path}: пароль не задан или используется значение из примера.`
      default: return item.message
    }
  }
  overlay.innerHTML = `<form class="modal settings-modal">
    <div class="settings-head"><div><span class="eyebrow">TEROX CORE</span><h3>Настройки выполнения</h3><p>Применяются ко всем новым запросам GUI. Серверные таймауты PostgreSQL: 300ms, 5s, 2min. Клиентские: 5s, 30m.</p></div><button type="button" class="icon-button" data-close aria-label="Закрыть">${icon('close')}</button></div>
    <div class="settings-grid">
      <section><h4>Таймауты</h4>
        ${settingInput('statement-timeout', 'statement_timeout', settings.statementTimeout, 'Серверный лимит SQL внутри защитной обёртки')}
        ${settingInput('lock-timeout', 'lock_timeout', settings.lockTimeout, 'Сколько ждать блокировку; пусто — не задавать')}
        ${settingInput('query-timeout', 'query_timeout', settings.queryTimeout, 'Клиентский дедлайн чтения на каждом шарде')}
        ${settingInput('migration-timeout', 'migration_timeout', settings.migrationTimeout, 'Клиентский дедлайн миграции; 0s — без лимита')}
      </section>
      <section><h4>Выполнение по шардам</h4>
        ${settingInput('max-rows', 'max_rows', settings.maxRows, '0 — без ограничения', 'number', 0)}
        ${settingInput('fanout-concurrency', 'fanout_concurrency', settings.fanoutConcurrency, '0 — все выбранные шарды', 'number', 0)}
        <label class="setting-field"><span>fanout_mode<small>Параллельно или строго по одному шарду</small></span><select id="fanout-mode"><option value="parallel" ${settings.fanoutMode === 'parallel' ? 'selected' : ''}>parallel</option><option value="sequential" ${settings.fanoutMode === 'sequential' ? 'selected' : ''}>sequential</option></select></label>
        <label class="setting-field"><span>write_error_mode<small>Остановить веер после первой ошибки или продолжить</small></span><select id="write-error-mode"><option value="stop" ${settings.writeErrorMode === 'stop' ? 'selected' : ''}>stop</option><option value="continue" ${settings.writeErrorMode === 'continue' ? 'selected' : ''}>continue</option></select></label>
        <label class="setting-check"><input type="checkbox" id="write-mode-default" ${settings.writeModeDefault ? 'checked' : ''}/><span><b>write_mode_default</b><small>Начинать новую сессию с разрешёнными записями</small></span></label>
        <label class="setting-check"><input type="checkbox" id="auto-keymap" ${settings.autoKeymap ? 'checked' : ''}/><span><b>layout / auto_keymap</b><small>ЙЦУКЕН→QWERTY вне строк и комментариев</small></span></label>
        <label class="setting-check"><input type="checkbox" id="suggest-enabled" ${settings.suggest ? 'checked' : ''}/><span><b>suggest</b><small>Автодополнение во время набора</small></span></label>
        <label class="setting-check"><input type="checkbox" id="timing-enabled" ${settings.timing ? 'checked' : ''}/><span><b>timing</b><small>Показывать длительность выполнения</small></span></label>
        <label class="setting-check"><input type="checkbox" id="impact-enabled" ${settings.impact ? 'checked' : ''}/><span><b>impact</b><small>Оценивать UPDATE/DELETE перед записью</small></span></label>
        <label class="setting-check"><input type="checkbox" id="expanded-enabled" ${settings.expanded ? 'checked' : ''}/><span><b>expanded</b><small>Вертикальный вывод широких результатов</small></span></label>
      </section>
    </div>
    <div class="settings-path"><span>Конфигурация</span><b>${escapeHTML(settings.configPath)}</b></div>
    ${warnings.length ? `<details class="settings-warnings"><summary>Предупреждения (${warnings.length})</summary><ul>${warnings.map(item => `<li>${escapeHTML(warningText(item))}</li>`).join('')}</ul></details>` : ''}
    <div class="settings-error hidden" data-settings-error></div>
    <div class="modal-actions"><button type="button" class="secondary" data-cancel>Отмена</button><button type="button" class="secondary" data-apply-session>Применить в сессии</button><button type="submit" class="run">Сохранить в config.yaml</button></div>
  </form>`
  document.body.appendChild(overlay)
  const close = () => overlay.remove()
  overlay.querySelector('[data-close]').addEventListener('click', close)
  overlay.querySelector('[data-cancel]').addEventListener('click', close)
  const readLimit = (id, name) => {
    const value = overlay.querySelector(id).value.trim()
    const n = Number(value)
    if (!value || !Number.isSafeInteger(n) || n < 0) throw Error(name + ': укажите целое число от 0')
    return n
  }
  const submit = async (persist) => {
    const errorNode = overlay.querySelector('[data-settings-error]')
    errorNode.classList.add('hidden')
    try {
      const response = await UpdateSettings({
        statementTimeout: overlay.querySelector('#statement-timeout').value.trim(),
        lockTimeout: overlay.querySelector('#lock-timeout').value.trim(),
        queryTimeout: overlay.querySelector('#query-timeout').value.trim(),
        migrationTimeout: overlay.querySelector('#migration-timeout').value.trim(),
        maxRows: readLimit('#max-rows', 'max_rows'),
        fanoutMode: overlay.querySelector('#fanout-mode').value,
        fanoutConcurrency: readLimit('#fanout-concurrency', 'fanout_concurrency'),
        writeErrorMode: overlay.querySelector('#write-error-mode').value,
        writeModeDefault: overlay.querySelector('#write-mode-default').checked,
        autoKeymap: overlay.querySelector('#auto-keymap').checked,
        suggest: overlay.querySelector('#suggest-enabled').checked,
        timing: overlay.querySelector('#timing-enabled').checked,
        impact: overlay.querySelector('#impact-enabled').checked,
        expanded: overlay.querySelector('#expanded-enabled').checked,
        configPath: settings.configPath,
        persist,
      })
      state.boot.statementTimeout = response.settings.statementTimeout
      state.boot.queryTimeout = response.settings.queryTimeout
      state.boot.maxRows = response.settings.maxRows
      state.boot.fanoutConcurrency = response.settings.fanoutConcurrency
      state.boot.writeModeDefault = response.settings.writeModeDefault
      state.boot.autoKeymap = response.settings.autoKeymap
      state.boot.suggest = response.settings.suggest
      state.boot.timing = response.settings.timing
      state.boot.impact = response.settings.impact
      state.boot.expanded = response.settings.expanded
      const boot = state.boot
      // The write has already succeeded. A failed refresh must not prompt a second save.
      try {
        const updated = await Bootstrap()
        if (state.boot === boot) { boot.findings = updated.findings; renderNotices() }
      } catch (_) { /* Reload will pick up new diagnostics. */ }
      renderContext()
      renderTargetSummary()
      close()
      await showModal({
        title: persist ? 'Настройки сохранены' : 'Настройки применены',
        text: persist ? `Обновлён ${settings.configPath}\nРезервная копия: ${response.backupPath}` : 'Значения действуют до перезапуска или Reload config.',
        confirmLabel: 'Готово',
      })
    } catch (error) {
      errorNode.textContent = errorMessage(error)
      errorNode.classList.remove('hidden')
    }
  }
  overlay.querySelector('[data-apply-session]').addEventListener('click', () => submit(false))
  overlay.querySelector('form').addEventListener('submit', (event) => { event.preventDefault(); submit(true) })
}

function renderNotices() {
  const errors = (state.boot?.findings ?? []).filter(item => item.severity === 'error' || item.severity === 'fatal')
  document.querySelector('#notices').innerHTML = errors.length ? `<div class="notice danger" role="alert">
    <span class="notice-icon">!</span>
    <div><strong>Конфигурация требует внимания</strong>
    <span>${errors.map(item => escapeHTML(item.message)).join(' · ')}</span></div>
  </div>` : ''
}

function renderContent() {
  captureFormDrafts()
  if (editors.sql) {
    if (editors.sqlTab) editors.sqlTab.editorSession = captureEditorSession(editors.sql)
    editors.sql.destroy(); editors.sql = null; editors.sqlTab = null
  }
  const content = document.querySelector('#content')
  content.innerHTML = state.page === 'query' ? queryView() : state.page === 'library' ? libraryView() : state.page === 'commands' ? commandsView() : state.page === 'maintenance' ? maintenanceView() : toolView(state.page)
  if (state.page === 'query') bindQueryView()
  else if (state.page === 'library') bindLibraryView()
  else if (state.page === 'commands') bindCommandsView()
  else if (state.page === 'maintenance') bindMaintenanceView()
  else bindToolView()
  bindVerticalSplitter()
  renderRunning()
  // Opening, closing or restoring a tab must survive an immediate quit too.
  scheduleWorkspaceSave({ immediate: state.page === 'query' })
}

let workspaceSaveTimer

function scheduleWorkspaceSave({ immediate = false } = {}) {
  clearTimeout(workspaceSaveTimer)
  if (immediate) persistWorkspace()
  else workspaceSaveTimer = setTimeout(persistWorkspace, 300)
}

function persistWorkspace() {
  // Nothing is saved until startup has restored the previous tabs, so a
  // failed or half-finished start never wipes them. After that an empty list
  // is saved too: closing every tab survives a restart.
  if (!state.boot || !state.workspaceReady) return
  if (editors.sql && editors.sqlTab) editors.sqlTab.editorSession = captureEditorSession(editors.sql)
  try { localStorage.setItem('terox.workspace', encodeWorkspace(state.tabs, state.activeTabId)) } catch (_) {}
}

function captureEditorSession(editor) {
  return { state: editor.state, top: editor.scrollDOM.scrollTop, left: editor.scrollDOM.scrollLeft }
}

function restoreEditorScroll(editor, session) {
  if (!session) return
  requestAnimationFrame(() => {
    if (!editor.dom.isConnected) return
    editor.scrollDOM.scrollTop = session.top
    editor.scrollDOM.scrollLeft = session.left
  })
}

function bindVerticalSplitter() {
  const splitter = document.querySelector('[data-splitter]')
  const layout = splitter?.parentElement
  if (!splitter || !layout) return
  const saved = Number(localStorage.getItem(`terox.split.${state.page}`))
  if (saved >= 30 && saved <= 75) layout.style.setProperty('--editor-split', `${saved}%`)
  splitter.addEventListener('pointerdown', (event) => {
    if (event.button !== 0) return
    event.preventDefault()
    splitter.setPointerCapture(event.pointerId)
    const move = (moveEvent) => {
      const rect = layout.getBoundingClientRect()
      const percent = Math.max(30, Math.min(75, (moveEvent.clientY - rect.top) / rect.height * 100))
      layout.style.setProperty('--editor-split', `${percent}%`)
      localStorage.setItem(`terox.split.${state.page}`, percent.toFixed(1))
    }
    const stop = () => { splitter.removeEventListener('pointermove', move); splitter.removeEventListener('pointerup', stop); splitter.removeEventListener('pointercancel', stop) }
    splitter.addEventListener('pointermove', move); splitter.addEventListener('pointerup', stop); splitter.addEventListener('pointercancel', stop)
  })
}

function globalShortcuts(event) {
  // The editor's own keymap (⌘↵, ⌘B, F5 …) already handled it.
  if (event.defaultPrevented) return
  const mod = event.metaKey || event.ctrlKey
  const key = event.key.toLowerCase()
  if (mod && key === 's' && state.page === 'query' && !document.querySelector('.modal-overlay')) {
    event.preventDefault(); showSaveQueryDialog(); return
  }
  if (mod && event.shiftKey && key === 't' && !document.querySelector('.modal-overlay')) {
    event.preventDefault(); restoreClosedTab(); return
  }
  if (mod && !event.shiftKey && !event.altKey && !document.querySelector('.modal-overlay')) {
    if (key === 't') { event.preventDefault(); document.querySelector('[data-page="query"]')?.click(); addQueryTab(); return }
    if (key === 'w' && state.page === 'query') { event.preventDefault(); if (state.tabs.length) closeQueryTab(state.activeTabId); return }
    if (/^[1-9]$/.test(key) && state.page === 'query' && state.tabs[Number(key) - 1]) { event.preventDefault(); activateQueryTab(state.tabs[Number(key) - 1].id); return }
  }
  if (mod && key === 'b' && !document.querySelector('.modal-overlay')) {
    event.preventDefault(); toggleInspector(); return
  }
  if (mod && key === 'o' && !document.querySelector('.modal-overlay')) {
    event.preventDefault(); showTablePicker(); return
  }
  if (mod && key === 'k') {
    event.preventDefault(); showPalette()
    return
  }
  if (event.key !== 'F5' || state.page !== 'query') return
  if (document.querySelector('.modal-overlay')) return
  event.preventDefault()
  runCurrent()
}

function showPalette() {
  if (document.querySelector('.modal-overlay')) return
  const entries = [
    { id: 'ui:tables', label: 'Перейти к таблице', detail: '⌘O — данные, структура или имя в редактор', group: 'Навигация', aliases: ['table', 'goto', 'таблица'] },
    { id: 'ui:runall', label: 'Выполнить все запросы вкладки', detail: '⇧⌘↵ — каждый запрос со своим результатом', group: 'Редактор', aliases: ['run all'] },
    { id: 'ui:explain', label: 'План запроса под курсором', detail: '⌘E — дерево плана и что улучшить, без выполнения', group: 'Редактор', aliases: ['explain', 'plan', 'план'] },
    { id: 'ui:format', label: 'Отформатировать SQL', detail: '⌥⇧F — выделение или весь текст вкладки', group: 'Редактор', aliases: ['format', 'формат'] },
    { id: 'ui:newtab', label: 'Новая SQL-вкладка', detail: 'Открыть пустой редактор для текущего подключения', group: 'Редактор', aliases: ['new', 'tab'] },
    { id: 'ui:shards', label: 'Выбрать шарды', detail: 'Список шардов с поиском по имени и базе', group: 'Подключения', aliases: ['shard', 'shards'] },
    { id: 'ui:write', label: state.writeMode ? 'Выключить режим записи' : 'Включить режим записи', detail: 'Защищённые записи для текущего storage', group: 'Подключения', aliases: ['write'] },
    { id: 'page:query', label: 'Перейти в SQL-редактор', detail: 'Вкладки запросов и результат', group: 'Разделы', aliases: ['sql', 'query'] },
    { id: 'page:tools', label: 'Перейти в инструменты', detail: 'Объекты, данные, диагностика и планы', group: 'Разделы', aliases: ['tools'] },
    { id: 'page:maintenance', label: 'Перейти в операции', detail: 'COPY, сессии, индексы, EXPLAIN ANALYZE', group: 'Разделы', aliases: ['maintenance'] },
    { id: 'page:commands', label: 'Открыть консоль Terox', detail: 'Команды CLI для опытных пользователей', group: 'Разделы', aliases: ['console', 'cli', 'консоль'] },
    ...guiActions(),
    { id: 'ui:sidebar', label: 'Показать или скрыть боковую панель', detail: '⌘B', group: 'Вид', aliases: ['sidebar', 'панель'] },
    { id: 'ui:theme', label: state.theme === 'dark' ? 'Светлая тема' : 'Тёмная тема', detail: 'Переключить оформление', group: 'Вид', aliases: ['theme', 'тема', 'dark', 'light'] },
    { id: 'ui:reload', label: 'Перечитать config.yaml', detail: 'Обновить список подключений и настройки', group: 'Настройки', aliases: ['reload', 'config'] },
  ]
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay palette-overlay'
  overlay.innerHTML = `<div class="palette" role="dialog" aria-modal="true" aria-label="Найти действие">
    <div class="palette-input">${icon('search')}<input id="palette-input" placeholder="Действие, инструмент или настройка…" autocomplete="off" spellcheck="false"/><button class="palette-esc" data-close tabindex="-1">esc</button></div>
    <div class="palette-list" role="listbox"></div>
  </div>`
  document.body.appendChild(overlay)
  const input = overlay.querySelector('input')
  const list = overlay.querySelector('.palette-list')
  let visible = entries, active = 0
  const close = () => overlay.remove()
  const run = (entry) => {
    if (!entry) return
    close()
    if (entry.id.startsWith('page:')) document.querySelector(`[data-page="${entry.id.slice(5)}"]`)?.click()
    else if (entry.id === 'ui:newtab') { document.querySelector('[data-page="query"]')?.click(); addQueryTab() }
    else if (entry.id === 'ui:runall') runAll()
    else if (entry.id === 'ui:tables') showTablePicker()
    else if (entry.id === 'ui:explain') explainCurrent()
    else if (entry.id === 'ui:format') formatEditor()
    else if (entry.id === 'ui:shards') showShardPicker()
    else if (entry.id === 'ui:write') toggleWriteMode()
    else if (entry.id === 'ui:sidebar') toggleInspector()
    else if (entry.id === 'ui:theme') toggleTheme()
    else if (entry.id === 'ui:reload') reload()
    else activateGUIAction(entry.id)
  }
  const paint = () => {
    list.querySelectorAll('[data-palette-index]').forEach((row) => {
      const on = Number(row.dataset.paletteIndex) === active
      row.classList.toggle('active', on)
      if (on) row.scrollIntoView({ block: 'nearest' })
    })
  }
  const render = () => {
    const needle = input.value.trim().toLowerCase().replace(/^\\/, '')
    visible = entries.filter((entry) => !needle || `${entry.label} ${entry.detail} ${entry.group} ${entry.aliases.join(' ')}`.toLowerCase().includes(needle))
    active = 0
    list.innerHTML = visible.length ? visible.map((entry, index) => `<button class="palette-row" role="option" tabindex="-1" data-palette-index="${index}"><span class="palette-copy"><strong>${escapeHTML(entry.label)}</strong><small>${escapeHTML(entry.detail)}</small></span><span class="palette-group">${escapeHTML(entry.group)}</span></button>`).join('') : '<div class="library-empty">Ничего не найдено. Попробуйте другое название.</div>'
    list.querySelectorAll('[data-palette-index]').forEach((row) => {
      row.addEventListener('click', () => run(visible[Number(row.dataset.paletteIndex)]))
      row.addEventListener('pointermove', () => { if (active !== Number(row.dataset.paletteIndex)) { active = Number(row.dataset.paletteIndex); paint() } })
    })
    paint()
  }
  overlay.querySelector('[data-close]').addEventListener('click', close)
  overlay.addEventListener('mousedown', (event) => { if (event.target === overlay) close() })
  input.addEventListener('input', render)
  input.addEventListener('keydown', (event) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      if (visible.length) { active = (active + (event.key === 'ArrowDown' ? 1 : -1) + visible.length) % visible.length; paint() }
    } else if (event.key === 'Enter') { event.preventDefault(); run(visible[active]) }
  })
  render()
  input.focus()
}

async function reload() {
  if (!state.boot) return loadWorkspace(ReloadConfig)
  try {
    stopWatch()
    state.boot = await ReloadConfig()
    state.configEpoch = (state.configEpoch || 0) + 1
    state.activateTabSeq = (state.activateTabSeq || 0) + 1
    for (const op of state.operations.values()) op.cancelRequested = true
    state.leases.clear()
    state.setsSeq = (state.setsSeq || 0) + 1
    state.shardSets = { key: '', list: [] }
    state.commandResult = state.commandError = state.maintenanceResult = state.maintenanceError = ''
    state.commandBlocks = state.maintenanceBlocks = state.toolBlocks = null
    state.writeMode = false
    state.catalog = state.databaseTree = state.response = state.foundTarget = null
    state.health = state.lastTool = null
    state.error = ''; state.toolResult = ''; state.toolError = ''
    state.catalogRequest++; state.treeRequest++
    state.shards = []; state.selectedPositions = new Set(); state.selector = ''
    const epoch = state.configEpoch
    const saved = new Map()
    for (const tab of [...state.tabs, ...state.closedTabs]) {
      saved.set(tab, { positions: tab.positions || [], generation: tab.targetGeneration })
      tab.writeMode = false; tab.selector = ''; tab.positions = []
      tab.error = ''
      tab.selectionReset = false
      tab.response = tab.resultSet = tab.pinned = tab.quick = tab.plan = tab.lastRun = null
      tab._changesCache = tab._compareCache = null
      if (tab.migration) { tab.migration.stages = tab.migration.response = null; tab.migration.preview = '' }
    }
    chooseInitialTarget()
    const targets = new Map()
    for (const [tab, { positions, generation }] of saved) {
      if (generation !== tab.targetGeneration) continue
      const storage = state.boot.services?.find(s => s.name === tab.service)?.storages?.find(s => s.name === tab.storage)
      if (!storage) { tab.service = tab.storage = ''; continue }
      const key = JSON.stringify([tab.service, tab.storage])
      if (!targets.has(key)) {
        try {
          targets.set(key, await Shards(tab.service, tab.storage))
        } catch (error) {
          if (epoch !== state.configEpoch) return
          if (generation !== tab.targetGeneration) continue
          throw error
        }
      }
      if (epoch !== state.configEpoch) return
      if (generation !== tab.targetGeneration || key !== JSON.stringify([tab.service, tab.storage])) continue
      const shards = targets.get(key)
      // Do not widen a previous "all" selection when the cluster grows.
      const available = new Set(shards.map(shard => shard.position))
      if (positions.some(p => !available.has(p))) {
        tab.selectionReset = true
        if (tab.id === state.activeTabId) state.shards = shards
        continue
      }
      tab.positions = [...positions].sort((a,b) => a-b)
      tab.selector = tab.positions.length && tab.positions.length === shards.length ? 'all' : compactPositions(tab.positions)
      if (tab.id === state.activeTabId) {
        state.shards = shards; state.selectedPositions = new Set(tab.positions); state.selector = tab.selector
      }
    }
    renderContext()
    scheduleWorkspaceSave()
    renderSidebar(); renderNotices(); renderTargetSummary(); renderContent()
    await Promise.all([loadShardSets(), warmCatalog()])
  } catch (error) {
    state.error = errorMessage(error)
    renderContent()
  }
}

function chooseInitialTarget() {
  const current = state.boot?.services?.find((item) => item.name === state.service)?.storages?.find((item) => item.name === state.storage)
  if (current) return
  state.service = ''
  state.storage = ''
  state.selector = 'all'
  state.shards = []
  state.selectedPositions = new Set()
}

async function init() {
  applyTheme()
  shell()
  applyTheme()
  window.addEventListener('keydown', globalShortcuts)
  window.addEventListener('keydown', handleDialogKeyboard, true)
  window.addEventListener('beforeunload', persistWorkspace)
  await loadWorkspace(Bootstrap)
}

async function loadWorkspace(load) {
  try {
    state.boot = await load()
    state.writeMode = Boolean(state.boot?.writeModeDefault)
    chooseInitialTarget()
    const restored = decodeWorkspace(localStorage.getItem('terox.workspace'), state.boot.services || [])
    if (restored) {
      state.tabs = restored.tabs; state.activeTabId = restored.activeTabId
      state.nextTabId = Math.max(0, ...state.tabs.map(tab => tab.id)) + 1
      // Drafts come back, but the app always starts with a collapsed tree and no
      // connection or shard preselected: the target is an explicit choice.
      for (const tab of state.tabs) { tab.service = ''; tab.storage = ''; tab.selector = ''; tab.positions = [] }
      state.writeMode = false
    }
    state.service = ''; state.storage = ''; state.selector = ''
    state.shards = []; state.selectedPositions = new Set()
    // First run gets one empty tab; a saved workspace with every tab closed stays empty.
    if (!restored) ensureQueryTabs()
    state.workspaceReady = true
    renderSidebar()
    renderNotices()
    renderTargetSummary()
    renderContent()
  } catch (error) {
    document.querySelector('#content').innerHTML = `<div class="fatal"><span>!</span><h2>Terox не смог загрузить конфигурацию</h2><p>${escapeHTML(errorMessage(error))}</p><small>Исправьте конфигурацию и нажмите «Перечитать config.yaml».</small></div>`
  }
}

export { applyInspectorVisibility, bindPanelSplitters, bindVerticalSplitter, captureEditorSession, chooseInitialTarget, clusterFormValue, globalShortcuts, init, persistWorkspace, reload, renderContent, renderNotices, restoreEditorScroll, scheduleWorkspaceSave, shell, showAddCluster, showPalette, showSettings, toggleInspector, workspaceSaveTimer }
