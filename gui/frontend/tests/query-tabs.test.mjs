import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { setImmediate as nextTurn } from 'node:timers/promises'
import { formatSQLRange } from '../src/sql-format.js'
import { displaySelector, connectionHeight, filterShards, changeVisibleShards, updateShardSelection } from '../src/shard-selection.js'
import { appSource } from './app-source.mjs'

const source = appSource
const functionNames = ['request', 'activeTab', 'operationOf', 'nextTabTitle', 'addQueryTab', 'openSQLTab', 'activateQueryTab', 'restoreResultView', 'closeQueryTab', 'restoreClosedTab', 'runQuery', 'cancelQuery', 'runTool', 'syncActiveTabContext', 'selectTarget', 'compactPositions', 'reload', 'chooseInitialTarget', 'exportResult', 'renderLive', 'showDDL', 'comparisonBadge', 'compareHTML', 'executionTarget', 'runSingle', 'runMany', 'syncWriteLeases', 'updateLegacySet', 'resolveSetConflict', 'parseSelector', 'migrationBatch', 'migrationRequest', 'sameMigration', 'previewMigration', 'applyMigration', 'tabMigration', 'migrationSQL', 'nextMigrationName', 'changedTextError', 'migrationError']

// Exercise the application functions without mounting CodeMirror or connecting to Wails.
function extractFunction(name) {
  const start = source.search(new RegExp(`^(?:async )?function ${name}\\(`, 'm'))
  assert.notEqual(start, -1, `Missing application function: ${name}`)
  const firstLineEnd = source.indexOf('\n', start)
  if (source.slice(start, firstLineEnd).endsWith('}')) return source.slice(start, firstLineEnd)
  const end = source.indexOf('\n}', start)
  assert.notEqual(end, -1, `Missing function end: ${name}`)
  return source.slice(start, end + 2)
}

function deferred() {
  let resolve, reject
  const promise = new Promise((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function harness(overrides = {}) {
  const previousResult = { rows: [['previous result']] }
  const first = { id: 1, title: 'SQL 1', service: 'items', storage: 'prod_demo', selector: '2', positions: [2], writeMode: true, response: null, error: '' }
  const second = { id: 2, title: 'Other query', service: 'archive', storage: 'stage', selector: '3', positions: [3], writeMode: false, response: previousResult, error: '' }
  const state = {
    tabs: [first, second], closedTabs: [], nextTabId: 3, activeTabId: 1, service: first.service,
    storage: first.storage, selector: first.selector, selectedPositions: new Set(first.positions),
    shards: [{ position: 1, label: 'shard_1' }, { position: 2, label: 'shard_2' }, { position: 3, label: 'shard_3' }], writeMode: true,
    response: null, error: '', operations: new Map(), leases: new Set(['items/prod_demo']), toolRefresh: { seconds: 0 }, boot: {}, page: 'query',
    migrationOptions: { canary: true, resume: false, batch: 8, force: false },
  }
  const calls = { execute: [], plans: [], results: 0, cancel: 0, leases: [] }
  const context = vm.createContext({
    state, displaySelector,
    editors: { sql: { state: { selection: { main: { empty: true } }, doc: { toString: () => 'select 42;' } } } },
    document: { querySelectorAll: () => [], querySelector: () => null },
    performance: { now: () => 10 },
    setTimeout, clearInterval,
    renderSidebar() {}, renderContext() {}, renderTargetSummary() {}, renderContent() {}, renderRunning() {},
    scheduleWorkspaceSave() {}, renderResult() { calls.results++ },
    renderMigrationResult() {},
    warmCatalog() {}, invalidateCatalog() {},
    stopWatch() { state.watchTabId = 0 },
    syncSelectorFromTree() { state.selector = [...state.selectedPositions].join(',') },
    errorMessage: error => error.message || String(error),
    queryTitle: sql => sql,
    stripANSI: text => text,
    toBlocks: (blocks, text) => blocks || [{ kind: 'text', text }],
    setToolRefresh() {},
    loadShardSets() {},
    humanError: error => error.message || String(error),
    plural: (n, one, few, many) => many,
    maybeNotify: (...args) => { calls.notified = (calls.notified || []).concat([args]) },
    loadStages() {},
    MigrationStages: async () => ({ ...first.migration.stages, planToken: "test-plan" }),
    bindParams: async (sql) => sql,
    EnableWrite: async (service, storage) => { calls.leases.push(['enable', `${service}/${storage}`]) },
    DisableWrite: async (service, storage) => { calls.leases.push(['disable', `${service}/${storage}`]) },
    Shards: async () => [{ position: 1 }, { position: 2 }, { position: 3 }],
    PlanQuery: async req => { calls.plans.push(req); return { isWrite: false } },
    Execute: async req => { calls.execute.push(req); return { rows: [[42]] } },
    CancelQuery: async () => { calls.cancel++; return true },
    ImpactPreview: async () => 'preview',
    confirmWrite: async () => 'confirmed',
    ...overrides,
  })
  const titleRule = source.slice(source.indexOf('const DEFAULT_TAB_TITLE'), source.indexOf('\n', source.indexOf('const DEFAULT_TAB_TITLE')))
  vm.runInContext([titleRule, ...functionNames.map(extractFunction)].join('\n'), context)
  return { context, state, first, second, previousResult, calls }
}

test('closing the active tab restores the remaining tab target, selection and write mode', async () => {
  const { context, state, first, second, previousResult } = harness()
  // Close a write-enabled production tab and return to a read-only tab on another service.
  state.tabs = [second, first]
  context.closeQueryTab(first.id)
  await nextTurn()

  assert.equal(state.activeTabId, second.id)
  assert.equal(state.service, second.service)
  assert.equal(state.storage, second.storage)
  assert.equal(state.selector, '3')
  assert.deepEqual([...state.selectedPositions], [3])
  assert.equal(state.writeMode, false)
  assert.equal(state.response, previousResult)
  assert.equal(state.tabs.length, 1)
})

test('switching between tabs on a target whose shard list is still loading restores the active tab shards', async () => {
  const pending = deferred()
  let loads = 0
  const shards = [{ position: 1 }, { position: 2 }, { position: 3 }]
  const { context, state, second } = harness({ Shards: () => ++loads === 1 ? pending.promise : Promise.resolve(shards) })
  const third = { ...second, id: 3, title: 'Same target', selector: '1', positions: [1], response: null }
  state.tabs.push(third)
  const firstSwitch = context.activateQueryTab(second.id)
  assert.equal(state.shards.length, 0)
  await context.activateQueryTab(third.id)
  assert.equal(loads, 2)
  assert.equal(state.shards, shards)
  assert.deepEqual([...state.selectedPositions], [1])
  pending.resolve([{ position: 99 }])
  await firstSwitch
  assert.equal(state.activeTabId, third.id)
  assert.equal(state.shards, shards, 'late response for the previous tab must not replace active shards')
  assert.deepEqual([...state.selectedPositions], [1])
})

for (const action of ['addQueryTab', 'openSQLTab']) {
  test(`${action} opens a read-only tab even when the previous tab permits writes`, () => {
    const { context, state, first } = harness()
    const oldResponse = { rows: [['keep me']] }
    state.response = oldResponse
    context[action]('select 7;', 'From history')

    const created = context.activeTab()
    assert.notEqual(created.id, first.id)
    assert.equal(created.writeMode, false)
    assert.equal(state.writeMode, false)
    assert.equal(created.service, first.service)
    assert.equal(created.storage, first.storage)
    assert.deepEqual(Array.from(created.positions), first.positions)
    assert.equal(first.response, oldResponse)
    assert.equal(state.response, null)
  })
}

test('switching tabs while planning cannot redirect execution or replace the other tab result', async () => {
  const planning = deferred()
  const executing = deferred()
  const requests = []
  const { context, state, first, second, previousResult, calls } = harness({
    PlanQuery: () => planning.promise,
    Execute: req => { requests.push(req); return executing.promise },
  })
  const running = context.runQuery()
  await context.activateQueryTab(second.id)
  planning.resolve({ isWrite: false })
  await nextTurn()

  assert.equal(requests.length, 1)
  assert.equal(requests[0].service, first.service)
  assert.equal(requests[0].storage, first.storage)
  assert.equal(requests[0].selector, '2')
  assert.equal(requests[0].writeMode, true)
  assert.equal(requests[0].sql, 'select 42;')

  const result = { rows: [[42]] }
  executing.resolve(result)
  await running

  assert.equal(first.response, result)
  assert.equal(second.response, previousResult)
  assert.equal(state.response, previousResult)
  assert.equal(state.activeTabId, second.id)
  assert.equal(state.operations.size, 0)
  assert.equal(calls.results, 1, 'only the initial loading state renders; background completion must not render into the current tab')
  await context.activateQueryTab(first.id)
  assert.equal(state.response, result, 'returning to the origin shows its completed result')
})

test('write impact and execution use the original target after switching during planning', async () => {
  const planning = deferred()
  const requests = []
  const { context, state, first, second } = harness({
    PlanQuery: () => planning.promise,
    ImpactPreview: async req => { requests.push(['impact', req]); return 'preview' },
    Execute: async req => { requests.push(['execute', req]); return { rows: [] } },
  })
  state.boot.impact = true
  const running = context.runQuery()
  await context.activateQueryTab(second.id)
  planning.resolve({ isWrite: true })
  await running

  assert.deepEqual(requests.map(([operation]) => operation), ['impact', 'execute'])
  for (const [, req] of requests) {
    assert.equal(req.service, first.service)
    assert.equal(req.storage, first.storage)
    assert.equal(req.selector, '2')
    assert.equal(req.writeMode, true)
  }
  assert.equal(requests[1][1].confirmation, 'confirmed')
})

test('an execution error belongs to the originating tab after a tab switch', async () => {
  const execution = deferred()
  const { context, state, first, second, previousResult } = harness({ Execute: () => execution.promise })
  const running = context.runQuery()
  await nextTurn()
  await context.activateQueryTab(second.id)
  execution.reject(new Error('statement timeout'))
  await running

  assert.equal(first.error, 'statement timeout')
  assert.equal(first.response, null)
  assert.equal(second.error, '')
  assert.equal(state.error, '')
  assert.equal(state.response, previousResult)
})

test('an empty shard selection never reaches query planning or execution', async () => {
  const { context, state, calls } = harness()
  state.selectedPositions.clear()
  state.selector = ''
  await context.runQuery()

  assert.equal(calls.plans.length, 0)
  assert.equal(calls.execute.length, 0)
  assert.equal(state.operations.size, 0)
})

test('result filters and selected panels stay with their SQL tab', async () => {
  const { context, state, first, second } = harness()
  state.resultFilter = 'failed'
  state.resultFilterInvert = true
  state.resultPanel = 'shards'
  await context.activateQueryTab(second.id)
  assert.equal(state.resultFilter, '')
  assert.equal(state.resultFilterInvert, false)
  assert.equal(state.resultPanel, 'rows')
  await context.activateQueryTab(first.id)
  assert.equal(state.resultFilter, 'failed')
  assert.equal(state.resultFilterInvert, true)
  assert.equal(state.resultPanel, 'shards')
})

test('a closed draft can be restored with its SQL, result and original target', async () => {
  const { context, state, first } = harness()
  first.sql = 'select an_unsaved_draft;'
  state.response = { rows: [['keep result']] }
  context.closeQueryTab(first.id)
  await nextTurn()
  state.page = 'library'
  await context.restoreClosedTab()

  assert.equal(state.page, 'query')
  assert.equal(state.activeTabId, first.id)
  assert.equal(context.activeTab().sql, 'select an_unsaved_draft;')
  assert.equal(state.service, first.service)
  assert.equal(state.storage, first.storage)
  assert.deepEqual([...state.selectedPositions], [2])
  assert.equal(state.response.rows[0][0], 'keep result')
  assert.equal(state.closedTabs.length, 0)
})

test('the tab owning a running query cannot be closed', () => {
  const { context, state, first } = harness()
  state.operations.set(first.id, { kind: 'query', tabId: first.id })
  context.closeQueryTab(first.id)

  assert.equal(state.tabs.length, 2)
  assert.equal(state.activeTabId, first.id)
  assert.equal(state.closedTabs.length, 0)
})

test('closed-tab recovery retains the ten most recent drafts', () => {
  const { context, state } = harness()
  const drafts = Array.from({ length: 12 }, (_, n) => ({ id: n + 3, title: `Draft ${n}`, sql: `select ${n};` }))
  state.tabs.push(...drafts)
  for (const tab of drafts) context.closeQueryTab(tab.id)

  assert.equal(state.closedTabs.length, 10)
  assert.equal(state.closedTabs[0].id, 5)
  assert.equal(state.closedTabs[9].id, 14)
})

function findButton() {
  return { dataset: { runTool: 'find' }, closest: () => ({ querySelector: () => ({ value: 'items.items item_id=42' }) }) }
}

test('a late find response cannot select a shard in a different tab or storage', async () => {
  const finding = deferred()
  const { context, state, second } = harness({ RunTool: () => finding.promise })
  state.toolResult = ''
  const pending = context.runTool(findButton())
  await context.activateQueryTab(second.id)
  finding.resolve({ text: 'found on shard 1', selector: '1' })
  await pending

  assert.equal(state.service, second.service)
  assert.equal(state.storage, second.storage)
  assert.equal(state.selector, '3')
  assert.deepEqual([...state.selectedPositions], [3])
  assert.equal(state.toolResult, '')
})

test('find saves its selected shard in the original SQL tab context', async () => {
  const { context, state, first, second } = harness({ RunTool: async () => ({ text: 'found', selector: '1' }) })
  await context.runTool(findButton())

  assert.equal(first.selector, '1')
  assert.deepEqual(Array.from(first.positions), [1])
  await context.activateQueryTab(second.id)
  await context.activateQueryTab(first.id)
  assert.equal(state.selector, '1')
  assert.deepEqual([...state.selectedPositions], [1])
})

test('a stop button from another tab or the migration page cannot cancel a SQL query', async () => {
  const { context, state, first, second, calls } = harness()
  state.operations.set(first.id, { kind: 'query', tabId: first.id, phase: 'executing', cancelRequested: false, stopping: false })
  await context.cancelQuery(second.id)
  await context.cancelQuery('migration')

  assert.equal(calls.cancel, 0)
  assert.equal(state.operations.get(first.id).cancelRequested, false)
  assert.equal(state.operations.get(first.id).stopping, false)
})

test('stopping during planning prevents the query from ever reaching Execute', async () => {
  const planning = deferred()
  const { context, state, first, calls } = harness({ PlanQuery: () => planning.promise })
  const running = context.runQuery()
  await context.cancelQuery(first.id)
  planning.resolve({ isWrite: false })
  await running

  assert.equal(calls.cancel, 0, 'a query not yet executing needs no backend cancellation')
  assert.equal(calls.execute.length, 0)
  assert.equal(first.error, 'Запуск отменён')
  assert.equal(state.operations.size, 0)
  assert.equal(state.operations.size, 0)
})

test('stopping an executing query calls the backend once and keeps ownership until completion', async () => {
  const execution = deferred()
  const { context, state, first, calls } = harness({ Execute: () => execution.promise })
  const running = context.runQuery()
  await nextTurn()
  await context.cancelQuery(first.id)
  await context.cancelQuery(first.id)

  assert.equal(calls.cancel, 1)
  assert.equal(state.operations.size, 1)
  assert.equal(state.operations.get(first.id).tabId, first.id)
  assert.equal(state.operations.get(first.id).stopping, true)
  const cancelledResult = { rows: [], cancelled: true }
  execution.resolve(cancelledResult)
  await running
  assert.equal(first.response, cancelledResult)
  assert.equal(state.operations.size, 0)
  assert.equal(state.operations.size, 0)
})

test('cancellation retries when the bridge has not registered the query yet', async () => {
  let attempts = 0
  const { context, state, first } = harness({
    CancelQuery: async () => ++attempts >= 2,
    setTimeout: resolve => resolve(),
  })
  state.operations.set(first.id, { kind: 'query', tabId: first.id, phase: 'executing', cancelRequested: false, stopping: false })
  await context.cancelQuery(first.id)

  assert.equal(attempts, 2)
  assert.equal(state.operations.get(first.id).stopping, true)
  assert.equal(state.operations.get(first.id).stopError, '')
})

test('a migration stage keeps its tab target and options when another tab is opened meanwhile', async () => {
  const planning = deferred()
  const applying = deferred()
  const requests = []
  const { context, state, first, second } = harness({
    MigrationStages: req => { requests.push(['plan', req]); return planning.promise },
    showModal: async () => true,
    ApplyMigration: req => { requests.push(['apply', req]); return applying.promise },
  })
  first.migration = { on: true, name: 'add-version.sql', canary: true, batch: 4, reapply: true, stages: { stages: [['shard_2']], applied: ['shard_2'] } }
  first.sql = 'ALTER TABLE items.log ADD COLUMN version int;'
  const running = context.applyMigration()
  await context.activateQueryTab(second.id)
  planning.resolve({ stages: [['shard_2']], applied: ['shard_2'], planToken: 'revision', confirmation: 'yes', prod: true })
  await nextTurn()

  assert.equal(requests.length, 2)
  for (const [, req] of requests) {
    assert.equal(req.service, first.service)
    assert.equal(req.storage, first.storage)
    assert.equal(req.selector, '2')
    assert.equal(req.name, 'add-version.sql')
    assert.equal(req.batch, 4)
    assert.equal(req.canary, true)
    assert.equal(req.force, true, 'reapply allows a changed text')
    assert.equal(req.resume, false, 'reapply runs on already applied shards too')
    assert.equal(req.writeMode, true)
    assert.equal(req.sql, 'ALTER TABLE items.log ADD COLUMN version int;')
  }
  assert.equal(requests[1][1].confirmation, 'yes')
  assert.equal(requests[1][1].planToken, 'revision')
  assert.equal(state.operations.get(first.id)?.kind, 'migration', 'the stage belongs to its own tab')
  const result = { completed: false, applied: 1, remaining: 2 }
  applying.resolve(result)
  await running

  assert.equal(first.migration.response, result)
  assert.equal(first.migration.error, '')
  assert.equal(first.migration.reapply, false, 'the next press skips what already ran')
  assert.equal(first.migration.canary, false)
  assert.equal(state.activeTabId, second.id)
  assert.equal(state.operations.size, 0)
})

test('a blank tab that moves to another storage drops write mode, as the CLI does', async () => {
  const { context, state, first } = harness()
  state.expandedStorages = new Set(); state.expandedServices = new Set()
  first.sql = ''
  await context.selectTarget('archive', 'prod')

  assert.equal(state.activeTabId, first.id, 'the empty tab is reused')
  assert.equal(first.storage, 'prod')
  assert.equal(state.writeMode, false)
  assert.equal(first.writeMode, false)
  assert.equal(state.selectedPositions.size, 0, 'no shard is preselected on a new storage')
})

test('a tab with SQL keeps its own storage and write lease; the new storage opens read-only', async () => {
  const { context, state, first } = harness()
  state.expandedStorages = new Set(); state.expandedServices = new Set()
  first.sql = 'update items set x = 1'
  await context.selectTarget('archive', 'prod')

  assert.notEqual(state.activeTabId, first.id)
  assert.equal(first.storage, 'prod_demo')
  assert.equal(first.writeMode, true)
  assert.equal(state.writeMode, false)
  assert.equal(state.tabs.at(-1).writeMode, false)
})

test('two SQL tabs execute at the same time and stop independently', async () => {
  const executions = []
  const { context, state, first, second, calls } = harness({
    Execute: (req) => { const pending = deferred(); executions.push({ req, pending }); return pending.promise },
    CancelQuery: async (runId) => { calls.cancel++; calls.cancelled = runId; return true },
  })
  const runFirst = context.runQuery()
  await nextTurn()
  await context.activateQueryTab(second.id)
  const runSecond = context.runQuery()
  await nextTurn()

  assert.equal(executions.length, 2, 'the second tab does not wait for the first')
  assert.notEqual(executions[0].req.runId, executions[1].req.runId)
  assert.equal(executions[0].req.storage, first.storage)
  assert.equal(executions[1].req.storage, second.storage)

  await context.cancelQuery(first.id)
  assert.equal(calls.cancel, 1)
  assert.equal(calls.cancelled, executions[0].req.runId, 'only the first tab run is cancelled')

  const firstResult = { rows: [], cancelled: true }, secondResult = { rows: [[7]] }
  executions[0].pending.resolve(firstResult); executions[1].pending.resolve(secondResult)
  await Promise.all([runFirst, runSecond])
  assert.equal(first.response, firstResult)
  assert.equal(second.response, secondResult)
  assert.equal(state.response, secondResult, 'the visible tab shows its own result')
  assert.equal(state.operations.size, 0)
})

test('stopping one statement of "run all" ends the whole sequence', async () => {
  const executed = []
  const { context, first } = harness({ Execute: async (req) => { executed.push(req.sql); return { rows: [], cancelled: true } } })
  await context.runMany(['select 1', 'select 2', 'select 3'])
  assert.deepEqual(executed, ['select 1'])
  assert.equal(first.batch, null)
})

test('a second "run all" cannot start while one is between statements', async () => {
  const gate = deferred()
  let calls = 0
  const { context, first } = harness({ Execute: async () => { calls++; await gate.promise; return { rows: [[1]] } } })
  const running = context.runMany(['select 1', 'select 2'])
  await nextTurn()
  await context.runMany(['select 9'])
  gate.resolve()
  await running
  assert.equal(calls, 2, 'only the first sequence ran')
  assert.equal(first.resultSet.length, 2)
})

test('a new run switches a plan or quick panel back to the rows', async () => {
  const { context, state } = harness()
  state.resultPanel = 'plan'
  await context.runQuery()
  assert.equal(state.resultPanel, 'rows')
})

test('the core write lease is released when no tab writes to that storage any more', async () => {
  const { context, state, first, calls } = harness()
  first.sql = 'update items set x = 1'
  state.expandedStorages = new Set(); state.expandedServices = new Set()
  await context.selectTarget('archive', 'prod')
  await nextTurn()
  assert.equal(JSON.stringify(calls.leases), '[]', 'the first tab still writes to items/prod_demo')
  context.closeQueryTab(first.id)
  await nextTurn()
  assert.equal(JSON.stringify(calls.leases), JSON.stringify([['disable', 'items/prod_demo']]))
  assert.equal(state.leases.size, 0)
})

test('every tab can be closed, the last one included', () => {
  const { context, state, first, second } = harness()
  context.closeQueryTab(second.id)
  context.closeQueryTab(first.id)
  assert.equal(state.tabs.length, 0)
  assert.equal(state.activeTabId, 0)
  assert.equal(state.response, null)
  assert.equal(state.closedTabs.length, 2, 'both can still be brought back with ⌘⇧T')
})

test('a new tab is numbered after the open ones, starting again from 1 when none is open', () => {
  const { context, state, first, second } = harness()
  first.title = 'Консоль 1'
  context.addQueryTab()
  assert.equal(state.tabs.at(-1).title, 'Консоль 2')
  for (const tab of [...state.tabs]) context.closeQueryTab(tab.id)
  assert.equal(state.tabs.length, 0)
  context.addQueryTab()
  assert.equal(state.tabs[0].title, 'Консоль 1')
  assert.ok(![first.id, second.id].includes(state.tabs[0].id), 'the id stays unique so a closed tab can come back')
})

test('tabs from an older session titled "SQL n" still count as default titles', () => {
  const { context, state, first, second } = harness()
  first.title = 'SQL 4'; second.title = 'Мой отчёт'
  context.addQueryTab()
  assert.equal(state.tabs.at(-1).title, 'Консоль 5')
})

test('a changed migration text without reapply never reaches the database and offers a new name', async () => {
  const requests = []
  const { context, first } = harness({ PlanQuery: (req) => { requests.push(req); return {} }, ApplyMigration: (req) => { requests.push(req); return {} } })
  first.sql = 'ALTER TABLE items ADD COLUMN version bigint;'
  first.migration = { on: true, name: 'add_version_v2.sql', canary: true, batch: 4, reapply: false, stages: { stages: [], applied: ['shard_2'], changed: true } }
  await context.applyMigration()
  assert.equal(requests.length, 0)
  assert.match(first.migration.error, /уже применён другой текст/)
  assert.equal(first.migration.renameTo, 'add_version_v3.sql')
  assert.equal(context.nextMigrationName('fix.SQL'), 'fix_v2.SQL')
  assert.equal(context.nextMigrationName(''), 'migration_v2.sql')
})

test('a late parameter binding cannot move SQL to another tab or selector', async () => {
  for (const batch of [false, true]) {
    const bind = deferred()
    const { context, state, calls } = harness({ bindParams: () => bind.promise })
    const run = batch ? context.runMany(['select :id', 'select 2']) : context.runSingle('select :id')
    if (batch) state.selector = 'all'
    else state.activeTabId = 2
    bind.resolve('select 1')
    await run
    assert.equal(calls.plans.length + calls.execute.length, 0)
  }
})

test('batches stop on rejected writes, partial failures and all-shard SQL errors', async () => {
  for (const failure of ['declined', 'partial', 'error']) {
    let plans = 0
    const { context } = harness({
      PlanQuery: async () => { plans++; return { isWrite: failure === 'declined' } },
      confirmWrite: async () => '',
      Execute: async () => ({ partial: failure === 'partial', shards: [{ state: 'error' }] }),
    })
    await context.runMany(['first', 'must not run'])
    assert.equal(plans, 1)
  }
})

test('the confirmed stage is fresh, and a failed canary never advances', async () => {
  const submitted = []
  const prompts = []
  const { context, first } = harness({
    MigrationStages: async () => ({ stages: [['correct'], ['later']], planToken: 'revision' }),
    PlanQuery: async () => ({ confirmation: 'apply' }),
    showModal: async ({ text }) => { prompts.push(text); return true },
    ApplyMigration: async req => { submitted.push(req); return { failed: 1, applied: 0, remaining: 2 } },
  })
  first.sql = 'alter table t add v int'
  first.migration = { on: true, name: 'x.sql', canary: true, reapply: true, stages: { stages: [['stale']] } }
  await context.applyMigration()
  await context.applyMigration()
  assert.equal(submitted.length, 2)
  assert.ok(submitted.every(r => r.canary && r.force && r.planToken === 'revision'))
  assert.ok(prompts.every(text => text.includes('correct') && !text.includes('stale')))
})

test('position one survives serialization when the first shard is named 1', () => {
  const { context, state } = harness()
  state.shards = [{ label: '1', position: 0 }, { label: '2', position: 1 }]
  const selector = context.compactPositions([1])
  assert.equal(selector, '1..1')
  assert.deepEqual([...context.parseSelector(selector, state.shards)], [1])
  assert.deepEqual([...context.parseSelector('1', state.shards)], [0])
})

test('reload revokes write leases and does not expand all from three to five', async () => {
  const { context, state, first, second } = harness({
    ReloadConfig: async () => ({ services: [{ name: 'items', storages: [{ name: 'prod_demo' }] }] }),
    Shards: async () => Array.from({ length: 5 }, (_, position) => ({ position })),
    scheduleWorkspaceSave() {}, renderNotices() {},
  })
  first.positions = [0, 1, 2]; first.selector = 'all'; second.writeMode = true
  await context.reload()
  assert.equal(state.error, '')
  assert.equal(state.shards.length, 5)
  assert.equal(state.selector, '0..2')
  assert.equal(state.leases.size, 0)
  assert.ok(!state.writeMode && !first.writeMode && !second.writeMode && !second.storage)
})

test('grid export keeps NULL, empty text and the types of sorted rows', async () => {
  let sent
  const { context, state } = harness({ ExportResult: async (...args) => { sent = args } })
  const rows = [[null, ''], ['9007199254740993', 'true']]
  state.response = { rows, jsonKinds: ['ss', 'jj'] }
  await context.exportResult('json', ['id','v'], rows.slice().reverse())
  assert.deepEqual(sent[2], [rows[1], rows[0]])
  assert.deepEqual([...sent[3]], ['jj','ss'])
})

test('live rows match columns by name and occurrence, not position', () => {
  let grid
  const { context } = harness({
    LIVE_ROW_LIMIT: 5000, prepareGridView() {}, escapeHTML: String, bindGrid() {}, openCellValue() {},
    gridHTML(columns, rows) { grid = JSON.parse(JSON.stringify({ columns, rows })); return '' },
  })
  context.renderLive({}, { partial: [
    { label: 'a', state: 'ok', columns: ['id','v','v'], rows: [['1','10','11']] },
    { label: 'b', state: 'ok', columns: ['v','id','extra','v'], rows: [['20','2','x','21']] },
  ] })
  assert.deepEqual(grid.columns, ['shard','id','v','v','extra'])
  assert.deepEqual(grid.rows, [['a','1','10','11',null],['b','2','20','21','x']])
})

test('identical DDL errors and truncated data are not an equality verdict', async () => {
  const { context } = harness({
    escapeHTML: String, TableDDL: async () => ['a','b'].map(shard => ({ shard, error: 'missing' })),
  })
  const node = {}
  await context.showDDL(node, 'public','t',true)
  assert.match(node.innerHTML, /получено 0 из 2/)
  assert.doesNotMatch(node.innerHTML, /compare-head same/)
  const text = context.compareHTML({ shards: [{rows:1,label:'a',variant:0},{rows:1,label:'b',variant:0}], variants:[{}], incomplete:true, expected:3 })
  assert.match(text, /Неполная выборка/)
  assert.doesNotMatch(text, /compare-head same/)
})

test('reload cannot reinstall the shards of another connection into a reused empty tab', async () => {
  const wait = deferred()
  const shards = (name, n) => Array.from({ length: n }, (_, position) => ({ label: name + position, position }))
  const { context, state, first, calls } = harness({
    ReloadConfig: async () => ({ services: [
      { name: 'items', storages: [{ name: 'prod_demo' }] },
      { name: 'archive', storages: [{ name: 'stage' }] },
    ] }),
    Shards: async service => service === 'items' ? wait.promise : shards('archive', 5),
    scheduleWorkspaceSave() {}, renderNotices() {},
  })
  vm.runInContext(extractFunction('syncSelectorFromTree'), context)
  state.expandedStorages = new Set()
  state.expandedServices = new Set()
  first.positions = [0, 1, 2]
  first.selector = 'all'

  const loading = context.reload()
  await nextTurn()
  await context.selectTarget('archive', 'stage')
  wait.resolve(shards('items', 3))
  await loading

  assert.equal(state.error, '')
  assert.equal(state.activeTabId, first.id)
  assert.equal(state.service, 'archive')
  assert.deepEqual(state.shards, shards('archive', 5))
  assert.equal(state.selectedPositions.size, 0)
  assert.equal(state.selector, '')
  await context.runSingle('select 123')
  assert.equal(calls.execute.length, 0)
})

test('late canary cannot advance a renamed, edited or retargeted draft', async () => {
  for (const change of ['name', 'sql', 'selector']) {
    const wait = deferred()
    const requests = []
    const { context, state, first } = harness({
      MigrationStages: async () => ({ stages: [['a'], ['b', 'c']], planToken: 'revision', confirmation: 'apply' }),
      showModal: async () => true,
      ApplyMigration: req => { requests.push(req); return wait.promise },
    })
    state.selector = '0..2'
    state.selectedPositions = new Set([0, 1, 2])
    first.sql = 'update t set v=1'
    first.migration = { name: 'one.sql', on: true, canary: true, batch: 8, reapply: true }
    const running = context.applyMigration()
    await nextTurn()
    assert.equal(requests.length, 1)
    if (change === 'name') first.migration.name = 'two.sql'
    if (change === 'sql') first.sql = 'update t set v=2'
    if (change === 'selector') state.selector = '0..1'
    wait.resolve({ applied: 1, remaining: 2, completed: false })
    await running

    assert.equal(first.migration.response, null)
    assert.equal(first.migration.canary, true)
    assert.equal(first.migration.reapply, true)
    await context.applyMigration()
    assert.equal(requests[1].canary, true)
  }
})

test('migration uses rollout confirmation even when PlanQuery classifies SELECT as a read', async () => {
  const { context, first } = harness({
    MigrationStages: async () => ({ stages: [['a']], planToken: 'token', confirmation: 'apply' }),
    PlanQuery: async () => ({ isWrite: false }),
    showModal: async opt => opt.phrase === 'apply',
    ApplyMigration: async req => ({ completed: req.confirmation === 'apply', applied: 1 }),
  })
  first.sql = 'select 123'
  first.migration = { on: true, name: 'read.sql', canary: true }
  await context.applyMigration()
  assert.equal(first.migration.response?.completed, true)
})

test('preview and confirmation are discarded when SQL changes during planning', async () => {
  for (const action of ['previewMigration', 'applyMigration']) {
    const wait = deferred()
    let applied = false
    const { context, first } = harness({
      PreviewMigration: () => wait.promise, MigrationStages: () => wait.promise,
      showModal: async () => true, ApplyMigration: async () => { applied = true },
    })
    first.sql = 'select 1'
    first.migration = { on: true, name: 'test.sql' }
    const running = context[action]()
    first.sql = 'select 2'
    wait.resolve({ text: 'old', stages: [['a']] })
    await running
    assert.equal(applied, false)
    assert.equal(first.migration.preview, '')
    assert.equal(first.migration.error, '')
  }
})

test('merged NULLs never prove equality across different schemas', () => {
  const { context } = harness()
  const c = { shards: [{}, {}], variants: [{}], schemaMismatch: true }
  assert.match(context.compareHTML(c), /Схемы результатов различаются/)
  assert.match(context.comparisonBadge(c), /≠/)
  assert.match(context.comparisonBadge({ ...c, incomplete: true }), /\?/)
})

test('partial autocommit cannot leave force armed for another press', async () => {
  const { context, first } = harness({
    MigrationStages: async () => ({ stages: [['a']], confirmation: 'apply' }),
    showModal: async () => true,
    ApplyMigration: async () => { throw new Error('unconfirmed migration x.sql: 1 of 2 statements committed') },
  })
  first.sql = 'create index concurrently a on t(v); create index concurrently b on t(missing)'
  first.migration = { name: 'x.sql', on: true, canary: true, reapply: true }
  await context.applyMigration()
  assert.equal(first.migration.uncertain, true)
  assert.equal(first.migration.reapply, false)
  assert.equal(first.migration.canary, true)
  assert.match(first.migration.error, /1 of 2 statements committed/)
})

test('activation cannot overwrite a later connection choice in the same empty tab', async () => {
  const wait = deferred()
  const { context, state, second } = harness({
    Shards: service => service === 'archive' ? wait.promise : Promise.resolve([{ position: 0, label: 'current' }]),
  })
  state.expandedServices = new Set()
  state.expandedStorages = new Set()
  second.response = null
  const activation = context.activateQueryTab(second.id)
  await nextTurn()
  await context.selectTarget('items', 'prod_demo')
  wait.resolve([{ position: 0, label: 'stale' }])
  await activation
  assert.equal(state.activeTabId, second.id)
  assert.equal(state.service, 'items')
  assert.equal(state.shards[0].label, 'current')
  assert.equal(state.selectedPositions.size, 0)
})

for (const [option, value] of [['batch', 1], ['canary', true], ['reapply', false]]) {
  test(`changing ${option} invalidates both preview and pending migration approval`, async () => {
    for (const action of ['previewMigration', 'applyMigration']) {
      const wait = deferred()
      const calls = []
      const { context, first } = harness({
        PreviewMigration: () => wait.promise, MigrationStages: () => wait.promise,
        showModal: async () => { calls.push('confirm'); return true },
        ApplyMigration: async () => { calls.push('apply'); return { completed: true } },
      })
      first.sql = 'update t set v=v+1'
      first.migration = { on: true, name: 'one.sql', canary: false, batch: 8, reapply: true }
      const pending = context[action]()
      first.migration[option] = value
      wait.resolve({ text: 'old preview', stages: [['a','b','c']], applied: ['a'], planToken: 'stale' })
      await pending
      assert.equal(first.migration.preview, '')
      assert.deepEqual(calls, [])
    }
  })
}

test('late find cannot redirect maintenance; manual target change invalidates approval', async () => {
  for (const manual of [true, false]) {
    const tool = deferred(), modal = deferred(), calls = []
    const { state, context } = harness({
      RunTool: () => tool.promise, captureFormDrafts() {},
      GuardedCommand: async req => { calls.push(req); return { text: 'ok' } },
      showModal: async options => { assert.match(options.text, /items\/prod_demo · all .*shard_1, shard_2, shard_3/); return modal.promise },
    })
    vm.runInContext(['guarded','confirmMaintenance','showMaintenanceResult','applyHeal','syncSelectorFromTree'].map(extractFunction).join('\n'), context)
    state.page = 'tools'
    state.selector = 'all'
    state.selectedPositions = new Set([1, 2, 3])
    const pending = context.runTool({ dataset: { runTool: 'find' }, closest: () => ({ querySelector: () => ({ value: 'public.gui_items id=102' }) }) })
    state.page = 'maintenance'
    const heal = context.applyHeal()
    tool.resolve({ selector: 'shard_2', text: 'found' })
    await pending
    assert.equal(state.selector, 'all')
    if (manual) state.selector = '2'
    modal.resolve(true)
    await heal
    assert.deepEqual(calls.map(req => req.selector), manual ? [] : ['all'])
    if (manual) assert.match(state.maintenanceError, /изменились/)
  }
})

test('shard set transfer keeps failed and pending entries on the original connection', async () => {
  const wait = deferred(), calls = []
  let json = JSON.stringify({ 'items/prod_demo': [{ name: 'a', selector: '0' }, { name: 'b', selector: '1' }] })
  let renders = 0
  const { context, state } = harness({
    localStorage: { getItem: () => json, setItem: (_, value) => { json = value } },
    ImportShardSet: async (...args) => { calls.push(args); await wait.promise; return true },
    ShardSets: async () => [{ name: 'a', selector: '0' }], renderSidebar: () => { renders++ },
  })
  vm.runInContext(extractFunction('loadShardSets'), context)
  const pending = context.loadShardSets()
  state.service = 'archive'; state.storage = 'stage'
  wait.resolve()
  await pending
  assert.deepEqual(calls, [['items','prod_demo','a','0']])
  assert.equal(renders, 0)
  state.service = 'items'; state.storage = 'prod_demo'
  context.ImportShardSet = async () => { throw Error('failed') }
  await context.loadShardSets()
  assert.equal(renders, 1)
  assert.equal(state.shardSets.list[0].selector, '0..0')
  assert.deepEqual(JSON.parse(json)['items/prod_demo'], [{ name: 'b', selector: '1' }])
  context.ShardSets = async () => { throw Error('failed') }
  await context.loadShardSets()
  assert.equal(state.shardSets.list.length, 0)
  assert.equal(context.compactPositions([1]), '1..1')
})

test('live provenance avoids repeated reserved column names', () => {
  let header
  const { context } = harness({
    LIVE_ROW_LIMIT: 5000, prepareGridView() {}, escapeHTML: String, bindGrid() {}, openCellValue() {},
    gridHTML(columns) { header = [...columns]; return '' },
  })
  context.renderLive({}, { partial: ['a', 'b'].map(label => ({
    label, state: 'ok', columns: ['shard', '_terox_shard'], rows: [['1','2']],
  })) })
  assert.deepEqual(header, ['_terox_shard_', 'shard', '_terox_shard'])
})

test('legacy canary with the same name cannot overwrite the shared selector', async () => {
  let json = JSON.stringify({ 'items/prod_demo': [{ name: 'canary', selector: 'all' }] })
  const { context, state } = harness({
    localStorage: { getItem: () => json, setItem: (_, value) => { json = value } },
    ImportShardSet: async () => false, askText: async () => 'local',
    ShardSets: async () => [{ name: 'canary', selector: '0..0' }],
  })
  vm.runInContext(extractFunction('loadShardSets'), context)
  await context.loadShardSets()
  assert.equal(state.shardSets.list[0].selector, '0..0')
  assert.equal(JSON.parse(json)['items/prod_demo'][0].selector, 'all')
  const imports = []
  context.ShardSets = async () => []
  context.ImportShardSet = async (...args) => { imports.push(args); return true }
  await context.loadShardSets()
  assert.equal(imports.length, 0)
  assert.equal(state.shardSets.conflicts.length, 1)
  await context.resolveSetConflict(state.shardSets.conflicts[0])
  assert.deepEqual(imports, [['items','prod_demo','local','all']])
  assert.deepEqual(JSON.parse(json), {})
})

test('write approval cannot move from stage to a production tab', async () => {
  for (const phase of ['modal', 'lease']) {
    const gate = deferred(), calls = []
    const { context, state, first, second } = harness({
      selectedStorage: () => ({ prod: false }), renderWriteMode() {},
      showModal: async () => phase === 'modal' ? gate.promise : true,
      EnableWrite: async (service, db) => { calls.push(['enable', service, db]); await gate.promise },
      DisableWrite: async (service, db) => { calls.push(['disable', service, db]) },
    })
    state.writeMode = first.writeMode = false
    state.leases.clear()
    vm.runInContext(extractFunction('toggleWriteMode'), context)
    await context.activateQueryTab(2)
    const pending = context.toggleWriteMode()
    await nextTurn()
    await context.activateQueryTab(1)
    gate.resolve(true)
    await pending
    assert.deepEqual(calls, phase === 'modal' ? [] : [['enable', 'archive', 'stage'], ['disable', 'archive', 'stage']])
    assert.equal(state.leases.size, 0)
    assert.ok(!first.writeMode && !second.writeMode && !state.writeMode)
  }
})

test('Watch never confirms writes or schedules retries after a refused start', async () => {
  for (const sql of ['update t set v=v+1', 'create index concurrently a on t(v); create index concurrently b on t(x)', 'select missing', 'select 1']) {
    let prompts = 0, timer
    const { context, state, calls } = harness({
      editors: { sql: { state: { selection: { main: { empty: false, from: 0, to: sql.length } }, doc: { toString: () => sql }, sliceDoc: () => sql } } },
      askWatchInterval: async () => 1000,
      PlanQuery: async () => ({ isWrite: !sql.startsWith('select'), refused: sql === 'select missing', refusal: 'missing' }),
      confirmWrite: async () => { prompts++; return false },
      setInterval: fn => { timer = fn; return 100 },
    })
    vm.runInContext(extractFunction('toggleWatch'), context)
    await context.toggleWatch()
    assert.equal(prompts, 0)
    if (sql === 'select 1') {
      await timer()
      assert.equal(calls.execute.length, 2)
    } else {
      assert.equal(timer, undefined)
      assert.equal(state.watchTabId, 0)
      assert.equal(calls.execute.length, 0)
      assert.match(state.error, /чтение|missing/)
    }
  }
})

test('late batch after reload does not restore rows from the old cluster', async () => {
  const gate = deferred()
  let n = 0
  const { context, first } = harness({
    Execute: async () => ++n === 1 ? { rows: [['old']] } : gate.promise,
    ReloadConfig: async () => ({ services: [{ name: 'items', storages: [{ name: 'prod_demo' }] }] }),
    renderNotices() {}, scheduleWorkspaceSave() {},
  })
  const pending = context.runMany(['select 1', 'select 2'])
  await nextTurn()
  assert.equal(n, 2)
  await context.reload()
  gate.resolve({ rows: [['late']] })
  await pending
  assert.equal(first.response, null)
  assert.equal(first.resultSet, null)
})

test('DDL comparison names a majority only when more than half agree', async () => {
  for (const count of [2, 3]) {
    const { context } = harness({
      TableDDL: async () => [{ shard: 'a', ddl: 'A' }, { shard: 'b', ddl: 'B' }, { shard: 'c', ddl: 'A' }].slice(0, count),
      escapeHTML: s => s, lineDiff: () => [],
    })
    const container = {}
    await context.showDDL(container, 'public', 'x', true)
    assert.match(container.innerHTML, count === 2 ? /большинства нет/ : /большинство \(2\)/)
  }
})

test('raw include binds the approved file to the actual dry-run', async () => {
  const commands = []
  let path = 'first file.sql'
  const { context } = harness({
    document: { querySelector: () => ({ value: path }) },
    confirmMaintenance: async () => ({}), quoteCommandArg: p => '"' + p + '"',
    showMaintenanceResult: action => action(), guarded: cmd => commands.push(cmd),
    RunTool: async () => ({ fileChecksum: 'a'.repeat(64) }),
  })
  vm.runInContext(extractFunction('runInclude'), context)
  await context.runInclude(false)
  await context.runInclude(true)
  path = 'second.sql'
  await context.runInclude(true)
  assert.deepEqual(commands, ['\\i --allowed --expect ' + 'a'.repeat(64) + ' "first file.sql"', '\\i --allowed "second.sql"'])
})

test('library deletion passes the reviewed SQL even when a refresh races the dialog', async () => {
  const approval = deferred(), deleted = []
  let click
  const saved = { querySelectorAll: selector => selector === '[data-delete-saved]' ? [{
    dataset: { deleteSaved: 'q' }, addEventListener: (_, fn) => { click = fn },
  }] : [] }
  const { state, context } = harness({
    document: { querySelector: selector => selector === '#saved-list' ? saved : null },
    escapeHTML: v => v, icon: () => '', showModal: () => approval.promise,
    DeleteSavedQuery: async (...args) => deleted.push(args), loadLibrary() {},
  })
  Object.assign(state, { historyFilter: '', savedQueryFilter: '', savedQueries: [{ name: 'q', sql: 'select 1' }], history: [] })
  vm.runInContext(extractFunction('renderLibraryLists'), context)
  context.renderLibraryLists()
  const pending = click()
  state.savedQueries = [{ name: 'q', sql: 'select 2' }]
  approval.resolve(true)
  await pending
  assert.deepEqual(deleted, [['q','select 1']])
})

test('find with a comma in the database name uses the exact position', () => {
  const { context } = harness()
  const shards = [0,1,2].map(position => ({ position, label: '0,' + position }))
  assert.deepEqual([...context.parseSelector('1..1', shards)], [1])
})

test('reload invalidates PID menus, pending termination and tool generations', async () => {
  const pending = deferred(), sent = []
  const { context, state } = harness({
    ReloadConfig: async () => ({ services: [{ name: 'items', storages: [{ name: 'prod_demo' }] }] }),
    Shards: async () => [0,1,2].map(position => ({ position, label: 'shard_' + position, host: 'new' })),
    scheduleWorkspaceSave() {}, renderNotices() {},
    GuardedCommand: async req => { sent.push(req); return { text: 'ok' } },
    showModal: ({ phrase }) => phrase ? pending.promise : Promise.resolve(true),
  })
  vm.runInContext(['toBlocks', 'blocksOriginShard', 'blockRowActions', 'shardByLabel', 'signalBackendOn'].map(extractFunction).join('\n'), context)
  const block = { columns: ['shard', 'pid'] }
  const old = context.toBlocks([block], '', { service: state.service, storage: state.storage, selector: 'all' }, 7)
  state.commandBlocks = state.maintenanceBlocks = old
  state.commandResult = state.maintenanceResult = 'old'
  state.shards.find(s => s.label === 'shard_2').database = 'old_db'
  const actions = () => context.blockRowActions(block, ['shard_2/old_db', '12345'], context.blocksOriginShard(old))
  const menu = actions()
  const cancel = menu.find(item => item.label.startsWith('Отменить'))
  await cancel.run()
  assert.equal(sent[0].generation, 7)
  assert.equal(sent[0].selector, '2..2')
  const terminating = menu.find(item => item.label.startsWith('Завершить')).run()
  await context.reload()
  pending.resolve(true)
  await terminating
  await cancel.run()
  assert.equal(sent.length, 1)
  assert.equal(actions().length, 1)
  assert.equal(state.commandResult + state.maintenanceResult, '')
  assert.equal(state.commandBlocks, null)
  assert.equal(state.maintenanceBlocks, null)
})

test('reload refreshes sets and ignores late command, maintenance, quick find and plan', async () => {
  const late = deferred()
  let loads = 0
  const { context, state, first } = harness({
    ShardSets: async () => { loads++; return [{ name: 'canary', selector: '0..0' }] },
    ReloadConfig: async () => ({ services: [{ name: 'items', storages: [{ name: 'prod_demo' }] }] }),
    scheduleWorkspaceSave() {}, renderNotices() {}, captureFormDrafts() {},
    currentStatementSQL: () => 'select 1',
    document: { querySelector: () => ({ value: '\\activity' }) },
    RunTool: () => late.promise, ExplainPlan: () => late.promise,
  })
  vm.runInContext(['runQuick', 'explainCurrent', 'loadShardSets', 'runCommandCenter', 'showMaintenanceResult'].map(extractFunction).join('\n'), context)
  state.shardSets = { key: 'items/prod_demo', list: [{ name: 'canary', selector: 'all' }] }
  state.quick = { table: 't', where: 'id=1' }
  const calls = [context.runQuick('find'), context.explainCurrent(), context.runCommandCenter(), context.showMaintenanceResult(() => late.promise)]
  assert.ok(first.plan.loading && first.quick.loading)
  await context.reload()
  late.resolve({ text: 'old', selector: '0..0' })
  await Promise.all(calls)
  assert.equal(loads, 1)
  assert.equal(state.shardSets.list[0].selector, '0..0')
  assert.equal(first.plan, null)
  assert.equal(first.quick, null)
  assert.equal(state.commandResult + state.maintenanceResult, '')
})

test('reconciliation revokes a late write_mode_default grant after switching off', async () => {
  const grant = deferred()
  const { context, state, first, calls } = harness({ EnableWrite: () => grant.promise })
  state.leases.clear()
  const syncing = context.syncWriteLeases()
  first.writeMode = state.writeMode = false
  await context.syncWriteLeases()
  grant.resolve()
  await syncing
  assert.deepEqual(calls.leases, [['disable', 'items/prod_demo']])
  assert.equal(state.leases.size, 0)
})

test('save checks SQL from opening the tab, not a later library refresh', async () => {
  const saved = [], prompts = []
  const { context } = harness({
    QueryParams: async () => [],
    SavedQueries: async () => [{ name: 'q', sql: 'select 2' }],
    SaveQuery: async (...args) => saved.push(args), loadLibrary() {},
    showModal: async ({ text }) => { prompts.push(text); return true },
  })
  vm.runInContext(['openSavedQuery', 'saveCurrentQuery'].map(extractFunction).join('\n'), context)
  await context.openSavedQuery({ name: 'q', sql: 'select 1' })
  const error = { classList: { add() {}, remove() {} } }
  const overlay = { isConnected: true, remove() {}, querySelector: sel => sel === '#save-name' ? { value: 'q' } : sel === '[data-save-error]' ? error : {} }
  await context.saveCurrentQuery(overlay, 'select 3', context.activeTab())
  assert.match(error.textContent, /изменён/)
  assert.equal(saved.length + prompts.length, 0)
  await context.saveCurrentQuery(overlay, 'select 3', {})
  assert.match(prompts[0], /select 2/)
  assert.deepEqual(saved, [['q', 'select 3', 'select 2']])
})

test('force warns about a second application even after a different revision failed', async () => {
  let prompt
  const { context, first } = harness({
    MigrationStages: async () => ({ stages: [['shard_1']], changed: true, applied: ['shard_1'] }),
    PlanQuery: async () => ({ confirmation: 'apply' }),
    showModal: async ({ text }) => { prompt = text; return false },
  })
  first.sql = 'update t set v=v+10'
  first.migration = { on: true, name: 'repeat.sql', reapply: true }
  await context.applyMigration()
  assert.match(prompt, /Повторно, где уже применено: shard_1/)
})

test('baseline comparison does not normalize literal case or spaces', () => {
  const { context } = harness()
  vm.runInContext(extractFunction('sameSQL'), context)
  assert.equal(context.sameSQL("select 'A'", "select 'a'"), false)
  assert.equal(context.sameSQL("select 'a  b'", "select 'a b'"), false)
  assert.equal(context.sameSQL('select 1', 'select 1'), true)
})

test('table sort sends only physical column names to PostgreSQL', () => {
  const sent = []
  const { context, first } = harness({ PAGE: 100, runTableQuery: tab => sent.push(tab.table.order.column) })
  vm.runInContext(extractFunction('tableSort'), context)
  first.table = {}
  const result = { columns: ['_terox_shard_', 'shard', '_terox_shard'], shards: [{}, {}] }
  for (const index of [0, 1, 2]) context.tableSort(first, result, index)
  context.tableSort(first, { columns: ['shard'], shards: [{}] }, 0)
  assert.deepEqual(sent, ['shard', '_terox_shard', 'shard'])
})

test('closing the final editor also turns off global write mode', async () => {
  const { context, state, first, second } = harness()
  context.closeQueryTab(second.id)
  context.closeQueryTab(first.id)
  assert.equal(state.writeMode, false)
  await nextTurn()
  assert.equal(state.leases.size, 0)
})

test('single shard labels hide the range without changing the execution selector', async () => {
  const { context, state, first, calls } = harness()
  vm.runInContext(['tabTargetLabel', 'tabContextLabel', 'syncSelectorFromTree'].map(extractFunction).join('\n'), context)
  state.shards = [{ position: 0, label: 'node001' }, { position: 1, label: '0' }]
  state.selectedPositions = new Set([0])
  context.syncSelectorFromTree()
  context.syncActiveTabContext()
  assert.equal(context.tabTargetLabel(first), 'prod_demo · 0')
  assert.equal(context.tabContextLabel(first), 'items/prod_demo · 0')
  assert.equal(first.selector, '0..0')
  assert.deepEqual([...context.parseSelector('0', state.shards)], [1])
  await context.runQuery()
  assert.equal(calls.execute[0].selector, '0..0')
  assert.deepEqual([...context.parseSelector(calls.execute[0].selector, state.shards)], [0])
})

test('shard selectors match CLI decimal syntax and never widen stale positions', () => {
  const { context, state } = harness()
  vm.runInContext(extractFunction('syncSelectorFromTree'), context)
  state.shards = [0,1,2].map(position => ({ position, label: 'db' + position }))
  for (const text of ['1e0', '0x1', '1.0', '0..2..3', '1,0b10']) assert.throws(() => context.parseSelector(text, state.shards))
  for (const text of [' 0 .. 2 ', ' +0,1,2 ', ' all ']) assert.deepEqual([...context.parseSelector(text, state.shards)], [0,1,2])
  state.selectedPositions = new Set([0,2,3])
  context.syncSelectorFromTree()
  assert.equal(state.selector, '')
  assert.equal(state.selectedPositions.size, 0)
})

test('old shard picker cannot apply to another connection or tab', () => {
  const events = {}
  const node = { querySelectorAll: () => [], addEventListener() {}, focus() {} }
  const overlay = { remove() {}, querySelector: key => ({ ...node, addEventListener: (_, fn) => { events[key] = fn } }) }
  const { context, state } = harness({
    document: { createElement: () => overlay, body: { appendChild() {} } },
    requestAnimationFrame() {}, filterShards: () => [], escapeHTML: String, icon: String,
    shardSelectionChanged() { assert.fail('stale selection applied') },
  })
  vm.runInContext(extractFunction('showShardPicker'), context)
  context.showShardPicker()
  state.activeTabId = 2
  state.selectedPositions = new Set([1])
  events['[data-apply]']()
  assert.deepEqual([...state.selectedPositions], [1])
})

test('changed shard selection invalidates quick results, plans and pending analyze', async () => {
  const pending = deferred()
  let calls = 0
  const { context, state, first } = harness({
    currentStatementSQL: () => 'select 1', RunTool: () => pending.promise,
    ExplainPlan: () => { calls++; return pending.promise }, showModal: () => pending.promise,
  })
  vm.runInContext(['runQuick','explainCurrent'].map(extractFunction).join('\n'), context)
  state.quick = { table: 't', where: 'id=1' }
  const work = [context.explainCurrent('analyze'), context.runQuick('find'), context.explainCurrent()]
  first.targetGeneration = 1
  first.plan = first.quick = null
  pending.resolve({ text: 'old', selector: '1..1' })
  await Promise.all(work)
  assert.equal(calls, 1)
  assert.equal(first.plan, null)
  assert.equal(first.quick, null)
})

test('row actions resolve exact labels and refuse ambiguous database paths', () => {
  const { context, state } = harness()
  vm.runInContext(extractFunction('shardByLabel'), context)
  state.shards = [{ label: 'a', database: 'db' }, { label: 'a/b', database: 'a/b' }]
  assert.equal(context.shardByLabel('a/b'), state.shards[1])
  assert.equal(context.shardByLabel('a/db'), state.shards[0])
  assert.equal(context.shardByLabel('a/no'), null)
  state.shards[0].database = 'b'
  assert.equal(context.shardByLabel('a/b'), null)
})

test('SQL completion shows coverage alongside the column type', async () => {
  const { context, state } = harness({
    joinCompletion: async () => null, utf8Length: s => s.length, byteOffsetToCodeUnit: (_, n) => n,
    CompleteSQL: async () => ({ replaceStart: 0, candidates: [{ label: 'x', detail: 'integer', coverage: '[1/2]' }] }),
  })
  vm.runInContext(extractFunction('teroxCompletion'), context)
  state.boot.suggest = true
  state.catalog = { ready: true }
  const result = await context.teroxCompletion({ state: { doc: 'x' }, pos: 1, matchBefore: () => null, explicit: true })
  assert.equal(result.options[0].detail, 'integer [1/2]')
})

test('shard set changes send the displayed selector, not a later reload', async () => {
  const events = {}, sent = [], pending = deferred()
  const button = { dataset: { shardSetRemove: '0' }, addEventListener: (_, fn) => { events.remove = fn } }
  const add = { addEventListener: (_, fn) => { events.add = fn } }
  const { context, state } = harness({
    document: {
      querySelector: key => key === '[data-shard-set-add]' ? add : ['#services','#service-count'].includes(key) ? {} : null,
      querySelectorAll: key => key === '[data-shard-set-remove]' ? [button] : [],
    },
    askText: () => pending.promise,
    SaveShardSet: async (...args) => sent.push(args), DeleteShardSet: async (...args) => sent.push(args),
  })
  vm.runInContext(extractFunction('renderSidebar'), context)
  const sets = selector => ({ key: 'items/prod_demo', list: [{ name: 'one', selector }] })
  state.shardSets = sets('0..0')
  context.renderSidebar()
  await events.remove()
  const save = events.add()
  state.shardSets = sets('all')
  pending.resolve('one')
  await save
  assert.deepEqual(sent, [['items','prod_demo','one','0..0'], ['items','prod_demo','one','2','0..0']])
})

test('config change during planning or approval stops a stale query before dispatch', async () => {
  for (const change of ['plan', 'impact', 'confirm']) {
    const pending = deferred()
    const { context, state, calls } = harness({
      PlanQuery: async () => change === 'plan' ? pending.promise : { isWrite: true },
      ImpactPreview: async () => change === 'impact' ? pending.promise : '',
      confirmWrite: async () => change === 'confirm' ? pending.promise : 'apply',
    })
    state.boot.impact = true
    const task = context.runQuery()
    await nextTurn()
    state.configEpoch = 5
    pending.resolve(change === 'plan' ? { isWrite: false } : 'apply')
    await task
    assert.equal(calls.execute.length, 0, change)
    assert.equal(state.operations.size, 0)
  }
})

test('invalid batch cannot expand a migration stage to all shards', async () => {
  for (const batch of [-1, 0.1, '', 'not-a-number', Infinity]) {
    const { context, first, calls } = harness({
      MigrationStages: async () => ({ stages: [['a','b']], confirmation: 'apply' }),
      showModal: async () => true,
      ApplyMigration: async () => { calls.execute.push('migration'); return {} },
    })
    first.sql = 'select 1'
    first.migration = { on: true, name: 'test.sql', batch }
    await context.applyMigration()
    assert.equal(calls.execute.length, 0, String(batch))
    assert.match(first.migration.error, /этап|размер|число/i)
  }
})

test('query passes its reviewed configuration to both impact preview and execution', async () => {
  let impact
  const { context, state, calls } = harness({
    PlanQuery: async () => ({ isWrite: true, generation: 4 }),
    ImpactPreview: async req => { impact = req.generation; return '' },
  })
  state.boot.impact = true
  await context.runQuery()
  assert.equal(impact, 4)
  assert.equal(calls.execute[0].generation, 4)
})

test('cancelled binding and ignored starts keep all previous result tabs', async () => {
  for (const batch of [false, true]) {
    const { context, first, state } = harness({ bindParams: async () => null })
    const previous = first.resultSet = [{}, {}]
    if (batch) await context.runMany(['select :p', 'select 1'])
    else await context.runSingle('select :p')
    assert.equal(first.resultSet, previous)
    state.operations.set(first.id, {})
    context.bindParams = async () => { throw Error('busy tab opened a parameter dialog') }
    await context.runSingle('select :p')
    assert.equal(first.resultSet, previous)
  }
})

test('table controls cannot replace the SQL of a running request', () => {
  const handlers = {}, controls = {}
  const form = { addEventListener: (_, fn) => { handlers.submit = fn }, querySelector: id => controls[id] }
  for (const name of ['table-more','table-as-sql','table-where']) controls['#' + name] = {
    value: 'id=5', addEventListener: (_, fn) => { handlers[name] = fn },
  }
  const { context, state, first } = harness({ PAGE: 100, document: { querySelector: () => form }, runTableQuery: () => { throw Error('overlapping read') } })
  vm.runInContext(['bindTableToolbar','tableSort'].map(extractFunction).join('\n'), context)
  first.table = { where: '', order: null, limit: 200 }
  context.bindTableToolbar(first)
  state.operations.set(first.id, {})
  handlers.submit({ preventDefault() {} })
  handlers['table-more']()
  context.tableSort(first, { columns: ['id'] }, 0)
  assert.deepEqual(first.table, { where: '', order: null, limit: 200 })
})

test('watch rejects intervals that would overflow the native timer', () => {
  const { context } = harness()
  vm.runInContext(extractFunction('parseInterval'), context)
  assert.equal(context.parseInterval('2147483647ms'), 2147483647)
  assert.equal(context.parseInterval('2147483648ms'), 0)
  assert.equal(context.parseInterval('99999999999m'), 0)
  assert.equal(context.parseInterval('0s'), 0)
  assert.equal(context.parseInterval('0.01s'), 100)
})

test('migration accepts multiple reads using its own confirmed stage', async () => {
  const { context, first } = harness({
    MigrationStages: async () => ({ prod: true, stages: [['a']], confirmation: 'prod_demo', planToken: 'v1' }),
    PlanQuery: async () => ({ refused: true, refusal: 'expected exactly one SQL statement' }),
    showModal: async opt => opt.title.includes('PROD') && opt.phrase === 'prod_demo',
    ApplyMigration: async req => ({ completed: req.planToken === 'v1' && req.confirmation === 'prod_demo', applied: 1 }),
  })
  first.sql = 'select 1; select 2'
  first.migration = { on: true, name: 'reads.sql', canary: true }
  await context.applyMigration()
  assert.equal(first.migration.response?.completed, true)
})

test('late dry run cannot hide a completed migration', async () => {
  const pending = deferred()
  const { context, first } = harness({
    PreviewMigration: () => pending.promise,
    MigrationStages: async () => ({ stages: [['a']], planToken: 'v1', confirmation: 'apply' }),
    showModal: async () => true,
    ApplyMigration: async () => ({ applied: 1, completed: true }),
  })
  first.sql = 'select 1'
  first.migration = { on: true, name: 'once.sql' }
  const preview = context.previewMigration()
  await context.applyMigration()
  pending.resolve({ text: 'not executed' })
  await preview
  assert.equal(first.migration.response?.completed, true)
  assert.equal(first.migration.preview, '')
  assert.equal(first.migration.checking, false)
})

test('stage refresh is independent per tab and uses the same default name as apply', async () => {
  const requests = [], timers = new Set()
  const { context, first, second } = harness({
    renderStages() {}, clearTimeout: t => timers.delete(t), setTimeout: t => { timers.add(t); return t },
    MigrationStages: async req => { requests.push(req); return { stages: [[req.storage]] } },
  })
  vm.runInContext(extractFunction('loadStages'), context)
  for (const tab of [first, second]) {
    tab.sql = 'select 1'
    tab.migration = { on: true, name: '' }
    context.loadStages(tab)
    context.loadStages(tab)
  }
  await Promise.all([...timers].map(fn => fn()))
  assert.deepEqual(requests.map(r => [r.storage,r.name]), [['prod_demo','migration.sql'],['stage','migration.sql']])
  for (const tab of [first, second]) assert.equal(tab.migration.stages.stages[0][0], tab.storage)
})

test('only the most recent migration preview can set a warning or clear the spinner', async () => {
  const calls = [deferred(), deferred()]
  let i = 0
  const { context, first } = harness({ PreviewMigration: () => calls[i++].promise })
  first.sql = 'select 1'
  first.migration = { on: true, name: 'twice.sql' }
  const firstPreview = context.previewMigration()
  const secondPreview = context.previewMigration()
  calls[0].reject(new Error('old'))
  await firstPreview
  assert.equal(first.migration.checking, true)
  calls[1].resolve({ text: 'fresh' })
  await secondPreview
  assert.equal(first.migration.error, '')
  assert.equal(first.migration.preview, 'fresh')
})

test('pending parameter lookup cannot start a second batch on the same tab', async () => {
  const wait = deferred()
  let reads = 0
  const { context, calls } = harness({ bindParams: sql => ++reads === 1 ? wait.promise : sql })
  const run = context.runSingle('select :n')
  await context.runMany(['select 2', 'select 3'])
  await context.runSingle('select 4')
  wait.resolve('select 1')
  await run
  assert.deepEqual(calls.execute.map(r => r.sql), ['select 1'])
})

test('editing migration SQL invalidates a visible dry run', async () => {
  const { context, first } = harness({
    PreviewMigration: async () => ({ text: 'plan A' }), clearTimeout() {}, setTimeout() {}, renderStages() {},
  })
  vm.runInContext(extractFunction('loadStages'), context)
  first.sql = 'select 1'
  first.migration = { on: true, name: 'once.sql' }
  await context.previewMigration()
  context.loadStages(first)
  assert.equal(first.migration.preview, 'plan A')
  first.sql = 'select 2'
  context.loadStages(first)
  assert.equal(first.migration.preview, '')
})

test('Watch binds the selection once and reuses it on every tick', async () => {
  const sql = 'select :n::int'
  let timer, binds = 0
  const { context, calls } = harness({
    editors: { sql: { state: { selection: { main: { empty: false, from: 0, to: sql.length } }, doc: { toString: () => sql + '; select 2' }, sliceDoc: () => sql } } },
    askWatchInterval: async () => 1000,
    bindParams: async text => { assert.equal(text, sql); binds++; return 'select 42::int' },
    setInterval: fn => { timer = fn; return 100 },
  })
  vm.runInContext(extractFunction('toggleWatch'), context)
  await context.toggleWatch()
  await timer()
  assert.equal(binds, 1)
  assert.deepEqual(calls.execute.map(r => r.sql), ['select 42::int', 'select 42::int'])
})

test('EXPLAIN binds parameters before planning and reuses the shown SQL for ANALYZE', async () => {
  let binds = 0
  const planned = []
  const { context } = harness({
    currentStatementSQL: () => 'select $1::int',
    bindParams: async () => { binds++; return 'select 42::int' },
    ExplainPlan: async req => { planned.push(req.sql); return {} },
    showModal: async ({ text }) => { assert.match(text, /42::int/); return true },
  })
  vm.runInContext(extractFunction('explainCurrent'), context)
  await context.explainCurrent()
  await context.explainCurrent('analyze')
  assert.equal(binds, 1)
  assert.deepEqual(planned, ['select 42::int', 'select 42::int'])
})

test('cancelled or stale parameters start neither Watch nor EXPLAIN', async () => {
  for (const fn of ['toggleWatch', 'explainCurrent']) for (const cancel of [true, false]) {
    const sql = 'select :n'
    let started = 0
    const { context, first, state, calls } = harness({
      editors: { sql: { state: { selection: { main: { empty: false } }, doc: { toString: () => sql }, sliceDoc: () => sql } } },
      currentStatementSQL: () => sql, askWatchInterval: async () => 1000,
      bindParams: async () => { if (cancel) return null; state.selector = '3'; return 'select 42' },
      ExplainPlan: async () => { started++ }, setInterval: () => { started++ },
    })
    vm.runInContext(extractFunction(fn), context)
    await context[fn]()
    assert.equal(started + calls.execute.length, 0)
    assert.ok(!state.watchTabId && !first.binding && !first.plan)
  }
})

test('baseline menu includes older plans and discards a late comparison for another group', async () => {
  const pending = deferred()
  let items
  const { context } = harness({
    PlanBaselines: async () => Array.from({ length: 25 }, (_, i) => ({ name: String(i), sql: 'select 1' })),
    showContextMenu: (_x, _y, _title, list) => { items = list },
    ComparePlanBaseline: () => pending.promise,
  })
  vm.runInContext(['pickBaseline', 'sameSQL'].map(extractFunction).join('\n'), context)
  const plan = { group: 0, sql: 'select 1' }
  await context.pickBaseline({ getBoundingClientRect: () => ({}) }, plan, { planJson: 'first' }, () => {})
  assert.equal(items.length, 25)
  const call = items[24].run()
  plan.group = 1
  pending.resolve({ baseline: { sql: plan.sql } })
  await call
  assert.ok(!plan.comparison)
})

test('collapsing connections leaves only the rail and a full width workspace after restore', () => {
  const css = readFileSync(new URL('../src/style.css', import.meta.url), 'utf8')
  const rule = css.match(/\.workspace\.sidebar-hidden\s*\{([^}]+)\}/)[1]
  assert.match(rule, /grid-template-columns:\s*var\(--rail-width\)\s+minmax\(0,\s*1fr\)\s*;/)
  let hidden = false, preference
  const attrs = {}
  const button = { setAttribute: (name, value) => { attrs[name] = value } }
  const { context } = harness({
    localStorage: { getItem: () => preference, setItem: (_, v) => { preference = v } },
    document: { querySelector: s => s === '.workspace' ? { classList: { toggle: (_, value) => { hidden = value } } } : button },
  })
  vm.runInContext(['applyInspectorVisibility', 'toggleInspector'].map(extractFunction).join('\n'), context)
  context.toggleInspector()
  assert.equal(hidden, true)
  assert.equal(attrs['aria-expanded'], 'false')
  assert.match(button.title, /Показать/)
  hidden = false
  context.applyInspectorVisibility()
  assert.equal(hidden, true)
  context.toggleInspector()
  assert.equal(hidden, false)
  assert.equal(attrs['aria-expanded'], 'true')
  assert.match(button.title, /Скрыть/)
})

test('automatic tab titles follow the editor, never bound values or a manual rename', async () => {
  let source = 'select :n'
  const { context, first } = harness({
    editors: { sql: { state: { selection: { main: { empty: true } }, doc: { toString: () => source } } } },
    bindParams: async () => 'select 987654321',
  })
  await context.runSingle(source)
  assert.equal(first.title, 'select :n')
  source = 'select :m'
  await context.runSingle(source)
  assert.equal(first.title, 'select :m')
  first.title = 'Отчёт'
  first.autoTitle = false
  await context.runSingle(source)
  assert.equal(first.title, 'Отчёт')
})

test('quick search suggests SQL identifiers with spaces and embedded quotes', () => {
  const list = {}
  const { context, state } = harness({
    document: { querySelector: () => list }, escapeHTML: s => s.replaceAll('"', '&quot;'),
  })
  state.databaseTree = { schemas: [{ name: 'my schema', relations: [{ name: 'a"b' }] }] }
  vm.runInContext(['qualifiedIdentifier', 'refreshQuickTables'].map(extractFunction).join('\n'), context)
  context.refreshQuickTables()
  assert.match(list.innerHTML, /&quot;my schema&quot;\.&quot;a&quot;&quot;b&quot;/)
})

function tableEleven() {
  const handlers = {}, fields = {}, ran = []
  const form = { addEventListener: (event,fn) => { handlers[event] = fn }, querySelector: id => fields[id] }
  for (const id of ['table-more','table-as-sql','table-where']) fields['#'+id] = {
    value: '', addEventListener: (_,fn) => { handlers[id] = fn },
  }
  const { context, first, state } = harness({
    PAGE: 100, document: { querySelector: s => s==='#table-filter' ? form : null },
    quoteIdent: s => '"'+s+'"', qualifiedIdentifier: (a,b) => a+'.'+b,
    splitStatements: s => s.split(';'),
    scheduleWorkspaceSave() {}, updateResultProvenance() {},
  })
  context.runSingle = s => ran.push(s)
  first.table = {schema:'public', name:'accounts', where:'', limit:100, order:null}
  vm.runInContext(['bindTableToolbar','tableSQL','runTableQuery','tableSort'].map(extractFunction).join('\n'),context)
  context.bindTableToolbar(first)
  const type = value => { fields['#table-where'].value = value; handlers['table-where']?.() }
  return { handlers, type, ran, first, state, context }
}

test('table paging and sorting use the visible WHERE instead of the previous filter', () => {
  const { handlers, type, ran, first, context } = tableEleven()
  type('id = 127')
  handlers['table-more']()
  assert.match(ran[0], /WHERE .*id = 127/)
  type('id = 4')
  context.tableSort(first, { columns:['id'] }, 0)
  assert.match(ran[1], /WHERE .*id = 4[\s\S]+ORDER BY "id"/)
  assert.equal(first.table.limit, 100)
})

test('table conversion retains pending input and cannot replace a busy view', () => {
  const { handlers, type, first, state } = tableEleven()
  type('id = 7')
  state.operations.set(first.id,{})
  handlers['table-as-sql']()
  assert.ok(first.table)
  state.operations.clear()
  handlers['table-as-sql']()
  assert.match(first.sql, /WHERE .*id = 7/)
  assert.equal(first.table, null)
})

test('table rejects a second statement on paging and keeps the previous query provenance', () => {
  const { handlers, type, ran, first, state } = tableEleven()
  first.sql = 'select 1'
  state.resultPanel = 'shards'
  type('false; select 2')
  handlers['table-more']()
  assert.equal(ran.length,0)
  assert.match(state.error,/«;»/)
  assert.equal(state.resultPanel,'rows')
  assert.equal(first.sql,'select 1')
})

test('all shard errors are visible without switching panels; partial results keep their rows', () => {
  const card = { querySelectorAll: () => [], innerHTML:'' }
  const { context, state } = harness({
    document:{ querySelector: id => id==='#result-card' ? card : null },
    resultRowsHTML: () => '<table>row data</table>', icon: () => '', escapeHTML: v => String(v).replaceAll('<','&lt;'),
    bindGrid(){}, openCellValue(){}, prepareGridView(){}, sortGridRows: r=>r, updateResultProvenance(){}, compareShards:()=>null,
  })
  vm.runInContext(extractFunction('renderResult'),context)
  state.resultPanel = 'rows'
  state.resultFilter = ''
  state.response = { columns:['shard'], rows:[], shards:[{ label:'shard_0', state:'error', sqlState:'22012', error:'division by zero <bad>' }] }
  context.renderResult()
  assert.match(card.innerHTML,/division by zero &lt;bad>/)
  assert.match(card.innerHTML,/22012/)
  assert.doesNotMatch(card.innerHTML,/id="export-csv"|row data/)
  state.response = { ...state.response, partial:true, rows:[['ok']], shards:[...state.response.shards,{label:'shard_1',state:'ok'}] }
  context.renderResult()
  assert.match(card.innerHTML,/row data/)
  assert.match(card.innerHTML,/Неполный результат/)
  state.response = { columns:['id'], rows:[], shards:[{label:'shard_1',state:'ok'}] }
  context.renderResult()
  assert.doesNotMatch(card.innerHTML,/Запрос не выполнен|Неполный результат/)
})

test('tree search finds a loaded column even if neither schema nor table matches', () => {
  const node = {querySelectorAll:()=>[],innerHTML:''}
  const { context, state } = harness({
    document:{ querySelector: id => id==='#database-tree' ? node : { value:'customer_id' } },
    icon:()=>'', escapeHTML:String, refreshQuickTables(){},
  })
  state.databaseTree = { schemas:[{name:'public',relations:[{schema:'public',name:'orders',columns:[{name:'customer_id',type:'int'}]}]}] }
  state.expandedRelations = new Set()
  vm.runInContext(['renderDatabaseTree','relationTree','qualifiedIdentifier'].map(extractFunction).join('\n'),context)
  context.renderDatabaseTree()
  assert.match(node.innerHTML,/relation-node open/)
  assert.match(node.innerHTML,/customer_id/)
  assert.ok(!state.expandedRelations.size)
})

test('insert from the structure opens a console when a table or empty workspace is active', () => {
  const calls = []
  const { context } = harness({ editors:{} })
  context.openSQLTab = sql => calls.push(sql)
  vm.runInContext(extractFunction('insertIntoEditor'),context)
  context.insertIntoEditor('"public"."orders"')
  assert.deepEqual(calls,['"public"."orders"'])
})

test('late DDL responses cannot replace a newer request or show undefined on an empty result', async () => {
  const wait = deferred()
  let calls = 0
  const { context } = harness({
    TableDDL: () => ++calls === 1 ? wait.promise : calls === 2 ? [{ shard:'s',ddl:'new ddl' }] : [],
    escapeHTML:String, errorHTML:String, icon:()=>'', humanError:String,
  })
  const container = { innerHTML:'',querySelector:()=>null }
  const first = context.showDDL(container,'public','t',false)
  await context.showDDL(container,'public','t',false)
  wait.resolve([{ shard:'s',ddl:'old ddl' }])
  await first
  assert.match(container.innerHTML,/new ddl/)
  await context.showDDL(container,'public','t',false)
  assert.match(container.innerHTML,/DDL не получен/)
})

test('old tree cannot reappear while a new selector is warming or after catalog failure', async () => {
  const wait = deferred()
  const { context,state } = harness({
    DatabaseTree: () => wait.promise, WarmCatalog: async () => { throw Error('catalog unavailable') },
    renderCatalogStatus(){}, renderDatabaseTree(){},
  })
  vm.runInContext(['loadDatabaseTree','invalidateCatalog','warmCatalog'].map(extractFunction).join('\n'),context)
  state.catalogRequest = state.treeRequest = 0
  state.databaseTree = {schemas:[{name:'stale'}]}
  const old = context.loadDatabaseTree()
  state.selector = '1'
  await context.warmCatalog()
  state.selector = '2'
  wait.resolve({schemas:[{name:'late'}]})
  await old
  assert.equal(state.databaseTree,null)
})

test('tree search by table keeps its columns and shows a message on no matches', () => {
  const node = { querySelectorAll: () => [], innerHTML: '' }
  const input = { value: 'orders' }
  const { context, state } = harness({
    document: { querySelector: id => id === '#database-tree' ? node : input },
    icon: () => '', escapeHTML: String, refreshQuickTables() {},
  })
  state.databaseTree = { schemas: [{ name: 'public', relations: [{ schema: 'public', name: 'orders', columns: [{ name: 'amount', type: 'int' }] }] }] }
  state.expandedRelations = new Set(['public.orders'])
  vm.runInContext(['renderDatabaseTree', 'relationTree', 'qualifiedIdentifier'].map(extractFunction).join('\n'), context)
  context.renderDatabaseTree()
  assert.match(node.innerHTML, /amount/)
  input.value = 'missing'
  context.renderDatabaseTree()
  assert.match(node.innerHTML, /Ничего не найдено/)
})

test('switching to an unselected tab clears the previous catalog immediately', async () => {
  let drawn = 'old'
  const { context, state, first, second } = harness({
    renderCatalogStatus() {}, renderDatabaseTree() { drawn = state.databaseTree },
  })
  state.databaseTree = { schemas: [{ name: 'old' }] }
  state.catalogRequest = state.treeRequest = 0
  Object.assign(second, { service: first.service, storage: first.storage, positions: [], selector: '' })
  vm.runInContext(['invalidateCatalog', 'warmCatalog'].map(extractFunction).join('\n'), context)
  await context.activateQueryTab(second.id)
  assert.equal(drawn, null)
  assert.equal(state.databaseTree, null)
})

test('previous tool group cannot redirect find after changing sections', async () => {
  const finding = deferred()
  const { context, state } = harness({ RunTool: () => finding.promise })
  state.page = 'tools'
  state.toolGroup = 'data'
  const pending = context.runTool(findButton())
  state.toolGroup = 'objects'
  finding.resolve({ text: 'found', selector: '1' })
  await pending
  assert.equal(state.selector, '2')
  assert.equal(state.toolResult, '')
})

test('tool results identify the actual request instead of the newly selected target', () => {
  const { context, state } = harness({ toolGroups: {}, escapeHTML: String, canRefreshTool: () => false, foundTargetIsCurrent: () => false })
  state.toolResult = 'old'
  state.lastTool = { req: { service: 'archive', storage: 'stage', selector: 'all', command: '\\ping' } }
  vm.runInContext(extractFunction('toolView'), context)
  const html = context.toolView('tools')
  assert.match(html, /для archive\/stage\/all/)
  assert.doesNotMatch(html, /для items\/prod_demo/)
})

test('save dialog uses the visible table filter even before running the query', () => {
  const { context, first, type } = tableEleven()
  first.sql = 'SELECT * FROM public.accounts LIMIT 100'
  type('id = 127')
  const handlers = {}
  let saved
  const overlay = {
    addEventListener(event, fn) { handlers[event] = fn },
    select() {}, focus() {}, querySelector() { return this },
  }
  Object.assign(context, {
    document: { createElement: () => overlay, querySelector: () => null, body: { appendChild() {} } },
    escapeHTML: String, saveCurrentQuery: (_, sql) => { saved = sql },
  })
  vm.runInContext(['tabSQL', 'showSaveQueryDialog'].map(extractFunction).join('\n'), context)
  context.showSaveQueryDialog()
  handlers.submit({ preventDefault() {} })
  assert.equal(saved, 'SELECT * FROM public.accounts WHERE id = 127 LIMIT 100')
})

test('zero-column query rows are not reported as a command without a result', () => {
  const card = { querySelectorAll: () => [], innerHTML: '' }
  const { context, state } = harness({
    document: { querySelector: id => id === '#result-card' ? card : null },
    icon: () => '', escapeHTML: String, bindGrid() {}, openCellValue() {}, prepareGridView() {},
    sortGridRows: r => r, updateResultProvenance() {}, compareShards: () => null,
  })
  vm.runInContext(extractFunction('renderResult'), context)
  state.resultPanel = 'rows'
  state.resultFilter = ''
  state.response = { columns: [], rows: [[]], shards: [{label:'local',state:'ok'}] }
  context.renderResult()
  assert.match(card.innerHTML, /Результат без столбцов/)
  state.response = { ...state.response, rows: [], isWrite: true }
  context.renderResult()
  assert.match(card.innerHTML, /Команда завершилась без табличного результата/)
})

test('failed library refresh cannot expose the previous service history', async () => {
  const { context, state } = harness({
    SavedQueries: async () => [], History: async () => { throw new Error('history unavailable') },
    renderLibraryLists() {},
  })
  Object.assign(state, { libraryLoadSequence: 0, history: ['select old'], savedQueries: [{name:'old'}] })
  vm.runInContext(extractFunction('loadLibrary'), context)
  await context.loadLibrary()
  assert.equal(state.history.length, 0)
  assert.equal(state.savedQueries.length, 0)
  assert.equal(state.libraryError, 'history unavailable')
})

test('saved query errors stay visible without starting another library load', async () => {
  let displayed
  const { context, state } = harness({
    QueryParams: async () => { throw new Error('invalid parameter') },
    renderContent() { state.libraryError = '' },
    renderLibraryLists() { displayed = state.libraryError },
  })
  state.page = 'library'
  vm.runInContext(extractFunction('openSavedQuery'), context)
  await context.openSavedQuery({name:'invalid', sql:'select :x'})
  assert.equal(displayed, 'invalid parameter')
})

test('formatting a selection keeps its direction and does not change adjacent statements', () => {
  const doc = "SELECT 0; SELECT x,y FROM t; SELECT 'FROM T';"
  const from = doc.indexOf(' SELECT'), to = doc.indexOf('; SELECT \'')
  const main = { empty: false, from, to, anchor: to }
  const changes = []
  const sql = { state: { doc, selection: { main } }, dispatch: event => changes.push(event), focus() {} }
  const { context } = harness({ editors: { sql }, formatSQLRange })
  vm.runInContext(extractFunction('formatEditor'), context)
  context.formatEditor()
  assert.equal(changes.length, 1)
  const event = changes[0]
  assert.deepEqual({ ...event.changes }, { from, to, insert: ' select\n\tx,\n\ty\nfrom t' })
  assert.equal(event.selection.anchor, from + event.changes.insert.length)
  assert.equal(event.selection.head, from)
  main.from = doc.indexOf("'") + 1
  main.to = doc.lastIndexOf("'")
  context.formatEditor()
  assert.equal(changes.length, 1)
})

test('format shortcut uses the physical F key when macOS Option produces a symbol', () => {
  let formatted = 0
  const { context } = harness({ formatEditor: () => formatted++ })
  vm.runInContext(extractFunction('formatShortcut'), context)
  const event = { code:'KeyF', key:'±', altKey:true, shiftKey:true }
  assert.equal(context.formatShortcut(event), true)
  for (const change of [{code:'KeyA'}, {shiftKey:false}, {altKey:false}, {ctrlKey:true}, {metaKey:true}, {isComposing:true}]) {
    assert.equal(context.formatShortcut({...event, ...change}), false)
  }
  assert.equal(formatted, 1)
})

test('expanded shard picker retains the filter and applies the draft only on confirmation', () => {
  const nodes = new Map()
  const get = key => {
    if (!nodes.has(key)) nodes.set(key, {
      addEventListener(event, fn) { this[event] = fn }, querySelectorAll: () => [],
    })
    return nodes.get(key)
  }
  const overlay = { querySelector: get, remove() {} }
  let applied = 0
  const { context, state } = harness({
    document: { createElement: () => overlay, body: { appendChild() {} } },
    requestAnimationFrame() {}, filterShards, changeVisibleShards, updateShardSelection, escapeHTML: String, icon: String,
    shardSelectionChanged() { applied++ },
  })
  vm.runInContext(extractFunction('showShardPicker'), context)
  state.shards = Array.from({length: 36}, (_, position) => ({position, label: 'db' + position}))
  state.selectedPositions = new Set([0])
  state.shardSearch = {target: state.service + '/' + state.storage, query: '1..2,35'}
  context.showShardPicker()
  const search = get('[data-shard-search]')
  assert.equal(search.value, '1..2,35')
  get('[data-draft-all]').click()
  assert.equal(get('[data-picker-count]').textContent, 'Выбрано 4 из 36')
  get('[data-cancel]').click()
  assert.deepEqual([...state.selectedPositions], [0])
  assert.equal(applied, 0)
  context.showShardPicker()
  search.value = '2,35'
  search.input()
  get('[data-draft-all]').click()
  get('[data-apply]').click()
  assert.deepEqual([...state.selectedPositions], [0,2,35])
  assert.equal(applied, 1)
})

test('shard separator saves drag and keyboard size and supports reset', () => {
  const saved = new Map(), props = new Map(), attrs = new Map()
  let resizePanel, prevented = false
  const side = { clientHeight: 800, style: {setProperty: (k,v) => props.set(k,v), removeProperty: k => props.delete(k)} }
  const handle = {
    addEventListener(event, fn) { this[event] = fn },
    removeEventListener(event, fn) { assert.equal(this[event], fn); delete this[event] },
    setPointerCapture(id) { assert.equal(id, 4) },
    setAttribute: (k,v) => attrs.set(k,v), focus() {},
  }
  const nodes = {'.pane-connections': {parentElement: side, offsetHeight: 400}, '.connections-splitter': handle}
  const { context } = harness({
    document: {querySelector: k => nodes[k], querySelectorAll: () => []},
    localStorage: {getItem: k => saved.get(k), setItem: (k,v) => saved.set(k,v), removeItem: k => saved.delete(k)},
    connectionHeight,
    window: { ResizeObserver: class { constructor(fn) { resizePanel = fn } observe() {} } },
  })
  vm.runInContext(extractFunction('bindPanelSplitters'), context)
  context.bindPanelSplitters()
  handle.pointerdown({button: 0, pointerId: 4, clientY: 400, preventDefault() { prevented = true }})
  assert.ok(prevented, 'drag must not select text in WebKit')
  handle.pointermove({clientY: 600})
  assert.equal(saved.get('terox.panel.connections'), '75')
  nodes['.pane-connections'].offsetHeight = 600
  resizePanel()
  assert.equal(attrs.get('aria-valuenow'), '75')
  nodes['.pane-connections'].offsetHeight = 400
  handle.lostpointercapture()
  assert.equal(handle.pointermove, undefined)
  props.clear()
  context.bindPanelSplitters()
  assert.match(props.get('--connections-height'), /75%/)
  handle.dblclick()
  assert.equal(saved.size, 0)
  for (const [key, percent] of [['ArrowDown','54'],['ArrowUp','46'],['Enter',undefined]]) {
    handle.keydown({key, preventDefault() {}})
    assert.equal(saved.get('terox.panel.connections'), percent)
  }
  assert.equal(props.size, 0)
})

test('cancelled shards are separate from errors and never count as successful', () => {
  const card = { querySelectorAll: () => [], innerHTML: '' }
  const { context, state } = harness({
    document: {querySelector: id => id === '#result-card' ? card : null},
    resultRowsHTML: () => 'row data', icon: () => '', escapeHTML: String,
    bindGrid(){}, openCellValue(){}, prepareGridView(){}, sortGridRows: r=>r, updateResultProvenance(){}, compareShards:()=>null,
  })
  vm.runInContext(extractFunction('renderResult'),context)
  state.resultPanel = 'rows'
  state.resultFilter = ''
  state.response = { columns:['id'], rows:[[1]], partial:true, cancelled:true,
    shards:[{state:'ok'}, {state:'cancelled',error:'context canceled'}, {state:'cancelled'}] }
  context.renderResult()
  assert.match(card.innerHTML, /ошибок 0, отменено 2/)
  assert.match(card.innerHTML, /1\/3/)
  assert.match(card.innerHTML, /Неполный результат/)
  state.response.shards[2] = {state:'error',error:'offline'}
  context.renderResult()
  assert.match(card.innerHTML, /ошибок 1, отменено 1/)
  assert.match(card.innerHTML, /1\/3/)
})

test('closing the final editor captures its latest cursor before the debounce', () => {
  const { context, state, first } = harness({
    renderContent() {
      if (context.editors.sqlTab) context.editors.sqlTab.editorSession = context.captureEditorSession(context.editors.sql)
    },
  })
  vm.runInContext(extractFunction('captureEditorSession'), context)
  state.tabs = [first]
  first.editorSession = { state: { selection: { main: { head: 23 } } } }
  context.editors.sqlTab = first
  context.editors.sql = { state: { selection: { main: { head: 10 } } }, scrollDOM: { scrollTop: 1, scrollLeft: 0 } }
  context.closeQueryTab(first.id)
  assert.equal(state.closedTabs[0].editorSession.state.selection.main.head, 10)
})

test('an empty console opened via storage never inherits closed result filters', async () => {
  const { context, state, first } = harness({ loadHealth() {} })
  Object.assign(state, { tabs: [first], expandedServices: new Set(), expandedStorages: new Set(), resultFilter: 'old', resultFilterInvert: true, resultPanel: 'shards' })
  context.closeQueryTab(first.id)
  await context.selectTarget('audit', 'local')
  assert.deepEqual([state.resultFilter, state.resultFilterInvert, state.resultPanel], ['', false, 'rows'])
  assert.equal(first.resultView.filter, 'old')
})

test('reload clears the full selection if any requested position has disappeared', async () => {
  const { context, first, state } = harness({
    ReloadConfig: async () => ({ services: [{ name: 'items', storages: [{ name: 'prod_demo' }] }] }),
    Shards: async () => [{ position: 0 }, { position: 1 }],
    renderNotices() {},
  })
  first.positions = [0, 2]
  await context.reload()
  assert.equal(state.selectedPositions.size, 0)
  assert.equal(first.positions.length, 0)
  assert.equal(state.selector, '')
  assert.equal(state.error, '')
  const card = {}
  Object.assign(context, {
    document: { querySelector: id => id === '#result-card' ? card : null },
    setTimeout() {}, clearTimeout() {}, updateResultProvenance() {}, refreshTabLabels() {},
  })
  vm.runInContext('let catalogWarmTimer;\n' + ['renderResult', 'shardSelectionChanged'].map(extractFunction).join('\n'), context)
  context.renderResult()
  assert.match(card.innerHTML, /Состав шардов изменился/)
  state.selectedPositions.add(0)
  context.shardSelectionChanged()
  assert.doesNotMatch(card.innerHTML, /Состав шардов изменился/)
  assert.match(card.innerHTML, /Результат появится здесь/)
})

test('pending parameter and batch results retain the document that was submitted', async () => {
  for (const batch of [false, true]) {
    const wait = deferred()
    const original = batch ? 'select 1; select 2;' : 'select :n;'
    let sql = original
    const { context, first } = harness({
      editors: { sql: { state: { selection: { main: { empty: true } }, doc: { toString: () => sql } } } },
      bindParams: text => batch ? text : wait.promise,
      Execute: async req => batch && req.sql === 'select 1' ? wait.promise : { rows: [[2]] },
    })
    first.sql = sql
    const run = batch ? context.runMany(['select 1', 'select 2']) : context.runSingle(sql)
    await nextTurn()
    first.sql = sql = 'select 99;'
    wait.resolve(batch ? { rows: [[1]] } : 'select 2')
    await run
    assert.equal(first.lastRun.document, original)
    const warning = {}
    context.document.querySelector = () => warning
    vm.runInContext(extractFunction('updateResultProvenance'), context)
    context.updateResultProvenance()
    assert.match(warning.textContent, /предыдущего/)
  }
})

test('a generated title is persisted after execution without another edit', async () => {
  let saved
  const { context, first } = harness({ scheduleWorkspaceSave: options => { if (options?.immediate) saved = first.title } })
  first.sql = 'select :n;'
  await context.runQuery('select 42;')
  assert.equal(saved, first.sql)
  assert.equal(first.autoTitle, true)
})
