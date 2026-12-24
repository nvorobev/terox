function decimal(value) {
  if (value === '-Inf' || value === '-Infinity') return { special: -1 }
  if (value === '+Inf' || value === 'Infinity' || value === '+Infinity') return { special: 1 }
  if (value === 'NaN') return { special: 2 }
  const match = String(value).match(/^([+-]?)(\d+(?:\.\d*)?|\.\d+)(?:[eE]([+-]?\d+))?$/)
  if (!match) return null
  const digits = match[2].replace('.', '').replace(/^0+/, '')
  const exponent = BigInt(match[3] || 0) - BigInt((match[2].split('.')[1] || '').length)
  return { digits, exponent, sign: !digits ? 0 : match[1] === '-' ? -1 : 1 }
}

export function compareCells(a, b) {
  const left = decimal(a), right = decimal(b)
  if (!left || !right) {
    if (left || right) return left ? -1 : 1
    return String(a).localeCompare(String(b), 'ru')
  }
  if (left.special || right.special) return (left.special || 0) - (right.special || 0)
  if (left.sign !== right.sign) return left.sign - right.sign
  if (!left.sign) return 0
  const leftOrder = BigInt(left.digits.length) + left.exponent, rightOrder = BigInt(right.digits.length) + right.exponent
  if (leftOrder !== rightOrder) return (leftOrder < rightOrder ? -1 : 1) * left.sign
  const length = Math.max(left.digits.length, right.digits.length)
  const l = left.digits.padEnd(length, '0'), r = right.digits.padEnd(length, '0')
  return (l < r ? -1 : l > r ? 1 : 0) * left.sign
}

// PostgreSQL timestamptz only. Convert the seconds, keeping the six
// fractional digits that a JS Date alone would round away.
export function instantKey(value, type) {
  if (value == null || !type?.startsWith('1184:')) return value
  const match = /^(-?\d{4,6})(-\d\d-\d\d) (\d\d:\d\d:\d\d)(?:\.(\d+))?([+-]\d\d:\d\d)$/.exec(value)
  if (!match) return value
  // Gregorian dates repeat every 400 years. Shift into a safe Date range,
  // then restore the cycle after UTC conversion (which can change the year).
  const shift = Math.floor((Number(match[1]) - 2000) / 400) * 400
  const seconds = Date.parse((Number(match[1]) - shift) + match[2] + 'T' + match[3] + match[5])
  if (!Number.isFinite(seconds)) return value
  const iso = new Date(seconds).toISOString()
  const year = Number(iso.slice(0, 4)) + shift
  return (year < 0 ? '-' : '') + String(Math.abs(year)).padStart(4, '0') + iso.slice(4, 19) + '.' + (match[4] || '').padEnd(6, '0') + 'Z'
}

function instantOrderKey(value, type) {
  const key = instantKey(value, type)
  if (key == null || !/^(1082|1114|1184):/.test(type)) return key
  if (/^-infinity$/i.test(key)) return '0'
  if (/^\+?infinity$/i.test(key)) return '2'
  return key.replace(/^(-?\d{4,7})-/, (_, year) => '1' + String(Number(year) + 100000).padStart(7, '0') + '-')
}

// pgx renders intervals as "[M mon] [D day] [-]HH:MM:SS[.ffffff]".
// Components can have independent signs; PostgreSQL compares a month as 30 days.
function intervalMicros(value) {
  const m = /^(?:(-?\d+) mon )?(?:(-?\d+) day )?(-?)(\d+):(\d\d):(\d\d)(?:\.(\d{1,6}))?$/.exec(value)
  if (!m) return null
  const days = BigInt(m[1] || 0) * 30n + BigInt(m[2] || 0)
  const seconds = BigInt(m[4]) * 3600n + BigInt(m[5]) * 60n + BigInt(m[6])
  const clock = seconds * 1000000n + BigInt((m[7] || '').padEnd(6, '0'))
  return days * 86400000000n + (m[3] ? -clock : clock)
}

export function sortGridRows(rows, sort, types) {
  if (!sort) return rows
  if (types?.[sort.column]?.startsWith('1186:')) {
    const keyed = rows.map(row => ({ row, us: intervalMicros(row[sort.column]) }))
    if (keyed.every(({ row, us }) => us !== null || row[sort.column] == null)) {
      return keyed.sort(({ us: a }, { us: b }) => {
        if (a === b) return 0
        if (a === null || b === null) return a === null ? 1 : -1
        return (a < b ? -1 : 1) * sort.direction
      }).map(item => item.row)
    }
  }
  const numericColumn = rows.every(row => row[sort.column] == null || decimal(row[sort.column]))
  return rows.map((row, index) => ({ row, index, key: instantOrderKey(row[sort.column], types?.[sort.column]) })).sort((a, b) => {
    const left = a.key, right = b.key
    if (left == null || right == null) return left == null && right == null ? a.index - b.index : left == null ? 1 : -1
    const order = numericColumn ? compareCells(left, right) : String(left).localeCompare(String(right), 'ru')
    return order * sort.direction || a.index - b.index
  }).map(item => item.row)
}

export function prepareGridView(view, columns, response) {
  if (!view.columns || view.columns.length !== columns.length || view.columns.some((name, index) => name !== columns[index])) {
    view.columns = [...columns]
    view.widths = {}; view.sort = null; view.selection = null
  }
  if (view.response !== response) { view.response = response; view.selection = null }
  return view
}

// Preserve numeric and string lexemes: JSON.parse/stringify would round bigint
// IDs and NUMERIC values embedded in JSON. Parsing here only validates syntax.
export function formatCellValue(value) {
  const source = value == null ? 'NULL' : typeof value === 'object' ? JSON.stringify(value, null, 2) : String(value)
  if (!/^\s*[\[{]/.test(source)) return source
  try { JSON.parse(source) } catch { return source }
  const tokens = source.match(/"(?:\\.|[^"\\])*"|[{}\[\],:]|[^\s{}\[\],:]+/g)
  let depth = 0, result = ''
  const newline = () => '\n' + '  '.repeat(depth)
  tokens.forEach((token, index) => {
    if (token === '{' || token === '[') {
      result += token; depth++
      if (tokens[index + 1] !== '}' && tokens[index + 1] !== ']') result += newline()
    } else if (token === '}' || token === ']') {
      depth--
      if (tokens[index - 1] !== '{' && tokens[index - 1] !== '[') result += newline()
      result += token
    } else if (token === ',') result += ',' + newline()
    else if (token === ':') result += ': '
    else result += token
  })
  return result
}

export function selectionBounds(selection) {
  if (!selection) return null
  return { top: Math.min(selection.anchor.row, selection.end.row), bottom: Math.max(selection.anchor.row, selection.end.row), left: Math.min(selection.anchor.col, selection.end.col), right: Math.max(selection.anchor.col, selection.end.col) }
}

export function selectionTSV(rows, selection) {
  const bounds = selectionBounds(selection)
  if (!bounds) return ''
  const cell = value => {
    const text = value == null ? '' : typeof value === 'object' ? JSON.stringify(value) : String(value)
    return /[\t\n\r"]/.test(text) ? `"${text.replaceAll('"', '""')}"` : text
  }
  return rows.slice(bounds.top, bounds.bottom + 1).map(row => row.slice(bounds.left, bounds.right + 1).map(cell).join('\t')).join('\n')
}

// Default width of a column nobody has resized yet: wide enough for the header
// and the first rows, but never so wide that one JSON cell hides the others.
export function autoColumnWidth(name, rows, column) {
  let longest = String(name ?? '').length + 3
  for (const row of rows.slice(0, 80)) {
    const cell = row[column]
    const length = cell == null ? 4 : (typeof cell === 'object' ? JSON.stringify(cell) : String(cell)).length
    if (length > longest) longest = length
  }
  return Math.max(72, Math.min(420, Math.round(longest * 7.3 + 26)))
}

// Rows of a virtual grid that must exist in the DOM for a scroll position:
// the visible ones plus an overscan above and below.
export function visibleRange(scrollTop, viewportHeight, total, rowHeight, overscan = 40) {
  if (total <= 0) return { start: 0, end: 0 }
  const first = Math.floor(Math.max(0, scrollTop) / rowHeight)
  const count = Math.ceil(Math.max(viewportHeight, rowHeight) / rowHeight)
  const start = Math.max(0, first - overscan)
  const end = Math.min(total, first + count + overscan)
  return { start: Math.min(start, end), end }
}

const numericCell = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/

// Limit exponent expansion for arbitrary text selected in the grid.
function exactDecimal(text) {
  const part = decimal(text)
  if (!part || part.special || part.exponent < -16383n || part.exponent > 131072n) return null
  return { value: BigInt(part.sign) * BigInt(part.digits || '0'), scale: -Number(part.exponent) }
}

function formatScaled(value, scale) {
  const negative = value < 0n
  let digits = (negative ? -value : value).toString().padStart(scale + 1, '0')
  let text = scale ? `${digits.slice(0, -scale)}.${digits.slice(-scale)}` : digits
  if (scale) text = text.replace(/\.?0+$/, '')
  return `${negative ? '-' : ''}${text}`
}

// Count, sum, average, min and max of the selected cells, like the status bar
// of a spreadsheet. Sums are exact (BigInt decimals), so ids and money are
// never rounded; min and max compare the original text numerically.
export function selectionStats(rows, selection) {
  const bounds = selectionBounds(selection)
  if (!bounds) return null
  let cells = 0, numeric = 0, min = null, max = null, scale = 0, total = 0n
  for (let r = bounds.top; r <= bounds.bottom && r < rows.length; r++) {
    for (let c = bounds.left; c <= bounds.right; c++) {
      cells++
      const value = rows[r]?.[c]
      if (value == null || !numericCell.test(String(value).trim())) continue
      const text = String(value).trim()
      const part = exactDecimal(text)
      if (!part) continue
      numeric++
      if (part.scale > scale) {
        total *= 10n ** BigInt(part.scale - scale)
        scale = part.scale
      }
      total += part.value * 10n ** BigInt(scale - part.scale)
      if (min === null || compareCells(text, min) < 0) min = text
      if (max === null || compareCells(text, max) > 0) max = text
    }
  }
  if (!numeric) return { cells, numeric }
  const sum = formatScaled(total, scale)
  const count = BigInt(numeric)
  // Extra places cover any terminating mean of a grid-sized selection.
  const precision = 24
  const scaled = total * 10n ** BigInt(precision)
  const rounded = scaled + (scaled < 0n ? -count : count) / 2n
  const approx = scaled % count !== 0n
  const avg = (approx ? '≈' : '') + formatScaled(rounded / count, scale + precision)
  return { cells, numeric, sum, avg, min, max }
}
