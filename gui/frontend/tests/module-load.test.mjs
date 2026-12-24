import test from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync } from 'node:fs'
import { register } from 'node:module'

// Vite resolves "./workspace" and "../wailsjs/go/main/App" without an
// extension; teach Node the same for this test.
register('data:text/javascript,' + encodeURIComponent(`
export async function resolve(specifier, context, next) {
  try { return await next(specifier, context) } catch (error) {
    if (/^\\.{1,2}\\//.test(specifier) && !/\\.[a-z]+$/.test(specifier)) return next(specifier + '.js', context)
    throw error
  }
}`))

// Importing every module catches what a split into modules can break at load
// time: circular imports touching a binding before it exists, and top-level
// code that runs too early. The window is stubbed just enough to evaluate.
test('every application module loads, cycles included', async () => {
  const store = new Map()
  globalThis.localStorage = { getItem: (key) => store.get(key) ?? null, setItem: (key, value) => store.set(key, String(value)), removeItem: (key) => store.delete(key) }
  globalThis.sessionStorage = globalThis.localStorage
  globalThis.document = { querySelector: () => null, querySelectorAll: () => [], documentElement: { dataset: {}, style: {} }, addEventListener() {} }
  if (!globalThis.navigator?.userAgent) Object.defineProperty(globalThis, 'navigator', { value: { userAgent: 'node', platform: 'MacIntel', vendor: '', maxTouchPoints: 0 }, configurable: true })
  globalThis.window = { go: { main: { App: {} } }, runtime: {}, addEventListener() {} }
  const dir = new URL('../src/', import.meta.url)
  const modules = readdirSync(dir).filter((name) => name.endsWith('.js') && name !== 'main.js')
  for (const name of modules) await import(new URL(name, dir))
  const { state, editors } = await import(new URL('state.js', dir))
  assert.equal(state.page, 'query')
  assert.equal(state.service, '', 'the app starts with no connection selected')
  assert.equal(state.selectedPositions.size, 0, 'and no shards selected')
  assert.deepEqual(Object.keys(editors).sort(), ['sql', 'sqlTab'])
})
