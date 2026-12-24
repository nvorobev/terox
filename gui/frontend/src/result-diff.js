// Compares a pinned result with a new one. When both have the same columns and
// the first data column (with the shard, if any) is a unique key in both, rows
// are matched by that key and changed cells are reported; otherwise rows are
// compared as a multiset.
import { comparisonRows, isProvenance } from './shard-compare.js'

export function diffResults(before, after) {
  if (before.schemaMismatch || after.schemaMismatch) return { comparable: false, schemaMismatch: true }
  if (JSON.stringify(before.columnTypes || []) !== JSON.stringify(after.columnTypes || [])) {
    return { comparable: false, typeMismatch: true }
  }
  const hasShard = result => isProvenance(result.columns?.[0]) && result.shards?.length !== 1
  if (hasShard(before) !== hasShard(after)) return { comparable: false, schemaMismatch: true }
  const keyLength = hasShard(before) ? 2 : 1
  before = { columns: before.columns || [], rows: comparisonRows(before.rows || [], before.arrayInfo, before.columnTypes) }
  after = { columns: after.columns || [], rows: comparisonRows(after.rows || [], after.arrayInfo, after.columnTypes) }
  const sameColumns = before.columns.length === after.columns.length && before.columns.every((name, index) => name === after.columns[index])
  if (!sameColumns) return { comparable: false, columnsBefore: before.columns, columnsAfter: after.columns }
  const keyOf = (row) => JSON.stringify(row.slice(0, keyLength))
  const unique = (rows) => new Set(rows.map(keyOf)).size === rows.length
  if (before.columns.length > keyLength && unique(before.rows) && unique(after.rows)) {
    const old = new Map(before.rows.map((row) => [keyOf(row), row]))
    const added = [], changed = []
    for (const row of after.rows) {
      const previous = old.get(keyOf(row))
      if (!previous) { added.push(row); continue }
      old.delete(keyOf(row))
      const cells = row.map((cell, index) => index >= keyLength && JSON.stringify(cell) !== JSON.stringify(previous[index]) ? index : -1).filter((index) => index >= 0)
      if (cells.length) changed.push({ before: previous, after: row, cells })
    }
    return { comparable: true, keyed: true, keyLength, added, removed: [...old.values()], changed, columns: after.columns }
  }
  const counts = new Map()
  for (const row of before.rows) counts.set(JSON.stringify(row), (counts.get(JSON.stringify(row)) || 0) + 1)
  const added = []
  for (const row of after.rows) {
    const key = JSON.stringify(row), left = counts.get(key) || 0
    if (left) counts.set(key, left - 1)
    else added.push(row)
  }
  const removed = []
  for (const row of before.rows) {
    const key = JSON.stringify(row), left = counts.get(key) || 0
    if (left) { removed.push(row); counts.set(key, left - 1) }
  }
  return { comparable: true, keyed: false, added, removed, changed: [], columns: after.columns }
}
