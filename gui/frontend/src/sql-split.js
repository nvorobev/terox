// Splits an editor buffer into SQL statements without a full parser: a top-level
// `;` ends a statement, and semicolons inside strings, quoted identifiers,
// dollar-quoted bodies and comments are ignored.

function lineEnd(text, from) {
  while (from < text.length && text[from] !== '\n' && text[from] !== '\r') from++
  return from
}

// An escape literal continues across a newline before the next quote.
// A -- comment can precede the newline; a block comment breaks continuation.
export function quotedEnd(source, open, escapes) {
  const quote = source[open]
  let i = open + 1
  while (i < source.length) {
    if (escapes && source[i] === '\\') { i += 2; continue }
    if (source[i++] !== quote) continue
    if (source[i] === quote) { i++; continue }
    if (escapes) {
      let next = i, newline = false
      while (next < source.length) {
        if (source.startsWith('--', next)) next = lineEnd(source, next)
        else if (/[ \t\f\r\n]/.test(source[next])) {
          if (/[\r\n]/.test(source[next])) newline = true
          next++
        } else break
      }
      if (newline && source[next] === quote) { i = next + 1; continue }
    }
    return i
  }
  return source.length
}

function hasCode(text) {
  for (let i = 0; i < text.length;) {
    const ch = text[i], next = text[i + 1]
    if (/\s/.test(ch)) { i++; continue }
    if (ch === '-' && next === '-') {
      i = lineEnd(text, i)
      continue
    }
    if (ch === '/' && next === '*') {
      let depth = 1
      i += 2
      while (i < text.length && depth) {
        if (text.startsWith('/*', i)) { depth++; i += 2 } else if (text.startsWith('*/', i)) { depth--; i += 2 } else i++
      }
      continue
    }
    return true
  }
  return false
}

export function splitStatements(source) {
  const out = []
  const length = source.length
  let start = 0
  const push = (end) => {
    let from = start, to = end
    while (from < to && /\s/.test(source[from])) from++
    while (to > from && /\s/.test(source[to - 1])) to--
    if (to > from && hasCode(source.slice(from, to))) out.push({ from, to, text: source.slice(from, to) })
  }
  for (let i = 0; i < length;) {
    const char = source[i], next = source[i + 1]
    if (char === '-' && next === '-') {
      i = lineEnd(source, i)
    } else if (char === '/' && next === '*') {
      let depth = 1
      i += 2
      while (i < length && depth) {
        if (source.startsWith('/*', i)) { depth++; i += 2 } else if (source.startsWith('*/', i)) { depth--; i += 2 } else i++
      }
    } else if (char === "'" || char === '"') {
      const escapes = char === "'" && /[eE]/.test(source[i - 1] || '') && !/[A-Za-z0-9_$\u0080-\uFFFF]/.test(source[i - 2] || '')
      i = quotedEnd(source, i, escapes)
    } else if (char === '$' && !/[A-Za-z0-9_$\u0080-\uFFFF]/.test(source[i - 1] || '')) {
      const tag = /^\$(?:[A-Za-z_\u0080-\uFFFF][A-Za-z0-9_\u0080-\uFFFF]*)?\$/.exec(source.slice(i))
      if (tag) {
        const end = source.indexOf(tag[0], i + tag[0].length)
        i = end < 0 ? length : end + tag[0].length
      } else i++
    } else if (char === ';') {
      push(i)
      start = ++i
    } else i++
  }
  push(length)
  return out
}

// The statement the cursor is in; right after a `;` it is still the statement
// that semicolon closes.
export function statementAt(source, position) {
  const statements = splitStatements(source)
  if (!statements.length) return null
  return statements.find((item) => position >= item.from && position <= item.to)
    || [...statements].reverse().find((item) => item.from <= position)
    || statements[0]
}
