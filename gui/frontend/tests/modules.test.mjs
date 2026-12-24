import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import { createRequire } from 'node:module'
const require = createRequire(new URL('../package.json', import.meta.url))
const { parseAst } = require('rollup/parseAst')
const dir = new URL('../src/', import.meta.url)
const mods = readdirSync(dir).filter((name) => name.endsWith('.js')).map((name) => name.slice(0, -3))
const globals = new Set(Object.getOwnPropertyNames(globalThis).concat(['window', 'document', 'navigator', 'localStorage', 'sessionStorage', 'performance', 'requestAnimationFrame', 'cancelAnimationFrame', 'getComputedStyle', 'HTMLElement', 'Event', 'KeyboardEvent', 'MouseEvent', 'TextEncoder', 'location', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'console', 'URL', 'Blob', 'arguments', 'undefined']))
// A missing import is not a build error (it becomes a global lookup) but
// breaks the window at runtime, so every module is checked with a real parser.
test('every identifier in every module is declared or imported', () => {
const problems = []
for (const mod of mods) {
  const code = readFileSync(new URL(`${mod}.js`, dir), 'utf8')
  const ast = parseAst(code)
  const declared = new Set()
  const refs = new Map()
  const walk = (node, parent, key) => {
    if (!node || typeof node.type !== 'string') return
    if (node.type === 'ImportSpecifier' || node.type === 'ImportDefaultSpecifier') declared.add(node.local.name)
    if ((node.type === 'FunctionDeclaration' || node.type === 'FunctionExpression') && node.id) declared.add(node.id.name)
    if (node.type === 'VariableDeclarator') collect(node.id)
    if (node.type === 'FunctionDeclaration' || node.type === 'FunctionExpression' || node.type === 'ArrowFunctionExpression') node.params.forEach(collect)
    if (node.type === 'CatchClause' && node.param) collect(node.param)
    if (node.type === 'Identifier') {
      const isProp = parent && ((parent.type === 'MemberExpression' && key === 'property' && !parent.computed) || (parent.type === 'Property' && key === 'key' && !parent.computed && !parent.shorthand) || parent.type === 'LabeledStatement' || parent.type === 'BreakStatement' || parent.type === 'ContinueStatement' || (parent.type === 'MethodDefinition' && key === 'key') || parent.type === 'ExportSpecifier')
      if (!isProp) refs.set(node.name, (refs.get(node.name) || 0) + 1)
    }
    for (const [k, v] of Object.entries(node)) {
      if (Array.isArray(v)) v.forEach((child) => walk(child, node, k))
      else if (v && typeof v.type === 'string') walk(v, node, k)
    }
  }
  // eslint-disable-next-line no-inner-declarations
  function collect(pattern) {
    if (!pattern) return
    if (pattern.type === 'Identifier') declared.add(pattern.name)
    else if (pattern.type === 'ObjectPattern') pattern.properties.forEach((p) => collect(p.value || p.argument))
    else if (pattern.type === 'ArrayPattern') pattern.elements.forEach(collect)
    else if (pattern.type === 'RestElement') collect(pattern.argument)
    else if (pattern.type === 'AssignmentPattern') collect(pattern.left)
  }
  walk(ast, null, null)
  const missing = [...refs.keys()].filter((name) => !declared.has(name) && !globals.has(name))
  if (missing.length) problems.push(`${mod}: ${missing.join(', ')}`)
}
assert.deepEqual(problems, [])
})
