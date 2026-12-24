import test from 'node:test'
import assert from 'node:assert/strict'
import { displaySelector, updateShardSelection, filterShards, changeVisibleShards, connectionHeight } from '../src/shard-selection.js'

const shards = [1, 2, 5, 8].map(position => ({ position, label: `shard_${position}`, database: 'master' }))
test('exclusive selection replaces all shards without mutating previous selection', () => {
  const previous = new Set([1, 2, 5, 8])
  assert.deepEqual([...updateShardSelection(previous, shards, 5, true, 1, false, true)], [5])
  assert.equal(previous.size, 4)
})
test('shift range follows the shard order and can deselect a range', () => {
  assert.deepEqual([...updateShardSelection(new Set(), shards, 8, true, 2, true)], [2, 5, 8])
  assert.deepEqual([...updateShardSelection(new Set([1, 2, 5, 8]), shards, 2, false, 8, true)], [1])
})
test('search is case insensitive and does not change selected shards', () => {
  assert.deepEqual(filterShards(shards, ' SHARD_5 ').map(shard => shard.position), [5])
  assert.equal(filterShards(shards, 'MASTER').length, 4)
  assert.equal(filterShards(shards, 'absent').length, 0)
})

test('filtered shard actions leave hidden positions unchanged', () => {
  const list = Array.from({length: 40}, (_, position) => ({position, label: 'audit_' + position, database: 'audit_' + position}))
  const visible = filterShards(list, ' 1..2, 35 ')
  assert.deepEqual(visible.map(s => s.position), [1,2,35])
  const selected = new Set([0,2])
  assert.deepEqual([...changeVisibleShards(selected, visible, 'all')], [0,2,1,35])
  assert.deepEqual([...changeVisibleShards(selected, visible, 'none')], [0])
  assert.deepEqual([...changeVisibleShards(selected, visible, 'invert')], [0,1,35])
  assert.deepEqual([...updateShardSelection(selected, visible, 35, true, 1, true)], [0,2,1,35])
  assert.deepEqual([...selected], [0,2])
  for (const query of ['7..2','2..','2,99','0..1..2']) assert.deepEqual(filterShards(list, query), [])
})

test('shard panel resize leaves both trees accessible', () => {
  for (const height of [600, 900, 1200]) {
    assert.equal(connectionHeight(height, 0), 180)
    assert.equal(connectionHeight(height, height + 1), height - 160)
    assert.equal(connectionHeight(height, height / 2), height / 2)
  }
})

test('selector preview matches Enter for a single number, exact name and all', () => {
  const list = Array.from({length: 36}, (_, position) => ({position, label: 'db' + position}))
  for (const q of ['1','db1',' 1..1 ', '+1']) assert.deepEqual(filterShards(list,q).map(s => s.position), [1])
  assert.equal(filterShards(list,'ALL').length, 36)
  assert.equal(filterShards(list,'db').length, 36)
})

test('only single-position ranges are shortened for display', () => {
  assert.equal(displaySelector('0..0'), '0')
  assert.equal(displaySelector('12..12'), '12')
  for (const selector of ['', 'all', '0..1', '0,2..4', '0..00']) assert.equal(displaySelector(selector), selector)
})
