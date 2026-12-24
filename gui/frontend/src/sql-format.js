// A conservative SQL formatter. It only changes whitespace and the case of
// keywords: strings, quoted identifiers, dollar-quoted bodies, comments and
// operator runs are copied verbatim, so the formatted text lexes to the same
// statement.

import { quotedEnd } from './sql-split.js'

const KEYWORDS = new Set(`select from where group by having order limit offset fetch union all except intersect distinct on as and or not in is null
true false like ilike similar between exists any some case when then else end join inner left right full outer cross natural lateral using
insert into values update set delete returning with recursive create table index unique concurrently if alter add column drop constraint
primary key foreign references default check view materialized temporary temp truncate explain analyze verbose asc desc nulls first last
over partition filter within window range rows preceding following unbounded current row conflict do nothing begin commit rollback
array time zone without ordinality excluded no interval cast only for share skip locked nowait vacuum reindex grant revoke to analyse comment cascade restrict schema type extension
function returns language trigger before after each execute procedure call`.split(/\s+/))

const JOIN_PREFIX = new Set(['inner', 'left', 'right', 'full', 'cross', 'natural'])
// A word before "(" that is syntax, not a function call, keeps its space.
const SPACED_BEFORE_PAREN = new Set(['in', 'and', 'or', 'not', 'on', 'using', 'as', 'values', 'exists', 'any', 'some', 'all', 'over', 'filter', 'from', 'where', 'select', 'by', 'when', 'then', 'else', 'union', 'join', 'into', 'table', 'references', 'check', 'key', 'unique', 'distinct', 'returning', 'having', 'like', 'ilike', 'between', 'is', 'set', 'limit', 'offset', 'case', 'with', 'recursive', 'lateral', 'partition', 'conflict', 'index'])

export function tokenize(source) {
  const tokens = []
  const length = source.length
  for (let i = 0; i < length;) {
    const char = source[i], next = source[i + 1]
    if (/\s/.test(char)) { i++; continue }
    let end = i
    let type, tag
    if (char === '-' && next === '-') {
      end = i + 2
      while (end < length && source[end] !== '\n' && source[end] !== '\r') end++
      type = 'line-comment'
    } else if (char === '/' && next === '*') {
      let depth = 1
      end = i + 2
      while (end < length && depth) {
        if (source.startsWith('/*', end)) { depth++; end += 2 } else if (source.startsWith('*/', end)) { depth--; end += 2 } else end++
      }
      type = 'comment'
    } else if (char === "'" || char === '"' || (/[eEbBxXnN]/.test(char) && next === "'") || (/[uU]/.test(char) && next === '&' && ["'", '"'].includes(source[i + 2]))) {
      let open = i
      while (source[open] !== "'" && source[open] !== '"') open++
      const quote = source[open]
      const escapes = quote === "'" && /[eE]/.test(char) && open > i
      end = quotedEnd(source, open, escapes)
      type = quote === "'" ? 'string' : 'identifier'
    } else if (char === '$' && (tag = /^\$(?:[A-Za-z_\u0080-\uFFFF][A-Za-z0-9_\u0080-\uFFFF]*)?\$/.exec(source.slice(i))?.[0])) {
      const close = source.indexOf(tag, i + tag.length)
      end = close < 0 ? length : close + tag.length
      type = 'string'
    } else if (char === '$' && /[0-9]/.test(next || '')) {
      end = i + 1
      while (end < length && /[0-9]/.test(source[end])) end++
      type = 'number'
    } else if (/[A-Za-z_\u0080-￿]/.test(char)) {
      end = i + 1
      while (end < length && /[A-Za-z0-9_$\u0080-￿]/.test(source[end])) end++
      type = 'word'
    } else if (/[0-9]/.test(char) || (char === '.' && /[0-9]/.test(next || ''))) {
      end = i + 1
      while (end < length && /[0-9A-Za-z_.]/.test(source[end])) {
        if (/[eE]/.test(source[end]) && /[+-]/.test(source[end + 1] || '')) end++
        end++
      }
      type = 'number'
    } else if (char === ':' && /[a-zA-Z_]/.test(next || '')) {
      end = i + 2
      while (end < length && /[a-zA-Z0-9_]/.test(source[end])) end++
      type = 'parameter'
    } else if (char === ':' && next === ':') {
      end = i + 2; type = 'cast'
    } else if ('(),;.[]'.includes(char)) {
      end = i + 1; type = char
    } else {
      end = i + 1
      // An operator run stops before a comment opener so "--" and "/*" stay comments.
      while (end < length && /[-+*/<>=~!@#%^&|?:]/.test(source[end]) && !(source[end] === '-' && source[end + 1] === '-') && !(source[end] === '/' && source[end + 1] === '*') && !(source[end] === ':' && /[:a-zA-Z_]/.test(source[end + 1] || ''))) end++
      // PostgreSQL itself ends an operator before a trailing + or - unless the
      // operator contains one of ~ ! @ # % ^ & | ? — so "=-1" is "=" and "-1".
      if (end - i > 1 && !/[~!@#%^&|?]/.test(source.slice(i, end))) {
        while (end - i > 1 && /[+-]/.test(source[end - 1])) end--
      }
      type = 'operator'
    }
    tokens.push({ type, text: source.slice(i, end), start: i })
    i = end
  }
  return tokens
}

// Commas in calls, arrays and subqueries do not separate the outer SELECT fields.
function groupTokens(tokens) {
  const root = [], stack = [{ items: root }]
  for (const token of tokens) {
    const parent = stack.at(-1)
    if (token.type === ')' || token.type === ']') {
      if (parent.close !== token.type) return null
      stack.pop()
      continue
    }
    const node = { ...token, word: token.type === 'word' ? token.text.toLowerCase() : '' }
    parent.items.push(node)
    if (token.type === '(' || token.type === '[') {
      node.items = []
      node.close = token.type === '(' ? ')' : ']'
      stack.push(node)
    }
  }
  return stack.length === 1 ? root : null
}

// Only INSERT and VALUES keep short lists inline. Nested groups are single items.
function wideList(items) {
  let commas = 0
  for (const { type } of items) {
    if (type === ',' && ++commas === 3) return true
  }
  return false
}

export function formatSQL(source) {
  const tokens = tokenize(source)
  const root = groupTokens(tokens)
  if (!root?.length) return source
  const lines = []
  let line = '', indent = 0
  const flush = (level) => {
    if (line) lines.push(line)
    line = ''
    indent = level
  }
  const emit = (text, glue = false) => {
    if (!line) line = '\t'.repeat(indent)
    else if (!glue && !line.endsWith('(') && !line.endsWith('[')) line += ' '
    line += text
  }

  function block(items, base, mode = 'query') {
    const query = mode === 'query'
    let clause = '', list = mode === 'list', between = false, unary = false, cases = 0
    let level = base
    const start = (name, vertical = false) => {
      clause = name
      list = vertical
      between = false
      level = base
      flush(level)
    }
    const body = () => { level = base + 1; flush(level) }
    for (let i = 0; i < items.length; i++) {
      const token = items[i], { type, word } = token
      const prev = items[i - 1], before = prev?.word, next = items[i + 1]?.word
      if (type === ';') {
        emit(';', true)
        flush(base)
        if (i + 1 < items.length) lines.push('')
        level = base
        clause = ''
        list = between = unary = false
        cases = 0
        continue
      }
      if (type === 'line-comment' || type === 'comment') {
        emit(token.text)
        if (type === 'line-comment') flush(level)
        unary = false
        continue
      }
      if (type === ',') {
        emit(',', true)
        if (list) flush(level)
        unary = false
        continue
      }
      if (token.items) {
        const first = token.items.find(t => t.type !== 'comment' && t.type !== 'line-comment')?.word
        const cte = clause === 'with' && (before === 'as' || before === 'materialized')
        const insert = clause === 'insert' && !['operator', 'cast'].includes(prev?.type)
        const values = clause === 'values' && (before === 'values' || prev?.type === ',')
        const wide = (insert || values) && wideList(token.items)
        const sub = cte || first === 'select' || first === 'with'
        const predicate = !sub && !wide && token.items.some(t => t.word === 'or' || t.word === 'and') &&
          ['where', 'having', 'on', 'and', 'or', 'not'].includes(before)
        const multiline = sub || wide || predicate
        const call = (prev?.type === 'word' && !SPACED_BEFORE_PAREN.has(before)) || prev?.type === 'identifier'
        if (cte || wide) flush(level)
        emit(token.text, type === '[' || unary || (!insert && !values && call))
        if (multiline) flush(level + 1)
        const compactValues = values && token.items.every(t => !t.items && t.text.length <= 16) &&
          token.items.reduce((n, t) => n + t.text.length + 1, 0) <= 90
        const child = sub ? 'query' : wide && !compactValues ? 'list' : predicate ? 'predicate' : 'inline'
        block(token.items, multiline ? level + 1 : level, child)
        if (multiline) flush(level)
        emit(token.close, true)
        if (clause === 'select' && list && before === 'on' && items[i - 2]?.word === 'distinct') body()
        unary = false
        continue
      }

      const keyword = KEYWORDS.has(word)
      const text = keyword ? word : token.text
      const qualified = prev?.type === '.' || prev?.type === 'cast'
      if (word === 'case') cases++
      if (word === 'end' && cases) cases--
      let splitAfter = false
      if (query && word && !qualified && !cases) {
        const distinctFrom = before === 'distinct' && (items[i - 2]?.word === 'is' || items[i - 2]?.word === 'not')
        const join = word === 'join' && !JOIN_PREFIX.has(before) && before !== 'outer'
        const joinPrefix = JOIN_PREFIX.has(word) && ['join', 'outer'].includes(next) && before !== 'natural'
        if (word === 'with' && next !== 'ordinality' && next !== 'time' && !clause) {
          start('with', true)
          splitAfter = next !== 'recursive'
        } else if (word === 'recursive' && before === 'with') splitAfter = true
        else if (word === 'select') {
          start('select', true)
          splitAfter = !['distinct', 'all'].includes(next)
        } else if (before === 'select' && list && (word === 'all' || word === 'distinct')) splitAfter = next !== 'on'
        else if (word === 'insert' || word === 'delete' || (word === 'update' && !['do','for','key'].includes(before))) start(word)
        else if (word === 'from' && before !== 'delete' && !distinctFrom) start('from')
        else if (word === 'set' && (clause === 'update' || clause === 'conflict')) {
          start('set', true)
          splitAfter = true
        } else if (word === 'on' && next === 'conflict') start('conflict')
        else if (word === 'on' && clause === 'join') {
          start('on')
          splitAfter = true
        } else if (join || joinPrefix) start('join')
        else if (['order','group'].includes(word) && next === 'by') start(word, true)
        else if (word === 'by' && ['order','group'].includes(before)) splitAfter = true
        else if (['where','having','returning','limit','offset'].includes(word)) {
          start(word, word === 'returning')
          splitAfter = true
        } else if (word === 'for' && ['update','share','no','key'].includes(next)) start('lock')
        else if (['union','intersect','except','values','window','fetch'].includes(word) && before !== 'as') start(word)
      }
      if (!cases && (query || mode === 'predicate')) {
        if (word === 'between') between = true
        if (word === 'and' && between) between = false
        else if ((word === 'and' || word === 'or') && (mode === 'predicate' || ['where','having','on'].includes(clause))) {
          const continues = Boolean(line)
          emit(text)
          if (continues) flush(level)
          unary = false
          continue
        }
      }
      // PostgreSQL concatenates adjacent string literals only across a newline.
      if (type === 'string' && prev?.type === 'string') {
        const gap = source.slice(prev.start + prev.text.length, token.start)
        if (/[\r\n]/.test(gap)) {
          emit(gap + text, true)
          continue
        }
      }
      const glue = qualified || type === '.' || type === 'cast' || (unary && type !== 'operator')
      emit(text, glue)
      unary = type === 'operator' && (text === '-' || text === '+') &&
        (!prev || prev.type === 'operator' || prev.type === ',' || KEYWORDS.has(before))
      if (splitAfter) body()
    }
  }

  block(root, 0)
  flush(0)
  const result = lines.join('\n') + (/\n$/.test(source) ? '\n' : '')
  // On incomplete input, joining tokens can create a comment or change an operator or parameter.
  const after = tokenize(result)
  if (tokens.length !== after.length || tokens.some((t, i) => t.type !== after[i].type ||
    (t.text !== after[i].text && !(t.type === 'word' && t.text.toLowerCase() === after[i].text)))) return source
  return result
}

// Selection boundaries can split a token.
// Formatting such a fragment in isolation can change the surrounding SQL.
export function formatSQLRange(source, from, to) {
  if (from === 0 && to === source.length) return formatSQL(source)
  const original = source.slice(from, to)
  const tokens = tokenize(source).filter(t => t.start < to && t.start + t.text.length > from)
  if (!tokens.length) return original
  const start = tokens[0].start
  const last = tokens.at(-1)
  const end = last.start + last.text.length
  if (start < from || end > to) return original
  return source.slice(from, start) + formatSQL(source.slice(start, end)) + source.slice(end, to)
}

// Positional parameters ($1, $2 …) become named ones (:p1, :p2 …) so the
// same safe binding as saved queries can fill them. Strings, comments and
// dollar-quoted bodies are left alone by the tokenizer.
export function positionalToNamed(source, labels) {
  let out = '', at = 0
  const tokens = tokenize(source)
  const names = new Set(tokens.filter(t => t.type === 'parameter').map(t => t.text))
  for (const token of tokens) {
    if (token.type !== 'number' || !/^\$\d+$/.test(token.text)) continue
    let name = 'p' + token.text.slice(1)
    while (names.has(':' + name)) name = '_' + name
    labels?.set(name, token.text)
    out += source.slice(at, token.start) + ':' + name
    at = token.start + token.text.length
  }
  return out + source.slice(at)
}
