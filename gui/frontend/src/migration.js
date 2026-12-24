// Terox Desktop — migration. Migration mode of a console tab: the whole tab
// text is the migration body, the shards selected on the left are the target,
// and the rollout stages are shown before anything runs.
import { ApplyMigration, MigrationStages, PreviewMigration } from '../wailsjs/go/main/App'
import { maybeNotify, openSQLTab, renderRunning } from './editor.js'
import { warmCatalog } from './structure.js'
import { renderResult } from './results.js'
import { renderContent, scheduleWorkspaceSave } from './shell.js'
import { activeTab, editors, operationOf, selectedStorage, state } from './state.js'
import { errorMessage, escapeHTML, humanError, icon, plural, showModal } from './ui.js'

// reapply off: shards where this name is already applied are skipped and a
// changed text is refused. reapply on: every selected shard runs, new text included.
const DEFAULT_MIGRATION = { on: false, name: 'migration.sql', canary: true, batch: 8, reapply: false }

function tabMigration(tab) {
  if (!tab.migration) tab.migration = { ...DEFAULT_MIGRATION }
  return tab.migration
}

function migrationActive() {
  return Boolean(activeTab()?.migration?.on)
}

function toggleMigrationMode() {
  const tab = activeTab()
  if (!tab || operationOf(tab.id)) return
  const migration = tabMigration(tab)
  migration.on = !migration.on
  migration.preview = ''; migration.error = ''; migration.response = null
  renderContent()
  if (migration.on) loadStages(tab)
}

function migrationBarHTML(tab) {
  const m = tabMigration(tab)
  return `<div class="migration-bar">
    <div class="migration-fields">
      <label title="Под этим именем шарды записываются в журнал миграций (общий с CLI): по нему Terox знает, где миграция уже прошла">Имя <input id="migration-name" value="${escapeHTML(m.name)}" spellcheck="false"/></label>
      <label title="Первый этап — один шард. После него пауза: проверьте результат и нажмите «Применить этап» ещё раз"><input type="checkbox" id="migration-canary" ${m.canary ? 'checked' : ''}/> Начать с одного шарда</label>
      <label title="Сколько шардов в каждом следующем этапе; 0 — все оставшиеся сразу">Дальше по <input type="number" id="migration-batch" min="0" value="${escapeHTML(String(m.batch ?? 0))}"/> шардов за раз</label>
      <label class="${m.reapply ? 'migration-danger' : ''}" title="Обычно шарды, где миграция с этим именем уже прошла, пропускаются. Включите, чтобы прогнать её снова на всех выбранных шардах — в том числе с изменённым текстом"><input type="checkbox" id="migration-reapply" ${m.reapply ? 'checked' : ''}/> Накатить заново на всех шардах</label>
    </div>
    <div class="migration-stages" id="migration-stages">${stagesHTML(m)}</div>
  </div>`
}

function stagesHTML(m) {
  const storage = selectedStorage()
  if (!storage) return '<span class="stage-hint">Выберите подключение слева — миграция выполнится только на выбранных шардах.</span>'
  if (!state.selectedPositions.size) return `<span class="stage-hint">${escapeHTML(state.service)}/${escapeHTML(state.storage)}: выберите шарды слева.</span>`
  const stages = m.stages?.stages
  const head = `<span class="stage-target ${storage.prod ? 'prod' : ''}">${escapeHTML(state.service)}/${escapeHTML(state.storage)}${storage.prod ? ' · PROD' : ''} · ${state.selectedPositions.size} ${plural(state.selectedPositions.size, 'шард', 'шарда', 'шардов')}</span>`
  if (m.stageError) return `${head}<span class="stage-warn">${escapeHTML(m.stageError)}</span>`
  if (!stages) return `${head}<span class="stage-hint">считаю этапы…</span>`
  const range = (labels) => labels.length <= 3 ? labels.join(', ') : `${labels[0]} … ${labels[labels.length - 1]}`
  const chips = stages.slice(0, 6).map((labels, index) => `<span class="stage ${index === 0 ? 'next' : ''}" title="${escapeHTML(labels.join(', '))}"><b>${index + 1}</b>${index === 0 && m.canary ? 'canary · ' : ''}${escapeHTML(range(labels))}${labels.length > 3 ? ` <small>${labels.length}</small>` : ''}</span>`).join('<i>→</i>')
  const more = stages.length > 6 ? `<span class="stage-hint">и ещё ${stages.length - 6}</span>` : ''
  const appliedCount = m.stages.applied?.length || 0
  const applied = !appliedCount ? '' : m.reapply
    ? `<span class="stage-warn" title="${escapeHTML(m.stages.applied.join(', '))}">Повторно на ${appliedCount} ${plural(appliedCount, 'шарде', 'шардах', 'шардах')}, где уже применено</span>`
    : `<span class="stage-hint" title="${escapeHTML(m.stages.applied.join(', '))}">уже применено на ${appliedCount} — будут пропущены</span>`
  const changed = m.stages.changed && !m.reapply ? `<span class="stage-warn">Текст изменился с прошлого применения — дайте новое имя (например, «${escapeHTML(nextMigrationName(m.name))}»)</span>` : ''
  const nothing = !stages.length ? '<span class="stage-hint">Все выбранные шарды уже применены.</span>' : ''
  return `${head}${stages.length ? `<span class="stage-list">${chips}${more}</span><span class="stage-hint">Один запуск — один этап, затем можно проверить результат.</span>` : nothing}${applied}${changed}`
}

// Recomputed from the same rollout planner ApplyMigration uses, so what is
// shown is what will run. Debounced: it reads the local ledger only.
function loadStages(tab = activeTab()) {
  const m = tab?.migration
  if (!m) return
  clearTimeout(m.stagesTimer)
  const epoch = state.configEpoch
  const seq = m.stagesSeq = (m.stagesSeq || 0) + 1
  const current = () => tab.migration === m && seq === m.stagesSeq && epoch === state.configEpoch
  if (m.review && !sameMigration(tab, m, m.review, epoch)) {
    m.review = null; m.checking = false
    m.preview = ''; m.response = null; m.error = ''; m.renameTo = ''
    if (tab === activeTab()) renderResult()
  }
  m.stageError = ''; m.stages = null; renderStages(tab)
  m.stagesTimer = setTimeout(async () => {
    if (!current()) return
    const service = tab?.service || state.service
    const storage = tab?.storage || state.storage
    const selector = tab?.selector || state.selector
    const hasShards = tab === activeTab() ? state.selectedPositions.size > 0 : Boolean(tab?.positions?.length)
    if (!m?.on || !storage || !hasShards) { renderStages(tab); return }
    try {
      const stages = await MigrationStages({ service, storage, selector, name: m.name || 'migration.sql', sql: migrationSQL(tab), canary: m.canary, batch: migrationBatch(m), resume: !m.reapply, force: Boolean(m.reapply) })
      if (!current()) return
      m.stageError = ''; m.stages = stages
    } catch (error) {
      if (!current()) return
      m.stageError = errorMessage(error); m.stages = null
    }
    renderStages(tab)
  }, 200)
}

function renderStages(tab) {
  const node = document.querySelector('#migration-stages')
  if (node && tab === activeTab() && tab.migration) { node.innerHTML = stagesHTML(tab.migration); renderMigrationRunning() }
}

function bindMigrationBar(tab) {
  const m = tabMigration(tab)
  const bind = (id, key, read) => document.querySelector(id)?.addEventListener(id === '#migration-name' || id === '#migration-batch' ? 'input' : 'change', (event) => {
    m[key] = read(event.target)
    m.preview = ''; m.response = null; m.error = ''
    loadStages(tab); scheduleWorkspaceSave(); renderResult()
  })
  bind('#migration-name', 'name', (input) => input.value.trim())
  bind('#migration-canary', 'canary', (input) => input.checked)
  bind('#migration-batch', 'batch', (input) => input.value)
  bind('#migration-reapply', 'reapply', (input) => input.checked)
  document.querySelector('#preview-migration')?.addEventListener('click', previewMigration)
  document.querySelector('#apply-migration')?.addEventListener('click', applyMigration)
  loadStages(tab)
}

function migrationSQL(tab) {
  return (tab === editors.sqlTab && editors.sql ? editors.sql.state.doc.toString() : tab?.sql || '').trim()
}

// Zero means the whole remainder. Never convert an empty or invalid input to zero.
function migrationBatch(m) {
  const size = m.batch === undefined ? 0 : Number(m.batch)
  if (String(m.batch).trim() === '' || m.batch === null || !Number.isSafeInteger(size) || size < 0) {
    throw new Error('Размер этапа — целое число от 0. Укажите 0, чтобы выбрать все оставшиеся шарды.')
  }
  return size
}

function migrationRequest(tab, sql, confirmation = '') {
  const m = tabMigration(tab)
  return {
    service: state.service, storage: state.storage, selector: state.selector, sql,
    name: m.name || 'migration.sql', canary: m.canary, batch: migrationBatch(m), resume: !m.reapply, force: Boolean(m.reapply),
    writeMode: state.writeMode, confirmation,
  }
}

// Do not attach a late result (or advance canary) to a different draft.
function sameMigration(tab, m, req, epoch) {
  const target = tab === activeTab() ? state : tab
  return tab.migration === m && m.on && state.configEpoch === epoch &&
    (m.name || 'migration.sql') === req.name && migrationSQL(tab) === req.sql &&
    m.canary === req.canary && String(m.batch ?? 0).trim() !== '' && Number(m.batch ?? 0) === req.batch && Boolean(m.reapply) === req.force &&
    target.service === req.service && target.storage === req.storage && target.selector === req.selector
}

async function previewMigration() {
  const tab = activeTab()
  if (!tab || operationOf(tab.id)) return
  const m = tabMigration(tab)
  const sqlText = migrationSQL(tab)
  if (!sqlText) return
  if (!state.storage || !state.selectedPositions.size) { m.error = 'Выберите подключение и шарды слева'; renderResult(); return }
  const previewId = m.previewId = (m.previewId || 0) + 1
  m.uncertain = false; m.error = ''; m.response = null; m.preview = ''; m.checking = true
  renderResult()
  let req
  try { req = migrationRequest(tab, sqlText) } catch (error) {
    m.checking = false; m.error = errorMessage(error); renderResult(); return
  }
  const epoch = state.configEpoch
  m.review = req
  const current = () => m.previewId === previewId && m.review === req && sameMigration(tab, m, req, epoch)
  try {
    const preview = await PreviewMigration(req)
    if (current()) m.preview = preview.text
  } catch (error) {
    if (current()) m.error = migrationError(error, m)
  } finally {
    if (m.previewId === previewId) {
      m.checking = false
      if (tab === activeTab()) renderResult()
    }
  }
}

async function applyMigration() {
  const tab = activeTab()
  if (!tab || operationOf(tab.id)) return
  const m = tabMigration(tab)
  const sqlText = migrationSQL(tab)
  if (!sqlText) return
  if (!state.storage || !state.selectedPositions.size) { m.error = 'Выберите подключение и шарды слева'; renderResult(); return }
  if (!state.writeMode) { m.error = 'Сначала включите режим записи в верхней панели.'; renderResult(); return }
  let req
  try { req = migrationRequest(tab, sqlText) } catch (error) {
    m.checking = false; m.error = errorMessage(error); renderResult(); return
  }
  const epoch = state.configEpoch
  m.previewId = (m.previewId || 0) + 1
  m.checking = false
  m.review = req
  const current = () => sameMigration(tab, m, req, epoch)
  const operation = { kind: 'migration', tabId: tab.id, runId: `migration-${tab.id}-${Date.now()}`, phase: 'planning', cancelRequested: false, stopping: false, progress: { done: 0, total: 1, failed: 0 } }
  state.operations.set(tab.id, operation)
  m.uncertain = false; m.error = ''; m.response = null; m.preview = ''
  renderRunning(); renderResult()
  try {
    const stages = await MigrationStages(req)
    if (operation.cancelRequested || !current()) return
    if (stages.changed && !req.force) { m.error = changedTextError(m); return }
    const stage = stages.stages?.[0]
    if (!stage?.length) { m.preview = 'Все выбранные шарды уже применены.'; return }
    const again = req.force ? stage.filter((label) => stages.applied?.includes(label)) : []
    operation.progress.total = stage.length
    // MigrationStages validates the entire file and binds the plan to this
    // confirmation. PlanQuery only accepts one read statement.
    const confirmation = stages.confirmation
    const accepted = await showModal({
      title: stages.prod ? 'Применить этап миграции на PROD?' : 'Применить этап миграции?',
      text: `${req.service}/${req.storage} · «${req.name}»\nЭтот этап: ${stage.join(', ')}${again.length ? `\n⚠ Повторно, где уже применено: ${again.join(', ')}` : ''}${stages.stages.length > 1 ? `\nПосле него останется этапов: ${stages.stages.length - 1}` : ''}\n${stages.nonTransactional ? 'Без транзакционной обёртки.' : `С statement_timeout=${state.boot.statementTimeout} и lock_timeout из config.yaml.`}`,
      phrase: confirmation,
      confirmLabel: 'Применить этап', danger: true,
    })
    if (!accepted || operation.cancelRequested || !current()) return
    operation.phase = 'executing'
    const result = await ApplyMigration({ ...req, planToken: stages.planToken, confirmation, runId: operation.runId })
    if (result.applied) { state.databaseTree = null; state.catalog = null; warmCatalog() }
    maybeNotify(tab, 'Этап миграции', result.completed ? `«${req.name}» применена полностью` : `«${req.name}»: применено ${result.applied}, осталось ${result.remaining}`)
    if (!current()) return
    m.response = result
    // The next press continues with the next stage and skips what just ran.
    if (!m.response.completed && m.response.applied > 0) {
      m.reapply = false; m.canary = false
      m.review = { ...req, force: false, canary: false }
    }
  } catch (error) {
    if (!current()) {
      if (operation.phase === 'executing') await showModal({ title: `Ошибка миграции «${req.name}»`, text: humanError(error), confirmLabel: 'Закрыть', danger: true })
      return
    }
    m.uncertain = /ledger could not be saved|unconfirmed migration/i.test(errorMessage(error))
    if (m.uncertain) {
      // A checked reapply box is not consent to retry a partially committed script.
      m.reapply = false
      m.review = { ...req, force: false }
      state.databaseTree = null; state.catalog = null; warmCatalog()
    }
    m.error = migrationError(error, m)
  }
  finally {
    if (current() && operation.cancelRequested && !m.response && !m.error) m.error = 'Запуск отменён'
    state.operations.delete(tab.id)
    if (tab === activeTab()) renderContent()
    if (tab === activeTab()) loadStages(tab)
  }
}

function renderMigrationRunning() {
  const apply = document.querySelector('#apply-migration')
  const preview = document.querySelector('#preview-migration')
  if (!apply) return
  const own = Boolean(operationOf(state.activeTabId))
  const ready = Boolean(state.selectedPositions.size && editors.sql?.state.doc.toString().trim())
  apply.disabled = own || !ready || !activeTab()?.migration?.stages?.stages?.length
  if (preview) preview.disabled = own || !ready
  apply.innerHTML = own ? '<span class="spinner"></span><span>Применяется…</span>' : `${icon('migration')}<span>Применить этап</span>`
}

function migrationResultHTML(m) {
  if (m.error) return `<div class="error-state"><span>!</span><div><strong>${m.uncertain ? 'Проверьте состояние БД до повтора' : 'Миграция не применена'}</strong><p>${escapeHTML(m.error)}</p>${m.renameTo ? `<div class="error-actions"><button class="secondary" data-rename-migration>Сохранить как «${escapeHTML(m.renameTo)}»</button></div>` : ''}</div></div>`
  if (m.checking) return '<div class="empty-state"><span class="spinner"></span><strong>Проверяю план миграции…</strong></div>'
  if (m.preview) return `<div class="result-head"><div><strong>План миграции</strong><span>SQL ещё не выполнялся</span></div><span class="good-badge">DRY RUN</span></div><pre class="migration-preview">${escapeHTML(m.preview)}</pre>`
  const result = m.response
  if (!result) return '<div class="empty-state"><div class="empty-glyph">◇</div><strong>Режим миграции</strong><span>Весь текст вкладки — это миграция. Сначала «Проверить план» (⌘↵): Terox покажет текст, таймауты и этапы. Затем «Применить этап» — по одному этапу за запуск.</span></div>'
  return `<div class="result-head"><div><strong>${result.failed ? (result.applied ? 'Этап применён частично' : 'Этап не применён') : result.completed ? 'Миграция завершена' : `Этап ${result.stage} из ${result.stageTotal} применён`}</strong><span>${result.applied} успешно · ${result.failed} ошибок · ${result.remaining} осталось · ${result.durationMs} ms</span></div><span class="${result.failed ? 'bad-badge' : 'good-badge'}">${result.completed ? 'ГОТОВО' : 'ПАУЗА'}</span></div>
    <div class="migration-summary">${result.nonAtomic ? '<div class="migration-warning">Нетранзакционный текст: успешные операторы нельзя автоматически откатить.</div>' : ''}
      <div class="shard-grid">${(result.shards ?? []).map((item) => `<div class="shard-row ${escapeHTML(item.state)}"><span class="status-dot"></span><b>${escapeHTML(item.label)}</b><span>${item.affected} строк</span><span>${item.durationMs} ms</span><em>${escapeHTML(item.error || item.state)}</em></div>`).join('')}</div>
      ${result.remaining ? `<div class="pending-line">Следующий этап: ${escapeHTML((result.pendingShards ?? []).slice(0, 12).join(', '))}${(result.pendingShards ?? []).length > 12 ? ' …' : ''}. Нажмите «Применить этап», когда проверите результат.</div>` : ''}</div>`
}

// Opens SQL suggested elsewhere (a plan finding) as a new console tab in
// migration mode. It still goes through dry-run, canary and confirmation.
function openInMigration(sqlText, name) {
  openSQLTab(sqlText)
  const tab = activeTab()
  if (!tab) return
  tab.migration = { ...DEFAULT_MIGRATION, on: true, name }
  renderContent()
  loadStages(tab)
}

// add_version.sql → add_version_v2.sql → add_version_v3.sql
function nextMigrationName(name) {
  const match = /^(.*?)(?:_v(\d+))?(\.sql)?$/i.exec(name || 'migration.sql')
  return `${match[1]}_v${Number(match[2] || 1) + 1}${match[3] || '.sql'}`
}

function changedTextError(m) {
  m.renameTo = nextMigrationName(m.name)
  return `Под именем «${m.name}» уже применён другой текст. Чтобы на шардах не оказались разные версии, дайте изменённой миграции новое имя. Если правка только косметическая (комментарии, отступы), включите «Накатить заново на всех шардах».`
}

function migrationError(error, m) {
  m.renameTo = ''
  return /changed since it was applied|checksum mismatch/i.test(errorMessage(error)) ? changedTextError(m) : humanError(error)
}

function bindMigrationResult(card, tab) {
  card.querySelector('[data-rename-migration]')?.addEventListener('click', () => {
    const m = tabMigration(tab)
    m.name = m.renameTo
    m.renameTo = ''; m.error = ''; m.preview = ''; m.response = null
    renderContent()
    loadStages(tab)
  })
}

export { DEFAULT_MIGRATION, applyMigration, bindMigrationBar, bindMigrationResult, changedTextError, loadStages, migrationActive, migrationBarHTML, migrationError, migrationRequest, migrationResultHTML, migrationSQL, nextMigrationName, openInMigration, previewMigration, renderMigrationRunning, renderStages, stagesHTML, tabMigration, toggleMigrationMode }
