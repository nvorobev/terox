import test from 'node:test'
import assert from 'node:assert/strict'
import { selectionStats, sortGridRows, selectionBounds, selectionTSV, formatCellValue, prepareGridView, visibleRange } from '../src/grid-model.js'

test('sorting is numeric for bigint values and keeps NULL last in both directions', () => {
  const rows = [['9007199254740993'], [null], ['10'], ['9007199254740992'], ['2']]
  assert.deepEqual(sortGridRows(rows, { column: 0, direction: 1 }), [['2'], ['10'], ['9007199254740992'], ['9007199254740993'], [null]])
  assert.deepEqual(sortGridRows(rows, { column: 0, direction: -1 }), [['9007199254740993'], ['9007199254740992'], ['10'], ['2'], [null]])
  assert.equal(rows[0][0], '9007199254740993', 'original query order stays unchanged')
})

test('reverse Shift selection copies the rectangular region and escapes tabs/newlines', () => {
  const selection = { anchor: { row: 2, col: 2 }, end: { row: 1, col: 1 } }
  assert.deepEqual(selectionBounds(selection), { top: 1, bottom: 2, left: 1, right: 2 })
  assert.equal(selectionTSV([[0, 0, 0], [1, 'a\tb', null], [2, 'line\nnext', '"quote"']], selection), '"a\tb"\t\n"line\nnext"\t"""quote"""')
})

test('text sorting is stable, handles decimal values, and sort reset retains original rows', () => {
  const rows = [['b'], ['a'], ['a']]
  const sorted = sortGridRows(rows, { column: 0, direction: 1 })
  assert.equal(sorted[0], rows[1]); assert.equal(sorted[1], rows[2])
  assert.deepEqual(sortGridRows([['2.5'], ['-3.1'], ['10']], { column: 0, direction: 1 }), [['-3.1'], ['2.5'], ['10']])
  assert.equal(sortGridRows(rows, null), rows)
})

test('mixed text columns use one consistent ordering and exact decimals never round', () => {
  const sort = { column: 0, direction: 1 }
  const expected = [['10'], ['1a'], ['2']]
  for (const rows of [[['2'], ['10'], ['1a']], [['1a'], ['2'], ['10']], [['10'], ['1a'], ['2']]]) {
    assert.deepEqual(sortGridRows(rows, sort), expected)
  }
  assert.deepEqual(sortGridRows([['9007199254740993.2'], ['9007199254740993.1'], ['1e-10'], ['-0.0002']], sort), [['-0.0002'], ['1e-10'], ['9007199254740993.1'], ['9007199254740993.2']])
})

test('cell viewer preserves scalar values and every JSON numeric lexeme', () => {
  assert.equal(formatCellValue('9223372036854775807'), '9223372036854775807')
  assert.equal(formatCellValue(' 9007199254740993.12 '), ' 9007199254740993.12 ')
  assert.equal(formatCellValue('{"id":9223372036854775807,"n":9007199254740993.12,"raw":"a\\nb","empty":[]}'), '{\n  "id": 9223372036854775807,\n  "n": 9007199254740993.12,\n  "raw": "a\\nb",\n  "empty": []\n}')
  assert.equal(formatCellValue('{invalid'), '{invalid')
})

test('column schema changes reset incompatible widths and ordering', () => {
  const view = prepareGridView({}, ['id', 'name'], {})
  view.widths[1] = 300; view.sort = { column: 1, direction: -1 }
  prepareGridView(view, ['id', 'name'], {})
  assert.equal(view.widths[1], 300)
  assert.equal(view.sort.column, 1)
  prepareGridView(view, ['name', 'id'], {})
  assert.deepEqual(view.widths, {})
  assert.equal(view.sort, null)
})

test('a virtual grid renders the viewport and an overscan, never the whole result', () => {
  assert.deepEqual(visibleRange(0, 270, 30000, 27, 40), { start: 0, end: 50 })
  assert.deepEqual(visibleRange(27 * 10000, 270, 30000, 27, 40), { start: 9960, end: 10050 })
  assert.deepEqual(visibleRange(27 * 29995, 270, 30000, 27, 40), { start: 29955, end: 30000 })
  assert.deepEqual(visibleRange(500, 270, 3, 27, 40), { start: 0, end: 3 })
  assert.deepEqual(visibleRange(0, 270, 0, 27), { start: 0, end: 0 })
})

test('numeric grid order handles PostgreSQL special values in both directions', () => {
  const rows = [['1'], ['NaN'], [null], ['-Inf'], ['Infinity'], ['-Infinity']]
  assert.deepEqual(sortGridRows(rows, { column: 0, direction: 1 }),
    [['-Inf'], ['-Infinity'], ['1'], ['Infinity'], ['NaN'], [null]])
  assert.deepEqual(sortGridRows(rows, { column: 0, direction: -1 }),
    [['NaN'], ['Infinity'], ['1'], ['-Inf'], ['-Infinity'], [null]])
})

test('timestamp grid orders instants, preserves microseconds and leaves text untouched', () => {
  const rows = [['2024-01-01 02:00:00+00:00'], ['2024-01-01 06:45:00.000002+05:45'], ['2024-01-01 01:00:00.000001+00:00'], [null]]
  const asc = { column: 0, direction: 1 }
  assert.deepEqual(sortGridRows(rows, asc, ['1184:-1']), [rows[2], rows[1], rows[0], rows[3]])
  assert.deepEqual(sortGridRows(rows, asc, ['25:-1']), [rows[2], rows[0], rows[1], rows[3]])
})

test('selection sums and means use exact coefficients, including exponents', () => {
  const stats = (...values) => selectionStats(values.map(value => [value]), { anchor: { row: 0, col: 0 }, end: { row: values.length - 1, col: 0 } })
  assert.equal(stats('9007199254740993', '9007199254740993').avg, '9007199254740993')
  assert.equal(stats('0.0000001', '0.0000001').avg, '0.0000001')
  assert.equal(stats('1e-07', '2e-07').sum, '0.0000003')
  assert.equal(stats('1e-07', '2e-07').avg, '0.00000015')
  const result = stats('1e21', '2', '-1e21')
  assert.equal(result.sum, '2')
  assert.match(result.avg, /^≈0\.666666/)
  assert.equal(stats('-2.5e+4', '5000').avg, '-10000')
})

test('extended timestamp years sort chronologically without Date range limits', () => {
  const rows = ['-0002','-0001','0000','9999','10000','294276'].map(y => [y + '-01-01 00:00:00+00:00'])
  assert.deepEqual(sortGridRows([...rows].reverse(), { column: 0, direction: 1 }, ['1184:-1']), rows)
})

test('wall clock timestamps and dates sort extended years and BC numerically', () => {
  for (const type of ['1114:-1','1082:-1']) {
    const years = ['-0100', '-0001', '0001', '9999', '10000', '5874897']
    const rows = years.map(y => [y + '-01-01 00:00:00+00:00'])
    assert.deepEqual(sortGridRows([...rows].reverse(), { column: 0, direction: 1 }, [type]), rows)
  }
})

test('interval columns sort by PostgreSQL duration not display text', () => {
  const rows = [['12 mon 00:00:00'], ['2 day 00:00:00'], ['-00:00:00.000001'], ['1 mon -29 day 00:00:00'], ['30 day 00:00:00'], ['1 mon 00:00:00'], [null]]
  for (const direction of [1, -1]) {
    const order = direction === 1 ? [2,3,1,4,5,0,6] : [0,4,5,1,3,2,6]
    assert.deepEqual(sortGridRows(rows, { column: 0, direction }, ['1186:-1']), order.map(i => rows[i]))
  }
})
