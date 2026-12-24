import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { appSource } from './app-source.mjs'

const source = appSource

function applicationFunction(name) {
  const start = source.search(new RegExp(`^(?:async )?function ${name}\\(`, 'm'))
  assert.notEqual(start, -1)
  const end = source.indexOf('\n}', start)
  return source.slice(start, end + 2)
}

function field(id, value, tool) {
  const listeners = {}
  return {
    id, value, listeners,
    hasAttribute: name => name === 'data-tool-args' && Boolean(tool),
    closest: () => ({ dataset: { toolCard: tool } }),
    addEventListener: (name, listener) => { listeners[name] = listener },
  }
}

function harness(fields = []) {
  const state = { formDrafts: {}, maintenanceBusy: false, page: 'maintenance', storage: 'stage', selectedPositions: new Set([1]) }
  const document = { fields, querySelectorAll() { return this.fields } }
  let renders = 0
  const context = vm.createContext({
    state, document,
    renderContent() { renders++ },
    errorMessage: error => error.message,
  })
  vm.runInContext(['formDraftKey', 'captureFormDrafts', 'bindFormDrafts', 'showMaintenanceResult'].map(applicationFunction).join('\n'), context)
  return { state, document, context, renders: () => renders }
}

test('SQL file path survives the dry-run render and is available for apply', async () => {
  const { context, document, state } = harness([field('include-file', '/tmp/rollout.sql')])
  await context.showMaintenanceResult(async () => ({ text: 'dry run passed' }))

  document.fields = [field('include-file', '')]
  context.bindFormDrafts()

  assert.equal(document.fields[0].value, '/tmp/rollout.sql')
  assert.equal(state.maintenanceResult, 'dry run passed')
})

test('commands, search and each tool keep separate drafts across navigation', () => {
  const { context, document } = harness([
    field('command-line', '\\activity'), field('command-search', 'locks'),
    field('', 'items.items item_id=17', 'find'), field('', 'items.items status=2', 'count'),
  ])
  context.captureFormDrafts()
  document.fields = [field('', '', 'count'), field('command-line', ''), field('command-search', ''), field('', '', 'find')]
  context.bindFormDrafts()

  assert.deepEqual(document.fields.map(input => input.value), ['items.items status=2', '\\activity', 'locks', 'items.items item_id=17'])
  document.fields[1].value = ''
  document.fields[1].listeners.input()
  document.fields = [field('command-line', '\\ping')]
  context.bindFormDrafts()
  assert.equal(document.fields[0].value, '', 'an intentionally cleared field must remain empty')
})

test('a pending maintenance operation cannot be submitted twice or rerender another page', async () => {
  let finish
  let submissions = 0
  const { context, state, renders } = harness()
  const action = () => { submissions++; return new Promise(resolve => { finish = resolve }) }
  const running = context.showMaintenanceResult(action)
  assert.equal(state.maintenanceBusy, true)
  await context.showMaintenanceResult(action)
  assert.equal(submissions, 1)

  state.page = 'query'
  finish({ text: 'complete' })
  await running

  assert.equal(state.maintenanceBusy, false)
  assert.equal(state.maintenanceResult, 'complete')
  assert.equal(renders(), 1, 'completion must not recreate the active SQL editor')
})

test('COPY TO confirms the destination on every run, including a reused path', async () => {
  const { context, document } = harness()
  const inputs = { '#copy-direction': 'to', '#copy-source': 't1', '#copy-file': 'saved.csv', '#copy-format': 'csv' }
  document.querySelector = key => ({ value: inputs[key] })
  const prompts = [], calls = []
  context.confirmMaintenance = async options => { prompts.push(options); return prompts.length === 1 ? {} : false }
  context.quoteCommandArg = JSON.stringify
  context.guarded = async (...args) => { calls.push(args); return { text: 'ok' } }
  context.toBlocks = () => []
  vm.runInContext(applicationFunction('runCopy'), context)
  await context.runCopy()
  inputs['#copy-source'] = 't2'
  await context.runCopy()
  assert.equal(prompts.length, 2)
  assert.match(prompts[1].text, /t2.*saved\.csv/s)
  assert.equal(calls.length, 1)
  assert.equal(calls[0][1], 'overwrite')
})

function dialogHarness(overrides) {
  const fields = new Map(), calls = []
  const overlay = {
    isConnected: true,
    querySelector(selector) {
      if (!fields.has(selector)) {
        const node = field(selector, '1')
        node.classList = { add() {}, remove() {} }
        fields.set(selector, node)
      }
      return fields.get(selector)
    },
    remove() { this.isConnected = false },
  }
  const context = vm.createContext({
    state: { boot: {} }, document: { createElement: () => overlay, body: { appendChild() {} } },
    escapeHTML: String, icon: () => '', settingInput: () => '', errorMessage: e => e.message,
    Settings: async () => ({}), UpdateSettings: async req => { calls.push(req); return { settings: {} } },
    PreviewCluster: async req => ({ hostTemplate: req.firstHost, count: 1 }),
    AddCluster: async req => { calls.push(req); return {} }, Bootstrap: async () => ({}),
    showModal: async () => true, renderSidebar() {}, renderContext() {}, renderNotices() {},
    renderTargetSummary() {}, renderContent() {}, ...overrides,
  })
  vm.runInContext(['clusterFormValue', 'showAddCluster', 'showSettings'].map(applicationFunction).join('\n'), context)
  return { context, overlay, calls }
}

test('cluster registration cannot submit edited or dismissed preview', async () => {
  for (const change of ['host', 'cancel', 'none']) {
    const { context, overlay, calls } = dialogHarness({
      showModal: async () => {
        if (change === 'host') overlay.querySelector('#cluster-first').value = 'changed'
        if (change === 'cancel') overlay.remove()
        return true
      },
    })
    await context.showAddCluster()
    await overlay.querySelector('form').listeners.submit({ preventDefault() {} })
    assert.equal(calls.length, change === 'none' ? 1 : 0, change)
  }
})

test('blank execution limits never silently become unlimited', async () => {
  for (const name of ['#max-rows', '#fanout-concurrency']) {
    for (const value of ['', '0', '1.5', '-2']) {
      const { context, overlay, calls } = dialogHarness()
      await context.showSettings()
      overlay.querySelector(name).value = value
      await overlay.querySelector('[data-apply-session]').listeners.click()
      assert.equal(calls.length, value === '0' ? 1 : 0, name + '=' + value)
    }
  }
})

test('parameter bridge errors stop execution instead of falling back to raw SQL', async () => {
  for (const step of ['inspect', 'bind']) {
    const errors = []
    const context = vm.createContext({
      executionTarget: () => 'original', positionalToNamed: s => s, askParams: async () => ({ n: '1' }),
      QueryParams: async () => { if (step === 'inspect') throw Error('offline'); return ['n'] },
      BindQuery: async () => { throw Error('offline') },
      errorMessage: e => e.message, showModal: async opt => errors.push(opt.text),
    })
    vm.runInContext(applicationFunction('bindParams'), context)
    assert.equal(await context.bindParams('select :n'), null)
    assert.deepEqual(errors, ['offline'])
  }
})

test('parameter lookup cannot prompt in a newly selected storage', async () => {
  let prompts = 0, target = 'old'
  const context = vm.createContext({
    executionTarget: () => target, positionalToNamed: s => s,
    QueryParams: async () => { target = 'new'; return ['id'] },
    askParams: async () => { prompts++; return null },
  })
  vm.runInContext(applicationFunction('bindParams'), context)
  assert.equal(await context.bindParams('select :id'), null)
  assert.equal(prompts, 0)
})

test('saved SQL never opens after dismissal or under a different target', async () => {
  for (const change of ['none', 'cancel', 'inspect', 'bind', 'double']) {
    let target = 'old', binds = 0
    const opened = []
    const { context, overlay } = dialogHarness({
      executionTarget: () => target,
      QueryParams: async () => { if (change === 'inspect') { target = 'new'; return [] }; return ['id'] },
      BindQuery: async () => {
        binds++
        if (change === 'cancel') overlay.querySelector('[data-cancel]').listeners.click()
        if (change === 'bind') target = 'new'
        return 'select 1'
      },
      openSQLTab: sql => opened.push(sql),
    })
    overlay.querySelectorAll = () => []
    overlay.querySelector('[data-param]').focus = () => {}
    vm.runInContext(applicationFunction('openSavedQuery'), context)
    await context.openSavedQuery({ name: 'q', sql: 'select :id' })
    if (change !== 'inspect') {
      const submit = () => overlay.querySelector('form').listeners.submit({ preventDefault() {} })
      await Promise.all(change === 'double' ? [submit(), submit()] : [submit()])
      assert.equal(binds, 1)
    }
    assert.deepEqual(opened, ['none', 'double'].includes(change) ? ['select 1'] : [], change)
  }
})

test('command completion discards stale hints on input, cursor change, escape or retarget', async () => {
  for (const change of ['none', 'text', 'cursor', 'escape', 'target', 'editBeforeReply']) {
    const input = field('command-line', '\\c')
    input.selectionStart = input.selectionEnd = input.value.length
    input.setSelectionRange = () => {}
    const list = { classList: { add() {}, remove() {} }, querySelectorAll: () => [] }
    let timer, resolve
    const response = new Promise(done => { resolve = done })
    const state = { storage: 'stage', formDrafts: {} }
    const context = vm.createContext({
      state, document: { activeElement: input, querySelector: () => list },
      setTimeout: fn => { timer = fn; return 1 }, clearTimeout() {},
      executionTarget: () => state.storage, escapeHTML: String, utf8Length: s => s.length,
      CompleteCommand: () => response,
    })
    vm.runInContext(applicationFunction('bindCommandCompletion'), context)
    context.bindCommandCompletion(input)
    const key = key => input.listeners.keydown({ key, preventDefault() {}, stopPropagation() {} })
    const edit = () => { input.value = '\\d'; input.listeners.input() }
    input.listeners.input()
    const pending = timer()
    if (change === 'editBeforeReply') edit()
    if (change === 'escape') key('Escape')
    resolve({ replace: 2, suffixes: ['ount'] })
    await pending
    if (change === 'text') edit()
    if (change === 'cursor') input.selectionStart = input.selectionEnd = 1
    if (change === 'target') state.storage = 'prod'
    const expected = change === 'none' ? '\\count' : input.value
    key('Tab')
    assert.equal(input.value, expected, change)
  }
})

test('configuration warnings and paths live in settings, not above or below the editor', async () => {
  const { context, overlay } = dialogHarness({
    Settings: async () => ({ configPath: '/private/audit.yaml' }),
    escapeHTML: s => String(s).replaceAll('<', '&lt;'),
  })
  const notices = { innerHTML: 'old error' }
  context.document.querySelector = () => notices
  context.state.boot.findings = [
    { severity: 'warning', code: 'config-perms', message: 'config file /private/audit.yaml is mode 0644' },
    { severity: 'warning', code: 'password-placeholder', path: 'audit/sandbox', message: 'placeholder/empty password' },
    { severity: 'warning', message: '<unexpected>' },
  ]
  vm.runInContext(applicationFunction('renderNotices'), context)
  context.renderNotices()
  assert.equal(notices.innerHTML, '')
  assert.doesNotMatch(applicationFunction('shell'), /id="config-path"/)
  await context.showSettings()
  assert.match(overlay.innerHTML, /<details[^>]*><summary>Предупреждения.*3/)
  assert.match(overlay.innerHTML, /audit\/sandbox/)
  assert.match(overlay.innerHTML, /0600/)
  assert.match(overlay.innerHTML, /\/private\/audit.yaml/)
  assert.match(overlay.innerHTML, /&lt;unexpected>/)
  assert.doesNotMatch(overlay.innerHTML, /placeholder\/empty password|mode 0644/)
  context.state.boot.findings.push({ severity: 'error', message: 'invalid host' }, { severity: 'fatal', message: 'unreadable file' })
  context.renderNotices()
  assert.match(notices.innerHTML, /invalid host.*unreadable file/s)
  assert.doesNotMatch(notices.innerHTML, /audit.yaml|password|unexpected/)
  context.state.boot.findings = []
  context.renderNotices()
  assert.equal(notices.innerHTML, '')
  await context.showSettings()
  assert.doesNotMatch(overlay.innerHTML, /<summary>Предупреждения/)
})
