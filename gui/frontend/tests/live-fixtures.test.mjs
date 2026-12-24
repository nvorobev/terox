// These tests render what a real PostgreSQL returned through the Go core.
// Regenerate the fixtures with:
//   TEROX_GUI_FIXTURES=$PWD/gui/frontend/tests/fixtures TEROX_GUI_LIVE=1 go test -run TestLiveGUI ./internal/guiapp/
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { join } from 'node:path'
import { compareShards } from '../src/shard-compare.js'
import { appSource } from './app-source.mjs'

const source = appSource
const extract = (name) => {
  const start = source.search(new RegExp(`^(?:async )?function ${name}\\(`, 'm'))
  assert.notEqual(start, -1, name)
  const lineEnd = source.indexOf('\n', start)
  return source.slice(start, lineEnd).endsWith('}') ? source.slice(start, lineEnd) : source.slice(start, source.indexOf('\n}', start) + 2)
}
const fixture = (name) => JSON.parse(readFileSync(process.env.TEROX_GUI_FIXTURES ? join(process.env.TEROX_GUI_FIXTURES, name) : new URL(`./fixtures/${name}`, import.meta.url), 'utf8'))
const escapeHTML = (value) => String(value ?? '').replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;')
const shards = [0, 1, 2].map((position) => ({ position, label: `gui_shard_${position}`, database: `gui_shard_${position}` }))
const target = { service: 'gui_fixture', storage: 'local', selector: 'all' }

function planHTML(plan) {
  const context = vm.createContext({ state: { ...target }, escapeHTML, icon: () => '<svg></svg>', explainCurrent() {}, navigator: {} })
  const statement = source.slice(source.indexOf('const STATEMENT'), source.indexOf('\n', source.indexOf('const STATEMENT')))
  vm.runInContext([statement, ...['plural', 'planNumber', 'planMs', 'planVariantLabel', 'renderPlan', 'actionStatement', 'actionIsTemplate'].map(extract)].join('\n'), context)
  const container = { innerHTML: '', querySelectorAll: () => [], querySelector: () => null }
  context.renderPlan(container, plan)
  return container.innerHTML
}

test('an estimated plan shows the majority tree and offers the outlier shard', () => {
  const data = fixture('plan-estimate.json')
  const html = planHTML({ data, origin: target, group: 0, node: null })
  assert.match(html, /Оценочный план/)
  assert.match(html, /<b>Seq Scan<\/b><em>public\.gui_big<\/em>/)
  assert.match(html, /2 варианта плана/)
  assert.match(html, /выброс: gui_shard_2/)
  const outlier = planHTML({ data, origin: target, group: 1, node: null })
  assert.match(outlier, /Bitmap Heap Scan/)
  assert.match(outlier, /class="index">gui_big_grp/)
})

test('a measured plan marks the problem node and explains what to do', () => {
  const data = fixture('plan-analyze.json')
  const group = data.groups[0]
  const finding = group.findings.find((item) => item.node === group.tree.label)
  assert.ok(finding, 'the rule engine points at the scan node')
  const html = planHTML({ data, origin: target, group: 0, node: group.tree.id })
  assert.match(html, /Фактический · ANALYZE/)
  assert.match(html, /class="plan-node warning selected"/)
  assert.ok(html.includes(escapeHTML(finding.title)))
  assert.ok(html.includes(escapeHTML(finding.actions[0])), 'the suggested action is shown')
  assert.match(html, /data-migrate-action="\d+:0"[^>]*>.*черновик/, 'an index template opens as a migration draft, not as a ready statement')
  assert.match(html, /Отброшено фильтром/)
  assert.match(html, /class="plan-times"/, 'per-shard timings of an all-shard ANALYZE')
})

test('a join plan renders every node with its share and row misestimates', () => {
  const data = fixture('plan-join.json')
  const html = planHTML({ data, origin: target, group: 0, node: null })
  for (const type of ['Limit', 'Sort', 'Aggregate', 'Hash Join', 'Seq Scan', 'Hash']) assert.ok(html.includes(`<b>${type}</b>`), type)
  assert.match(html, /plan-badge estimate[^>]*>↓×1020/)
  // Node times depend on the execution, not just the shape of the join.
  const nodes = node => [node, ...(node.children || []).flatMap(nodes)]
  const group = data.groups[0]
  const slowest = nodes(group.tree).reduce((a, b) => b.selfMs > a.selfMs ? b : a)
  assert.ok(group.mainProblem.startsWith(`${slowest.label}  (`), group.mainProblem)
  assert.ok(html.includes(`Главный потребитель: <b>${escapeHTML(group.mainProblem)}</b>`))
  assert.match(html, /Planner overestimated rows/)
})

test('a plan built for another target is flagged as stale', () => {
  const html = planHTML({ data: fixture('plan-estimate.json'), origin: { ...target, selector: '0' }, group: 0, node: null })
  assert.match(html, /для другого набора шардов/)
})

test('a real merged count result is compared and summed across shards', () => {
  const result = fixture('result-count.json')
  const comparison = compareShards(result.columns, result.rows, result.shards)
  assert.equal(comparison.singleRow, true)
  assert.equal(comparison.variants.length, 1)
  assert.deepEqual(comparison.totals, ['180000', '180000'])
})

test('row actions on a real activity table target the shard of the row, and only on its own cluster', () => {
  const activity = fixture('tool-activity.json')
  const block = activity.blocks.find((item) => item.kind === 'table')
  const row = block.rows.find((item) => item[0].startsWith('gui_shard_1'))
  assert.ok(row, 'the fixture has a row from the second shard')
  const signals = []
  const context = vm.createContext({
    state: { ...target, shards, selectedPositions: new Set([0, 1, 2]) },
    toggleShard() {}, navigator: { clipboard: { writeText: async () => {} } },
    signalBackendOn: (shard, pid, terminate) => signals.push([shard.label, pid, terminate]),
  })
  vm.runInContext(['shardByLabel', 'blockRowActions', 'blocksOriginShard', 'parseSelector'].map(extract).join('\n'), context)

  const own = Object.assign([block], { origin: target })
  const actions = context.blockRowActions(block, row, context.blocksOriginShard(own))
  const cancel = actions.find((item) => item.label.startsWith('Отменить запрос'))
  assert.ok(cancel, 'cancel is offered')
  cancel.run()
  assert.equal(JSON.stringify(signals), JSON.stringify([['gui_shard_1', Number(row[1]), false]]))

  const foreign = Object.assign([block], { origin: { ...target, storage: 'other' } })
  const labels = context.blockRowActions(block, row, context.blocksOriginShard(foreign)).map((item) => item.label)
  assert.equal(labels.join('|'), 'Копировать строку', 'no PID or shard action after the cluster changed')
})

test('auto refresh is offered only for light diagnostics, never for doctor or find', () => {
  const context = vm.createContext({ state: { toolRefresh: { seconds: 0, timer: null }, lastTool: null }, setInterval: () => 1, clearInterval() {}, refreshTool() {} })
  const start = source.indexOf('const REFRESHABLE_TOOLS')
  vm.runInContext(source.slice(start, source.indexOf('\n', start)) + '\n' + ['toolName', 'canRefreshTool', 'setToolRefresh'].map(extract).join('\n'), context)
  for (const [command, allowed] of [['\\activity --all', true], ['\\statements snapshot', false], ['\\workload   snapshot', false], ['\\statements 10', true], ['\\locks', true], ['\\doctor --all', false], ['\\find items.items id=1', false], ['\\diff public.t', false]]) {
    context.state.lastTool = { req: { command } }
    context.setToolRefresh(5)
    assert.equal(Boolean(context.state.toolRefresh.timer), allowed, command)
  }
})

test('rows streamed by real shards are shown before the merged result arrives', async () => {
  const { gridHTML } = await import('../src/result-grid.js')
  const { prepareGridView } = await import('../src/grid-model.js')
  const events = fixture('result-stream.json')
  const operation = { progress: { total: 3 }, partial: [] }
  const card = { innerHTML: '' }
  const context = vm.createContext({ state: {}, escapeHTML, prepareGridView, gridHTML, bindGrid() {}, openCellValue() {}, renderResult() {} })
  const constants = ['const LIVE_ROW_LIMIT'].map((name) => source.slice(source.indexOf(name), source.indexOf('\n', source.indexOf(name)))).join('\n')
  vm.runInContext(`${constants}\n${extract('renderLive')}`, context)

  operation.partial.push({ ...events[0].status, columns: events[0].columns, rows: events[0].rows })
  context.renderLive(card, operation)
  assert.match(card.innerHTML, /ответили 1 из 3/)
  assert.match(card.innerHTML, /<i class="pending"><\/i><i class="pending"><\/i>/)
  assert.ok(card.innerHTML.includes(`>${events[0].status.label}</td>`), 'rows carry the shard label')

  for (const event of events.slice(1)) operation.partial.push({ ...event.status, columns: event.columns, rows: event.rows })
  context.renderLive(card, operation)
  assert.match(card.innerHTML, /ответили 3 из 3/)
  const streamed = events.reduce((sum, event) => sum + event.rows.length, 0)
  assert.match(card.innerHTML, new RegExp(`Данные <span>${streamed}</span>`))
})

test('a table definition that differs on one shard is shown as a diff against the majority', async () => {
  const { lineDiff } = await import('../src/line-diff.js')
  const ddl = fixture('table-ddl.json')
  const container = { innerHTML: '', querySelector: () => null }
  const context = vm.createContext({
    state: { ...target, selectedPositions: new Set([0, 1, 2]) }, escapeHTML, lineDiff, icon: () => '', plural: (n, one, few, many) => many,
    humanError: (error) => String(error), errorHTML: (error) => String(error), TableDDL: async () => ddl,
  })
  vm.runInContext(extract('showDDL'), context)
  await context.showDDL(container, 'public', 'gui_orders', true)
  assert.match(container.innerHTML, /Определение различается: 2/)
  assert.match(container.innerHTML, /<h4>gui_shard_1<\/h4>/)
  assert.match(container.innerHTML, /class="added">\+ CREATE INDEX gui_orders_amount/)
})

test('migration mode names every stage and its shards before anything runs', () => {
  const context = vm.createContext({
    state: { ...target, selectedPositions: new Set([0, 1, 2]) }, escapeHTML,
    selectedStorage: () => ({ prod: true, count: 3 }),
  })
  vm.runInContext(`${extract('plural')}\n${extract('nextMigrationName')}\n${extract('stagesHTML')}`, context)
  const html = context.stagesHTML({ canary: true, reapply: false, stages: { stages: [['gui_shard_0'], ['gui_shard_1'], ['gui_shard_2']], applied: ['gui_shard_0'], skipped: [] } })
  assert.match(html, /gui_fixture\/local · PROD · 3 шарда</)
  assert.match(html, /<b>1<\/b>canary · gui_shard_0/)
  assert.match(html, /<b>3<\/b>gui_shard_2/)
  assert.match(html, /уже применено на 1 — будут пропущены/)
  const again = context.stagesHTML({ canary: false, reapply: true, stages: { stages: [['gui_shard_0', 'gui_shard_1', 'gui_shard_2']], applied: ['gui_shard_0'], skipped: [] } })
  assert.match(again, /class="stage-warn"[^>]*>Повторно на 1 шарде, где уже применено/)
  const changed = context.stagesHTML({ name: 'add_version.sql', canary: true, reapply: false, stages: { stages: [], applied: ['gui_shard_0'], skipped: [], changed: true } })
  assert.match(changed, /дайте новое имя \(например, «add_version_v2\.sql»\)/)
  assert.match(context.stagesHTML({ canary: true }), /считаю этапы/)
})

test('a table tab builds a bounded, quoted read and refuses a second statement in its filter', async () => {
  const { splitStatements } = await import('../src/sql-split.js')
  const ran = []
  const tab = { table: { schema: 'pub"lic', name: 'gui_orders', where: 'amount > 10', order: { column: 'customer_id', desc: true }, limit: 100 } }
  const context = vm.createContext({ splitStatements, scheduleWorkspaceSave() {}, activeTab: () => tab, runSingle: (sql) => ran.push(sql), renderResult() {}, state: {}, qualifiedIdentifier: (schema, relation) => [schema, relation].map((part) => `"${part.replaceAll('"', '""')}"`).join('.') })
  const quote = source.slice(source.indexOf('const quoteIdent'), source.indexOf('\n', source.indexOf('const quoteIdent')))
  vm.runInContext(`${quote}\n${extract('tableSQL')}\n${extract('runTableQuery')}`, context)
  context.runTableQuery(tab)
  assert.deepEqual(ran, ['SELECT * FROM "pub""lic"."gui_orders" WHERE amount > 10 ORDER BY "customer_id" DESC NULLS LAST LIMIT 100'])
  tab.table.where = '1=1; delete from gui_orders'
  context.runTableQuery(tab)
  assert.equal(ran.length, 1, 'nothing ran')
  assert.match(tab.error, /«;»/)
})

test('equal plan groups are alternatives, not a majority and outlier', () => {
  const data = fixture('plan-estimate.json')
  data.shardCount = 2
  data.groups[0].shards = data.groups[0].shards.slice(0, 1)
  const html = planHTML({ data, origin: target, group: 0, node: null })
  assert.match(html, /2 варианта плана/)
  assert.doesNotMatch(html, / · большинство| · выброс/)
})

test('late tool refresh cannot overwrite the next result or disable its timer', async () => {
  for (const change of ['tool', 'selector', 'off', 'epoch', 'tab']) {
    for (const fail of [true, false]) {
      const req = { ...target, command: '\\activity' }
      const state = { ...target, page: 'tools', lastTool: { req }, toolRefresh: { seconds: 5, timer: 1 }, toolResult: 'current', toolError: '', configEpoch: 1, activeTabId: 'old' }
      let complete
      const context = vm.createContext({
        state, blockViews: new WeakMap(), toBlocks: () => [], renderBlocks() {}, renderContent() {},
        document: { querySelector: () => null }, errorMessage: () => 'stale',
        setToolRefresh: seconds => { state.toolRefresh.seconds = seconds },
        RunTool: () => new Promise((resolve, reject) => { complete = () => fail ? reject(Error('stale')) : resolve({ text: 'stale' }) }),
      })
      vm.runInContext(extract('refreshTool'), context)
      const pending = context.refreshTool()
      if (change === 'tool') state.lastTool = { req: { ...req, command: '\\locks' } }
      if (change === 'selector') state.selector = '1'
      if (change === 'off') state.toolRefresh.timer = null
      if (change === 'epoch') state.configEpoch++
      if (change === 'tab') state.activeTabId = 'new'
      complete()
      await pending
      assert.equal(state.toolError, '', change)
      assert.equal(state.toolResult, 'current', change)
      assert.equal(state.toolRefresh.seconds, 5, change)
      assert.equal(state.toolRefresh.busy, false)
    }
  }
})

test('small estimated node cost and Russian row count remain readable', () => {
  const data = fixture('plan-estimate.json')
  const node = data.groups[0].tree
  for (const [planRows, noun] of [[1,'строка'],[2,'строки'],[11,'строк']]) {
    Object.assign(node, { planRows, selfCost: 0.38 })
    const html = planHTML({ data, origin: target, group: 0, node: null })
    assert.ok(html.includes('cost 0.38'))
    assert.ok(html.includes('<small>' + noun + ', оценка</small>'))
  }
})
