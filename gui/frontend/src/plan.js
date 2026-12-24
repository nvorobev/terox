// Terox Desktop — plan. Generated from the former single main.js; see README.
import { displaySelector } from './shard-selection.js'
import { CancelQuery, ComparePlanBaseline, ExplainPlan, PlanBaselines, SavePlanBaseline } from '../wailsjs/go/main/App'
import { currentStatementSQL } from './editor.js'
import { openInMigration } from './migration.js'
import { renderResult } from './results.js'
import { bindParams } from './params.js'
import { activeTab, executionTarget, state } from './state.js'
import { askText, errorMessage, escapeHTML, humanError, icon, plural, showContextMenu, showModal } from './ui.js'

// mode: 'estimate' plans only; 'analyze' executes on the first selected shard,
// 'analyze-all' on every selected shard — both read-only and behind a phrase.
async function explainCurrent(mode = 'estimate') {
  const tab = activeTab()
  if (!tab || tab.binding || tab.plan?.loading) return
  const analyze = mode !== 'estimate'
  const previous = tab.plan
  const prepared = analyze && previous?.data && previous.sql
  let sqlText = prepared || currentStatementSQL()
  if (!sqlText) return
  const epoch = state.configEpoch
  const generation = tab.targetGeneration
  const current = () => state.configEpoch === epoch && generation === tab.targetGeneration
  const show = (plan) => {
    if (!current()) return
    tab.plan = plan
    if (state.activeTabId === tab.id) { state.resultPanel = 'plan'; renderResult() }
  }
  if (!state.storage || !state.selectedPositions.size) return show({ sql: sqlText, error: 'Выберите подключение и шарды слева' })
  // ANALYZE must execute exactly the previously displayed, already bound plan.
  if (!prepared && /[:$]/.test(sqlText)) {
    const target = executionTarget()
    const source = sqlText
    tab.binding = true
    try { sqlText = await bindParams(source) }
    finally { tab.binding = false }
    if (!sqlText || !current() || activeTab() !== tab || target !== executionTarget() || source !== currentStatementSQL()) return
  }
  const req = { service: state.service, storage: state.storage, selector: state.selector, sql: sqlText, analyze, allShards: mode === 'analyze-all', confirmation: analyze ? 'execute' : '', runId: `plan-${tab.id}-${Date.now()}` }
  if (analyze) {
    const scope = req.allShards ? `на всех выбранных шардах (${state.selectedPositions.size})` : 'на первом выбранном шарде'
    const accepted = await showModal({
      title: 'Выполнить EXPLAIN ANALYZE?',
      text: `Запрос действительно выполнится ${scope} в read-only транзакции.\nЦель: ${req.service}/${req.storage} · шарды ${displaySelector(req.selector)}\nВнешние эффекты волатильных функций откатить нельзя.\n\n${sqlText.slice(0, 400)}`,
      phrase: 'execute', confirmLabel: 'Выполнить', danger: true,
    })
    if (!accepted || !current() || activeTab() !== tab || tab.plan !== previous) return
  }
  const pending = { sql: sqlText, loading: true, analyze, runId: req.runId }
  show(pending)
  try {
    show({ sql: sqlText, data: await ExplainPlan(req), origin: req, group: 0, node: null })
  } catch (error) {
    show(analyze && previous?.data ? { ...previous, notice: errorMessage(error) } : { sql: sqlText, error: errorMessage(error) })
  } finally { pending.loading = false }
}

function planNumber(value) {
  const n = Math.abs(value)
  if (n >= 1e9) return `${(value / 1e9).toFixed(1)}B`
  if (n >= 1e6) return `${(value / 1e6).toFixed(1)}M`
  if (n >= 1e4) return `${(value / 1e3).toFixed(0)}k`
  return String(Math.round(value))
}

function planMs(ms) {
  return ms >= 1000 ? `${(ms / 1000).toFixed(2)} s` : ms >= 10 ? `${ms.toFixed(0)} ms` : `${ms.toFixed(2)} ms`
}

function renderPlan(container, plan) {
  if (plan.loading) {
    container.innerHTML = `<div class="empty-state"><span class="spinner"></span><strong>${plan.analyze ? 'Выполняю EXPLAIN ANALYZE…' : 'Строю план…'}</strong><button class="secondary" data-plan-stop ${plan.stopping ? 'disabled' : ''}>${plan.stopping ? 'Останавливается…' : 'Остановить'}</button></div>`
    container.querySelector('[data-plan-stop]').addEventListener('click', async () => {
      plan.stopping = true
      renderPlan(container, plan)
      for (let attempt = 0; attempt < 20 && plan.loading; attempt++) {
        try { if (await CancelQuery(plan.runId)) break } catch (_) {}
        await new Promise((resolve) => setTimeout(resolve, 50))
      }
    })
    return
  }
  if (plan.error) { container.innerHTML = `<div class="error-state"><span>!</span><div><strong>План не получен</strong><p>${escapeHTML(plan.error)}</p></div></div>`; return }
  const data = plan.data
  const group = data.groups[plan.group] || data.groups[0]
  const nodes = []
  ;(function walk(node, depth) { nodes.push({ node, depth }); (node.children || []).forEach((child) => walk(child, depth + 1)) })(group.tree, 0)
  const byLabel = new Map()
  for (const item of group.findings) {
    if (!item.node) continue
    if (!byLabel.has(item.node)) byLabel.set(item.node, [])
    byLabel.get(item.node).push(item)
  }
  const rank = { CRITICAL: 3, WARNING: 2, INFO: 1 }
  const severityOf = (node) => (byLabel.get(node.label) || []).reduce((top, item) => (rank[item.severity] || 0) > (rank[top] || 0) ? item.severity : top, '')
  const selected = nodes.find(({ node }) => node.id === plan.node)?.node || null
  const letter = (index) => String.fromCharCode(65 + index % 26)
  const severityLabel = { CRITICAL: 'критично', WARNING: 'внимание', INFO: 'заметка' }
  const stat = (label, value, tone = '') => value ? `<span class="plan-stat ${tone}"><small>${label}</small><b>${value}</b></span>` : ''
  const staleTarget = plan.origin && (plan.origin.service !== state.service || plan.origin.storage !== state.storage || plan.origin.selector !== state.selector)
  const riskTone = /high|critical/i.test(group.risk) ? 'bad' : /medium/i.test(group.risk) ? 'warn' : ''
  const slowest = Math.max(1, ...(group.times || []).map((item) => item.execMs))
  const median = [...(group.times || [])].map((item) => item.execMs).sort((a, b) => a - b)[Math.floor((group.times || []).length / 2)] || 0

  const row = ({ node, depth }) => {
    const severity = severityOf(node)
    const count = (byLabel.get(node.label) || []).length
    const heat = node.share >= 0.5 ? 'hot' : node.share >= 0.2 ? 'warm' : 'cool'
    const rows = node.analyzed
      ? `<b>${planNumber(node.actualRows)}</b> <small>${plural(node.actualRows, 'строка', 'строки', 'строк')} · план ${planNumber(node.planRows * node.loops)}</small>`
      : `<b>${planNumber(node.planRows)}</b> <small>${plural(node.planRows, 'строка', 'строки', 'строк')}, оценка</small>`
    return `<button class="plan-node ${severity.toLowerCase()} ${selected?.id === node.id ? 'selected' : ''}" data-plan-node="${node.id}" style="padding-left:${10 + depth * 18}px">
      <span class="plan-name">${depth ? '<i class="plan-branch"></i>' : ''}<b>${escapeHTML(node.type)}</b>${node.relation ? `<em>${escapeHTML(node.relation)}</em>` : ''}${node.index ? `<em class="index">${escapeHTML(node.index)}</em>` : ''}${node.detail ? `<small>${escapeHTML(node.detail)}</small>` : ''}</span>
      <span class="plan-badges">${count ? `<span class="plan-badge ${severity.toLowerCase()}" title="Находок по этому узлу: ${count}">${count}</span>` : ''}${node.misestimate >= 10 ? `<span class="plan-badge estimate" title="Планировщик ошибся с числом строк в ${planNumber(node.misestimate)} раз: ${node.under ? 'ожидал меньше' : 'ожидал больше'}">${node.under ? '↑' : '↓'}×${planNumber(node.misestimate)}</span>` : ''}${node.loops > 1 ? `<span class="plan-badge loops" title="Узел выполнен ${planNumber(node.loops)} раз">×${planNumber(node.loops)}</span>` : ''}</span>
      <span class="plan-rows">${rows}</span>
      <span class="plan-time">${node.analyzed ? planMs(node.selfMs) : `cost ${node.selfCost > 0 && node.selfCost < 10 ? node.selfCost.toFixed(2) : planNumber(node.selfCost)}`}</span>
      <span class="plan-heat ${heat}" title="Доля ${data.analyzed ? 'собственного времени' : 'стоимости'} узла в запросе"><i style="width:${Math.max(1, node.share * 100).toFixed(1)}%"></i><small>${Math.round(node.share * 100)}%</small></span>
    </button>`
  }
  const finding = (item, index) => `<article class="plan-finding ${escapeHTML(String(item.severity || '').toLowerCase())} ${selected && item.node === selected.label ? 'current' : ''}">
      <header><span class="plan-severity">${escapeHTML(severityLabel[item.severity] || item.severity || '')}</span><strong>${escapeHTML(item.title)}</strong></header>
      ${item.node ? `<button class="plan-finding-node" data-plan-label="${escapeHTML(item.node)}" title="Показать узел в дереве">${icon('plan')}<span>${escapeHTML(item.node)}</span></button>` : ''}
      ${item.evidence?.length ? `<ul>${item.evidence.map((line) => `<li>${escapeHTML(line)}</li>`).join('')}</ul>` : ''}
      ${item.hypothesis ? `<p><small>Вероятная причина</small>${escapeHTML(item.hypothesis)}</p>` : ''}
      ${item.checks?.length ? `<p><small>Как проверить</small></p><ul>${item.checks.map((line) => `<li>${escapeHTML(line)}</li>`).join('')}</ul>` : ''}
      ${item.actions?.length ? `<p><small>Что сделать</small></p>${item.actions.map((action, at) => `<div class="plan-action"><pre>${escapeHTML(action)}</pre><button data-copy-action="${index}:${at}" title="Скопировать">${icon('copy')}</button>${actionStatement(action) ? `<button class="plan-to-migration" data-migrate-action="${index}:${at}" title="${actionIsTemplate(action) ? 'Открыть как черновик миграции — сначала замените заготовки (…, <table>, col_a)' : 'Открыть в разделе «Миграции»: dry-run, canary и подтверждение'}">${icon('migration')}<span>${actionIsTemplate(action) ? 'черновик' : 'в миграцию'}</span></button>` : ''}</div>`).join('')}` : ''}
      <footer>уверенность ${Math.round((item.confidence || 0) * 100)}%${item.impact ? ` · эффект ${escapeHTML(item.impact)}` : ''} · ${escapeHTML(item.rule)}</footer>
    </article>`
  const ordered = group.findings.map((item, index) => ({ item, index })).sort((a, b) => Number(Boolean(selected && b.item.node === selected.label)) - Number(Boolean(selected && a.item.node === selected.label)))
  const detail = !selected ? '' : `<section class="plan-detail"><h4>${escapeHTML(selected.label)}</h4>
      <dl>${[['Стоимость', planNumber(selected.cost)], ['Строк по плану', planNumber(selected.planRows)], ...(selected.analyzed ? [['Строк фактически', planNumber(selected.actualRows)], ['Повторов', planNumber(selected.loops)], ['Время с детьми', planMs(selected.totalMs)], ['Собственное время', planMs(selected.selfMs)]] : []), ...(selected.rowsRemoved ? [['Отброшено фильтром', planNumber(selected.rowsRemoved)]] : [])].map(([name, value]) => `<div><dt>${name}</dt><dd>${value}</dd></div>`).join('')}</dl>
      ${(selected.conditions || []).map((line) => `<pre>${escapeHTML(line)}</pre>`).join('')}
      ${(selected.notes || []).length ? `<ul>${selected.notes.map((line) => `<li>${escapeHTML(line)}</li>`).join('')}</ul>` : ''}</section>`

  container.innerHTML = `
    <div class="plan-head">
      <span class="plan-mode ${data.analyzed ? 'measured' : ''}">${data.analyzed ? 'Фактический · ANALYZE' : 'Оценочный план'}</span>
      ${data.analyzed ? stat('риск', escapeHTML(group.risk), riskTone) : ''}${stat('выполнение', data.analyzed ? planMs(group.executionMs) : '')}${stat('планирование', group.planningMs ? planMs(group.planningMs) : '')}${stat('вернул строк', data.analyzed ? planNumber(group.rowsReturned) : '')}${stat('прочитал строк', data.analyzed && group.rowsProcessed ? planNumber(group.rowsProcessed) : '')}${stat('с диска', group.diskReadMb ? `${group.diskReadMb.toFixed(1)} MB` : '', 'warn')}${stat('temp', group.tempMb ? `${group.tempMb.toFixed(1)} MB` : '', 'warn')}${stat('шардов', String(data.shardCount))}
      <span class="spacer"></span>
      <button class="secondary" data-baseline-save title="Сохранить этот план как эталон — потом можно сравнить «до и после» здесь или в CLI (\\explain compare)">${icon('save')}<span>Эталон</span></button>
      <button class="secondary" data-baseline-compare title="Сравнить этот план с сохранённым эталоном">Сравнить…</button>
      <button class="secondary" data-plan-run="analyze" title="Выполнить запрос на первом выбранном шарде и измерить каждый узел">ANALYZE · 1 шард</button>
      <button class="secondary" data-plan-run="analyze-all" title="Выполнить запрос на всех выбранных шардах и сравнить время">ANALYZE · все</button>
    </div>
    ${plan.notice ? `<div class="plan-note bad">ANALYZE не выполнен: ${escapeHTML(plan.notice)}</div>` : ''}
    ${plan.saved ? `<div class="plan-note good">Эталон «${escapeHTML(plan.saved)}» сохранён. После изменений постройте план снова и нажмите «Сравнить…».</div>` : ''}
    ${data.warning ? `<div class="plan-note bad">${escapeHTML(data.warning)}</div>` : ''}
    ${staleTarget ? '<div class="plan-note">План получен для другого набора шардов — постройте заново.</div>' : ''}
    ${data.groups.length > 1 || data.failed?.length ? `<div class="plan-groups">${data.groups.length > 1 ? `<b>${data.groups.length} ${plural(data.groups.length, 'вариант', 'варианта', 'вариантов')} плана:</b>` : ''}${data.groups.map((item, index) => data.groups.length > 1 ? `<button class="variant v${Math.min(index, 3)} ${item === group ? 'active' : ''}" data-plan-group="${index}" title="${escapeHTML(item.shape)}&#10;${escapeHTML(item.shards.join(', '))}">${letter(index)} · ${item.shards.length} ${plural(item.shards.length, 'шард', 'шарда', 'шардов')}${planVariantLabel(item, data.groups, data.shardCount)}</button>` : '').join('')}${data.failed?.length ? `<span class="variant v2" title="${escapeHTML(data.failed.map((item) => `${item.shard}: ${item.error}`).join('\n'))}">ошибка на ${data.failed.length} ${plural(data.failed.length, 'шарде', 'шардах', 'шардах')}</span>` : ''}</div>` : ''}
    ${(group.times || []).length > 1 ? `<div class="plan-times" title="Время выполнения по шардам">${group.times.map((item) => `<span class="${median && item.execMs > median * 2 && item.execMs > 5 ? 'slow' : ''}" title="${escapeHTML(item.shard)} · ${planMs(item.execMs)}"><i style="height:${Math.max(8, item.execMs / slowest * 100).toFixed(0)}%"></i><small>${escapeHTML(item.shard)}</small></span>`).join('')}</div>` : ''}
    <div class="plan-body">
      <div class="plan-tree" role="tree">
        <div class="plan-tree-head"><span>Узел${data.groups.length > 1 || data.shardCount > 1 ? ` · шард ${escapeHTML(group.representative)}` : ''}</span><span></span><span>Строки</span><span>${data.analyzed ? 'Своё время' : 'Стоимость'}</span><span>Доля</span></div>
        ${nodes.map(row).join('')}
        ${group.mainProblem ? `<div class="plan-main">${data.analyzed ? 'Главный потребитель' : 'Наибольшая собственная стоимость'}: <b>${escapeHTML(group.mainProblem)}</b></div>` : ''}
      </div>
      <aside class="plan-side">
        ${plan.comparison ? comparisonHTML(plan.comparison, plan) : ''}
        ${detail}
        <h4>${group.findings.length ? `Что улучшить · ${group.findings.length}` : 'Что улучшить'}</h4>
        ${ordered.length ? ordered.map(({ item, index }) => finding(item, index)).join('') : `<div class="plan-empty">${data.analyzed ? 'Правила не нашли проблем в этом плане.' : 'По оценочному плану проблем не видно. Большинство правил работает только с фактическими числами — запустите ANALYZE.'}</div>`}
        ${group.notEvaluated?.length ? `<details class="plan-skipped"><summary>Не проверено правил: ${group.notEvaluated.length}</summary><ul>${group.notEvaluated.map((line) => `<li>${escapeHTML(line)}</li>`).join('')}</ul></details>` : ''}
      </aside>
    </div>`
  const rerender = () => { if (activeTab()?.plan === plan && state.resultPanel === 'plan') renderPlan(container, plan) }
  container.querySelectorAll('[data-plan-node]').forEach((button) => button.addEventListener('click', () => { const id = Number(button.dataset.planNode); plan.node = plan.node === id ? null : id; rerender() }))
  container.querySelectorAll('[data-plan-label]').forEach((button) => button.addEventListener('click', () => {
    plan.node = nodes.find(({ node }) => node.label === button.dataset.planLabel)?.node.id ?? null
    rerender()
    container.querySelector('.plan-node.selected')?.scrollIntoView({ block: 'nearest' })
  }))
  container.querySelectorAll('[data-plan-group]').forEach((button) => button.addEventListener('click', () => { plan.group = Number(button.dataset.planGroup); plan.node = null; plan.comparison = null; plan.saved = ''; rerender() }))
  container.querySelectorAll('[data-plan-run]').forEach((button) => button.addEventListener('click', () => explainCurrent(button.dataset.planRun)))
  container.querySelectorAll('[data-migrate-action]').forEach((button) => button.addEventListener('click', () => {
    const [index, at] = button.dataset.migrateAction.split(':').map(Number)
    const finding = group.findings[index]
    const statement = actionStatement(finding.actions[at])
    const relation = (finding.node.match(/ on ([\w.]+)/) || [])[1] || 'plan'
    openInMigration(`-- ${finding.title}\n-- Подсказка из плана запроса Terox. Проверьте и при необходимости допишите перед dry-run.\n${statement}\n`, `${relation.replace(/[^\w.-]+/g, '_')}_fix.sql`)
  }))
  container.querySelector('[data-baseline-save]')?.addEventListener('click', () => saveBaseline(plan, group, data, rerender))
  container.querySelector('[data-baseline-compare]')?.addEventListener('click', (event) => pickBaseline(event.currentTarget, plan, group, rerender))
  container.querySelector('[data-close-comparison]')?.addEventListener('click', () => { plan.comparison = null; rerender() })
  container.querySelectorAll('[data-copy-action]').forEach((button) => button.addEventListener('click', () => {
    const [index, at] = button.dataset.copyAction.split(':').map(Number)
    navigator.clipboard.writeText(group.findings[index].actions[at]).catch(() => {})
  }))
}

const STATEMENT = /^\s*((?:CREATE|DROP|ALTER|ANALYZE|VACUUM|REINDEX|COMMENT)\b[\s\S]*)$/im

// The SQL part of a suggested action ("…:\n  CREATE INDEX …"), if any.
function actionStatement(action) {
  const lines = String(action).split('\n')
  const at = lines.findIndex((line) => STATEMENT.test(line))
  if (at < 0) return ''
  return lines.slice(at).join('\n').trim()
}

// Suggestions often contain placeholders the operator must fill in.
function actionIsTemplate(action) {
  return /\.\.\.|…|<[a-z_]+>|\bcol(?:_[a-z])?\b/i.test(actionStatement(action))
}

function sameSQL(a, b) {
  return a === b
}

function planVariantLabel(item, groups, total) {
  if (item.shards.length * 2 > total) return ' · большинство'
  if (!groups.some(group => group.shards.length * 2 > total)) return ''
  return item.shards.length <= 3 ? ' · выброс: ' + escapeHTML(item.shards.join(', ')) : ' · выброс'
}

async function saveBaseline(plan, group, data, rerender) {
  const suggested = (group.tree.relation || 'plan').replace(/[^\w.-]+/g, '_')
  const name = await askText({ title: 'Сохранить эталон плана', text: 'Эталон хранится в ~/.config/terox/plans и доступен в CLI: \\explain compare <имя>', value: suggested, placeholder: 'Например, items_by_status' })
  if (!name) return
  const req = { name, sql: plan.sql, planJson: group.planJson, service: plan.origin?.service || '', storage: plan.origin?.storage || '', target: group.representative, serverVersion: data.serverVersion, overwrite: false }
  try { await SavePlanBaseline(req) } catch (error) {
    if (!/already exists/.test(errorMessage(error))) { await showModal({ title: 'Эталон не сохранён', text: humanError(error), confirmLabel: 'Закрыть' }); return }
    if (!await showModal({ title: `Эталон «${name}» уже есть`, text: 'Заменить его этим планом?', confirmLabel: 'Заменить', danger: true })) return
    try { await SavePlanBaseline({ ...req, overwrite: true }) } catch (again) { await showModal({ title: 'Эталон не сохранён', text: humanError(again), confirmLabel: 'Закрыть' }); return }
  }
  plan.notice = ''
  plan.saved = name
  rerender()
}

async function pickBaseline(anchor, plan, group, rerender) {
  const selected = plan.group
  let list
  try { list = await PlanBaselines() } catch (error) { await showModal({ title: 'Эталоны недоступны', text: humanError(error), confirmLabel: 'Закрыть' }); return }
  if (plan.group !== selected) return
  if (!list?.length) { await showModal({ title: 'Эталонов пока нет', text: 'Сохраните план кнопкой «Эталон» — например, до создания индекса, — а потом сравните с новым.', confirmLabel: 'Понятно' }); return }
  const rect = anchor.getBoundingClientRect()
  const ordered = [...list].sort((a, b) => Number(sameSQL(b.sql, plan.sql)) - Number(sameSQL(a.sql, plan.sql)))
  showContextMenu(rect.left, rect.bottom + 4, 'Сравнить с эталоном', ordered.map((item) => ({
    label: `${item.name}${sameSQL(item.sql, plan.sql) ? ' · тот же запрос' : ''}${item.savedAt ? ` · ${item.savedAt}` : ''}`,
    run: async () => {
      try {
        const comparison = await ComparePlanBaseline(item.name, group.planJson)
        if (plan.group !== selected) return
        plan.comparison = comparison
      } catch (error) {
        await showModal({ title: 'Сравнение не выполнено', text: humanError(error), confirmLabel: 'Закрыть' }); return
      }
      plan.comparison.sameSql = sameSQL(plan.comparison.baseline.sql, plan.sql)
      rerender()
    },
  })))
}

function comparisonHTML(cmp, plan) {
  const before = cmp.before, after = cmp.after
  const measured = before.analyzed && after.analyzed
  const delta = (a, b, lowerIsBetter = true) => {
    if (!a && !b) return ''
    if (!a) return '<em class="worse">новое</em>'
    const change = (b - a) / a
    if (Math.abs(change) < 0.05) return '<em>≈</em>'
    const good = lowerIsBetter ? change < 0 : change > 0
    const factor = change < 0 ? `в ${(a / Math.max(b, 1e-9)).toFixed(a / Math.max(b, 1e-9) >= 10 ? 0 : 1)} раз меньше` : `+${Math.round(change * 100)}%`
    return `<em class="${good ? 'better' : 'worse'}">${factor}</em>`
  }
  const row = (label, a, b, format) => `<tr><td>${label}</td><td>${format(a)}</td><td>${format(b)}</td><td>${delta(a, b)}</td></tr>`
  const env = cmp.baseline.target && plan.origin && (cmp.baseline.storage !== plan.origin.storage || cmp.baseline.service !== plan.origin.service)
  return `<section class="plan-compare">
    <header><h4>Сравнение с «${escapeHTML(cmp.baseline.name)}»</h4><button class="icon-button" data-close-comparison aria-label="Закрыть сравнение">${icon('close')}</button></header>
    ${!cmp.sameSql ? '<div class="plan-note">Эталон снят для другого текста запроса — сравнение может быть бессмысленным.</div>' : ''}
    ${before.analyzed !== after.analyzed ? '<div class="plan-note">Один план оценочный, другой измеренный — сравнивайте стоимость, а не время.</div>' : ''}
    ${env ? `<div class="plan-note">Эталон снят на ${escapeHTML(cmp.baseline.service)}/${escapeHTML(cmp.baseline.storage)} — различия могут быть из-за окружения.</div>` : ''}
    <table><thead><tr><th></th><th>было</th><th>стало</th><th></th></tr></thead><tbody>
      ${row('Стоимость', before.cost, after.cost, planNumber)}
      ${measured ? row('Время', before.executionMs, after.executionMs, planMs) : ''}
      ${measured ? row('Прочитано строк', before.rowsProcessed, after.rowsProcessed, planNumber) : ''}
      ${before.diskReadMb || after.diskReadMb ? row('С диска, MB', before.diskReadMb, after.diskReadMb, (v) => v.toFixed(1)) : ''}
      ${row('Находок', before.findings, after.findings, String)}
    </tbody></table>
    ${cmp.accessChanges.length ? `<p><small>Доступ к таблицам</small></p><ul>${cmp.accessChanges.map((line) => `<li>${escapeHTML(line)}</li>`).join('')}</ul>` : '<p class="plan-muted">Пути доступа к таблицам не изменились.</p>'}
    ${cmp.resolved.length ? `<p><small>Ушли проблемы</small></p><ul class="better">${cmp.resolved.map((line) => `<li>${escapeHTML(line)}</li>`).join('')}</ul>` : ''}
    ${cmp.introduced.length ? `<p><small>Появились проблемы</small></p><ul class="worse">${cmp.introduced.map((line) => `<li>${escapeHTML(line)}</li>`).join('')}</ul>` : ''}
  </section>`
}

export { STATEMENT, actionIsTemplate, actionStatement, comparisonHTML, explainCurrent, pickBaseline, planMs, planNumber, renderPlan, sameSQL, saveBaseline }
