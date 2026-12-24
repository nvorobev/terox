// Compares a merged multi-shard result shard by shard: which shards returned the
// same rows, which differ, and what the numeric totals are.

import { selectionStats, instantKey } from './grid-model.js'

export const isProvenance = name => /^(?:shard|_terox_shard_*)$/.test(name)

// Decorate only the comparison view, never exported values or editable rows.
export function comparisonRows(rows = [], info, types) {
  if (!info && !types?.some(type => type.startsWith('1184:'))) return rows
  return rows.map((row, i) => row.map((value, j) => {
    const key = instantKey(value, types?.[j])
    return info?.[i]?.[j] == null ? key : key + ' · ' + info[i][j]
  }))
}
const numeric = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/

function sameShard({ label, database }, cell) {
  if (cell === label) return true
  return database ? cell === `${label}/${database}` : String(cell).startsWith(`${label}/`)
}

export function compareShards(columns, rows, statuses = [], arrayInfo, columnTypes, isWrite = false) {
  // A write returns operational status rows, not query data.
  if (isWrite || statuses.length === 1 || !columns.length || !isProvenance(columns[0])) return null
  const dataColumns = columns.slice(1)
  const byShard = new Map()
  for (const row of comparisonRows(rows, arrayInfo, columnTypes)) {
    const label = String(row[0])
    if (!byShard.has(label)) byShard.set(label, [])
    byShard.get(label).push(row.slice(1))
  }
  // A shard that answered with zero rows has no line in the merged result.
  for (const status of statuses) {
    if (status.state !== 'ok' || !status.label) continue
    if (![...byShard.keys()].some((cell) => sameShard(status, cell))) byShard.set(status.label, [])
  }
  if (byShard.size < 2) return null

  const variants = []
  const shards = [...byShard].map(([label, shardRows]) => {
    const signature = JSON.stringify(shardRows.map((row) => JSON.stringify(row)).sort())
    let variant = variants.findIndex((item) => item.signature === signature)
    if (variant < 0) variant = variants.push({ signature, labels: [], rows: shardRows.length }) - 1
    variants[variant].labels.push(label)
    return { label, rows: shardRows.length, variantSignature: signature, values: shardRows[0] || null }
  })
  variants.sort((a, b) => b.labels.length - a.labels.length)
  for (const shard of shards) {
    shard.variant = variants.findIndex((item) => item.signature === shard.variantSignature)
    delete shard.variantSignature
  }

  const singleRow = shards.every((shard) => shard.rows <= 1) && shards.some((shard) => shard.rows === 1)
  const result = { dataColumns, shards, variants: variants.map(({ labels, rows: count }) => ({ labels, rows: count })), singleRow }
  if (!singleRow) return result

  result.majority = dataColumns.map((_, column) => {
    const counts = new Map()
    for (const shard of shards) {
      const key = shard.values ? JSON.stringify(shard.values[column] ?? null) : 'missing'
      counts.set(key, (counts.get(key) || 0) + 1)
    }
    return [...counts].find(([, count]) => count > shards.length / 2)?.[0] ?? null
  })
  result.differing = dataColumns.map((_, column) => new Set(shards.map((shard) => shard.values ? JSON.stringify(shard.values[column] ?? null) : 'missing')).size > 1)
  result.totals = dataColumns.map((_, column) => {
    const type = columnTypes?.[column + 1]?.split(':')[0]
    if (type && !['20', '21', '23', '700', '701', '1700'].includes(type)) return null
    const values = shards.filter((shard) => shard.values && shard.values[column] != null).map((shard) => String(shard.values[column]))
    if (!values.length || !values.every((value) => numeric.test(value))) return null
    const stats = selectionStats(values.map(value => [value]), { anchor: { row: 0, col: 0 }, end: { row: values.length - 1, col: 0 } })
    return stats.numeric === values.length ? stats.sum : null
  })
  return result
}

export function differsFromMajority(comparison, shard, column) {
  if (!comparison.singleRow || !comparison.differing[column]) return false
  const key = shard.values ? JSON.stringify(shard.values[column] ?? null) : 'missing'
  return comparison.majority[column] !== null && key !== comparison.majority[column]
}
