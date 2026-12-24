// Terox Desktop — assist. Help inside the SQL editor: the statement ⌘↵ will
// run, problems found before running, column types on hover, ⌘B to a table's
// structure and JOIN conditions from foreign keys.
import { StateField, StateEffect } from '@codemirror/state'
import { EditorView, Decoration, ViewPlugin, hoverTooltip } from '@codemirror/view'
import { statementAt, splitStatements } from './sql-split.js'
import { DiagnoseSQL, ForeignKeys, RelationColumns } from '../wailsjs/go/main/App'
import { byteOffsetToCodeUnit } from './editor.js'
import { state } from './state.js'
import { showTableInfo } from './structure.js'
import { escapeHTML, plural } from './ui.js'

// ---------- statement under the cursor ----------
const currentStatementMark = Decoration.mark({ class: 'cm-current-statement' })

const statementHighlight = ViewPlugin.fromClass(class {
  constructor(view) { this.decorations = this.build(view) }
  update(update) { if (update.docChanged || update.selectionSet) this.decorations = this.build(update.view) }
  build(view) {
    const selection = view.state.selection.main
    if (!selection.empty) return Decoration.none
    const source = view.state.doc.toString()
    const statements = splitStatements(source)
    if (statements.length < 2) return Decoration.none
    const pos = selection.head
    const statement = statements.find((item) => pos >= item.from && pos <= item.to + 1)
      || [...statements].reverse().find((item) => item.to <= pos)
      || statements[0]
    return statement ? Decoration.set([currentStatementMark.range(statement.from, statement.to)]) : Decoration.none
  }
}, { decorations: (plugin) => plugin.decorations })

// ---------- diagnostics ----------
const DIAGNOSTIC_TEXT = {
  'unqualified-write': 'Запрос изменит все строки таблицы: нет WHERE',
  'limit-without-order-by': 'LIMIT без ORDER BY вернёт случайные строки — на каждом шарде свои',
  'not-in-nullable': 'NOT IN с подзапросом: если подзапрос вернёт NULL, результат будет пустым. Надёжнее NOT EXISTS',
  'select-star': 'SELECT * тянет все колонки — на широких таблицах это медленно',
  'cartesian-product': 'Таблицы через запятую без условия связи — декартово произведение',
  'unknown-relation': 'Таблицы «%s» нет в каталоге выбранных шардов',
  'unknown-schema': 'Схемы в «%s» нет в каталоге выбранных шардов',
}

const setDiagnostics = StateEffect.define()

const diagnosticField = StateField.define({
  create: () => Decoration.none,
  update(decorations, transaction) {
    decorations = decorations.map(transaction.changes)
    for (const effect of transaction.effects) if (effect.is(setDiagnostics)) decorations = effect.value
    return decorations
  },
  provide: (field) => EditorView.decorations.from(field),
})

function diagnosticText(item) {
  const text = DIAGNOSTIC_TEXT[item.code]
  if (!text) return item.message
  return text.replace('%s', item.subject || '')
}

let diagnoseTimer = 0
// Runs the CLI's \lint rules on every statement after typing pauses. It reads
// the catalog already loaded for completion and never queries the database.
function scheduleDiagnostics(view) {
  clearTimeout(diagnoseTimer)
  diagnoseTimer = setTimeout(async () => {
    if (!view.dom.isConnected) return
    const source = view.state.doc.toString()
    const statements = splitStatements(source)
    let result
    try { result = await DiagnoseSQL({ service: state.service, storage: state.storage, selector: state.selector || 'all', statements: statements.map((item) => item.text) }) } catch (_) { return }
    if (!view.dom.isConnected || view.state.doc.toString() !== source) return
    const ranges = []
    statements.forEach((statement, index) => {
      for (const item of result?.[index] || []) {
        if (item.severity === 'info' && item.code === 'select-star') continue
        let from = statement.from + byteOffsetToCodeUnit(statement.text, item.start)
        let to = statement.from + byteOffsetToCodeUnit(statement.text, item.end)
        if (to <= from) { from = statement.from; to = Math.min(statement.to, statement.from + statement.text.indexOf(' ') + 1 || statement.to) }
        const level = item.severity === 'error' ? 'error' : item.severity === 'warning' ? 'warning' : 'info'
        ranges.push(Decoration.mark({ class: `cm-diagnostic cm-diagnostic-${level}`, attributes: { title: diagnosticText(item) } }).range(from, to))
      }
    })
    ranges.sort((a, b) => a.from - b.from || a.to - b.to)
    view.dispatch({ effects: setDiagnostics.of(Decoration.set(ranges, true)) })
  }, 500)
}

const diagnosticsOnChange = EditorView.updateListener.of((update) => { if (update.docChanged) scheduleDiagnostics(update.view) })

// ---------- tables of a statement ----------
const identifier = String.raw`(?:"(?:[^"]|"")+"|[A-Za-z_][\w$]*)`
const tableRef = new RegExp(String.raw`\b(?:from|join|update|into)\s+(${identifier}(?:\.${identifier})?)(?:\s+(?:as\s+)?(?!(?:on|where|join|left|right|inner|full|cross|natural|using|set|group|order|limit|union|values|lateral)\b)(${identifier}))?`, 'gi')
const unquote = (name) => /^"/.test(name) ? name.slice(1, -1).replaceAll('""', '"') : name.toLowerCase()

// Tables a statement reads, with their aliases, from FROM/JOIN/UPDATE/INTO.
function statementScope(text) {
  const scope = []
  for (const match of text.matchAll(tableRef)) {
    const parts = match[1].match(new RegExp(identifier, 'g')).map(unquote)
    const [schema, name] = parts.length > 1 ? parts : ['', parts[0]]
    scope.push({ schema, name, alias: match[2] ? unquote(match[2]) : '' })
  }
  return scope
}

// A table of the loaded catalog by name; an unqualified name prefers public.
function findRelation(schema, name) {
  const schemas = state.databaseTree?.schemas || []
  const lookup = (schemaName) => schemas.find((item) => item.name === schemaName)?.relations.find((relation) => relation.name === name)
  if (schema) return lookup(schema)
  return lookup('public') || schemas.map((item) => item.relations.find((relation) => relation.name === name)).find(Boolean)
}

async function relationColumns(relation) {
  if (!relation.columns?.length) {
    try { relation.columns = await RelationColumns({ service: state.service, storage: state.storage, selector: state.selector }, relation.schema, relation.name) } catch (_) { relation.columns = [] }
  }
  return relation.columns || []
}

function wordAt(view, pos) {
  const line = view.state.doc.lineAt(pos)
  const text = line.text
  let from = pos - line.from, to = from
  while (from > 0 && /[\w$."]/.test(text[from - 1])) from--
  while (to < text.length && /[\w$"]/.test(text[to])) to++
  if (from === to) return null
  return { text: text.slice(from, to), from: line.from + from, to: line.from + to }
}

function resolveWord(view, pos) {
  const word = wordAt(view, pos)
  if (!word) return null
  const source = view.state.doc.toString()
  const statement = statementAt(source, pos)
  const scope = statement ? statementScope(statement.text) : []
  const parts = word.text.split('.').map(unquote).filter(Boolean)
  return { word, scope, parts }
}

// ---------- hover: column type / table ----------
const typeHover = hoverTooltip(async (view, pos) => {
  if (!state.databaseTree) return null
  const found = resolveWord(view, pos)
  if (!found) return null
  const { word, scope, parts } = found
  let relation = null, column = null
  const refOf = (name) => scope.find((item) => item.alias === name || item.name === name)
  if (parts.length === 1) {
    const ref = refOf(parts[0])
    if (ref) relation = findRelation(ref.schema, ref.name)
    if (!relation) {
      for (const item of scope.slice(0, 4)) {
        const candidate = findRelation(item.schema, item.name)
        const hit = candidate && (await relationColumns(candidate)).find((col) => col.name === parts[0])
        if (hit) { relation = candidate; column = hit; break }
      }
    }
    if (!relation) relation = findRelation('', parts[0])
  } else {
    const owner = parts[parts.length - 2], last = parts[parts.length - 1]
    const ref = refOf(owner)
    if (ref) {
      const candidate = findRelation(ref.schema, ref.name)
      column = candidate && (await relationColumns(candidate)).find((col) => col.name === last)
      if (column) relation = candidate
    }
    if (!relation) relation = findRelation(owner, last)
  }
  if (!relation) return null
  const columns = column ? null : await relationColumns(relation)
  return {
    pos: word.from, end: word.to, above: true,
    create() {
      const dom = document.createElement('div')
      dom.className = 'cm-type-hover'
      dom.innerHTML = column
        ? `<b>${escapeHTML(column.name)}</b> <code>${escapeHTML(column.type)}</code><small>${escapeHTML(relation.schema)}.${escapeHTML(relation.name)}</small>`
        : `<b>${escapeHTML(relation.schema)}.${escapeHTML(relation.name)}</b> <small>${relation.kind === 'v' ? 'представление' : 'таблица'} · ${columns.length} ${plural(columns.length, 'колонка', 'колонки', 'колонок')} · ⌘B — структура</small>`
      return { dom }
    },
  }
}, { hoverTime: 350 })

// ---------- ⌘B: go to the table under the cursor ----------
function goToTable(view) {
  const found = resolveWord(view, view.state.selection.main.head)
  if (!found || !state.databaseTree) return false
  const { scope, parts } = found
  const ref = parts.length === 1 ? scope.find((item) => item.alias === parts[0] || item.name === parts[0]) : null
  const relation = ref ? findRelation(ref.schema, ref.name) : parts.length > 1 ? findRelation(parts[parts.length - 2], parts[parts.length - 1]) || findRelation('', parts[parts.length - 2]) : findRelation('', parts[0])
  if (!relation) return false
  showTableInfo(relation.schema, relation.name)
  return true
}

// ---------- JOIN … ON: conditions from foreign keys ----------
const fkCache = new Map()

async function foreignKeysOf(relation) {
  const key = `${state.service}/${state.storage}/${relation.schema}.${relation.name}`
  if (fkCache.has(key)) return fkCache.get(key)
  try {
    const fks = await ForeignKeys({ service: state.service, storage: state.storage, selector: state.selector }, relation.schema, relation.name)
    if (fkCache.size > 200) fkCache.clear()
    fkCache.set(key, fks || [])
    return fks || []
  } catch (_) {
    return []
  }
}

const regName = (schema, name) => (schema === 'public' ? [name, `public.${name}`] : [`${schema}.${name}`])

// Offers "o.customer_id = c.id" right after "JOIN … ON".
async function joinCompletion(context) {
  const source = context.state.doc.toString()
  const statement = statementAt(source, context.pos)
  if (!statement) return null
  const before = source.slice(statement.from, context.pos)
  if (!/\bjoin\s+\S+(?:\s+(?:as\s+)?\w+)?\s+on\s+[\w.]*$/i.test(before)) return null
  const scope = statementScope(before)
  if (scope.length < 2) return null
  const joined = scope[scope.length - 1]
  const joinedRelation = findRelation(joined.schema, joined.name)
  if (!joinedRelation) return null
  const keys = await foreignKeysOf(joinedRelation)
  const refName = (item) => item.alias || item.name
  const options = []
  for (const other of scope.slice(0, -1)) {
    const otherRelation = findRelation(other.schema, other.name)
    if (!otherRelation) continue
    const joinedNames = regName(joinedRelation.schema, joinedRelation.name), otherNames = regName(otherRelation.schema, otherRelation.name)
    for (const fk of keys) {
      let left, right
      if (joinedNames.includes(fk.table) && otherNames.includes(fk.refTable)) { left = [joined, fk.columns]; right = [other, fk.refColumns] }
      else if (otherNames.includes(fk.table) && joinedNames.includes(fk.refTable)) { left = [joined, fk.refColumns]; right = [other, fk.columns] }
      else continue
      const condition = left[1].map((column, index) => `${refName(left[0])}.${column} = ${refName(right[0])}.${right[1][index]}`).join(' AND ')
      options.push({ label: condition, type: 'keyword', detail: `FK ${fk.name}`, boost: 10 })
    }
  }
  if (!options.length) return null
  const word = context.matchBefore(/[\w.]*/)
  return { from: word ? word.from : context.pos, options, validFor: /^[\w.]*$/ }
}

function editorAssists() {
  return [statementHighlight, diagnosticField, diagnosticsOnChange, typeHover]
}

export { DIAGNOSTIC_TEXT, currentStatementMark, diagnoseTimer, diagnosticField, diagnosticText, diagnosticsOnChange, editorAssists, findRelation, fkCache, foreignKeysOf, goToTable, identifier, joinCompletion, regName, relationColumns, resolveWord, scheduleDiagnostics, setDiagnostics, statementHighlight, statementScope, tableRef, typeHover, unquote, wordAt }
