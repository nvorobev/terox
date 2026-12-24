import test from 'node:test'
import assert from 'node:assert/strict'
import { handleDialogKeyboard } from '../src/dialog-keyboard.js'

test('Tab and Shift-Tab stay in the top dialog and skip disabled controls', () => {
  let focused
  const controls = [0, 1, 2].map(id => ({ tabIndex: 0, disabled: id === 1, getClientRects: () => [1], focus: () => { focused = id } }))
  const overlay = { querySelectorAll: () => controls }
  const event = { key: 'Tab', preventDefault() {} }
  handleDialogKeyboard(event, { querySelectorAll: () => [overlay], activeElement: controls[2] })
  assert.equal(focused, 0)
  handleDialogKeyboard({ ...event, shiftKey: true }, { querySelectorAll: () => [overlay], activeElement: controls[0] })
  assert.equal(focused, 2)
})
test('Escape cancels only the top dialog', () => {
  let cancelled = 0
  const overlay = { querySelector: () => ({ click: () => cancelled++ }) }
  handleDialogKeyboard({ key: 'Escape', preventDefault() {}, stopImmediatePropagation() {} }, { querySelectorAll: () => [{}, overlay] })
  assert.equal(cancelled, 1)
})
