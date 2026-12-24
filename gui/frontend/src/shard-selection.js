// Only shorten labels. Bare numbers can select a different shard by name.
export function displaySelector(selector) {
  return String(selector ?? '').replace(/^(\d+)\.\.\1$/, '$1')
}

export function updateShardSelection(selected, shards, position, checked, anchor, range = false, only = false) {
  if (only) return new Set([position])
  const next = new Set(selected)
  const from = shards.findIndex(shard => shard.position === anchor)
  const to = shards.findIndex(shard => shard.position === position)
  const positions = range && from >= 0 && to >= 0
    ? shards.slice(Math.min(from, to), Math.max(from, to) + 1).map(shard => shard.position)
    : [position]
  for (const value of positions) checked ? next.add(value) : next.delete(value)
  return next
}

export function filterShards(shards, query) {
  const needle = query.trim().toLowerCase()
  if (!needle || needle === 'all') return shards
  // Exact selectors take precedence over substring search, as in the CLI.
  if (/^[+-]?\d+$/.test(needle) || shards.some(shard => shard.label.toLowerCase() === needle) ||
      ((needle.includes('..') || needle.includes(',')) && /^[\d\s.,+-]+$/.test(needle))) {
    try {
      const positions = parseSelector(needle, shards)
      return shards.filter(shard => positions.has(shard.position))
    } catch { return [] }
  }
  return shards.filter(shard => `${shard.label} ${shard.database} ${shard.position}`.toLowerCase().includes(needle))
}

export function changeVisibleShards(selected, visible, mode) {
  const next = new Set(selected)
  for (const { position } of visible) {
    if (mode === 'none' || mode === false || (mode === 'invert' && next.has(position))) next.delete(position)
    else next.add(position)
  }
  return next
}

export function connectionHeight(height, desired) {
  return Math.round(Math.max(180, Math.min(height - 160, desired)))
}

function parseSelector(value, shards) {
  value = (value || '').trim()
  if (!shards.length) return new Set()
  if (!value || value.toLowerCase() === 'all') return new Set(shards.map((shard) => shard.position))
  const byLabel = shards.find((shard) => shard.label.toLowerCase() === value.toLowerCase())
  if (!value.includes('..') && !value.includes(',') && byLabel) return new Set([byLabel.position])
  const selected = new Set()
  for (const tokenValue of value.split(',')) {
    const token = tokenValue.trim()
    if (!token) continue
    if (token.includes('..')) {
      const [fromText, toText] = token.split('..')
      const from = Number(fromText), to = Number(toText)
      if (!/^[+-]?\d+\s*\.\.\s*[+-]?\d+$/.test(token) || from < 0 || from > to || to >= shards.length) throw new Error(`Неверный диапазон: ${token}`)
      for (let value = from; value <= to; value++) selected.add(value)
    } else {
      const position = Number(token)
      if (!/^[+-]?\d+$/.test(token) || !Number.isSafeInteger(position)) throw new Error(`Неверный номер шарда: ${token}`)
      selected.add(position)
    }
  }
  const available = new Set(shards.map(shard => shard.position))
  for (const position of selected) if (!available.has(position)) throw new Error(`Шард ${position} вне диапазона`)
  if (!selected.size) throw new Error('Нужно выбрать хотя бы один шард')
  return selected
}

export { parseSelector }
