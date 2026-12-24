import { selectionBounds, selectionTSV, formatCellValue, autoColumnWidth, visibleRange, selectionStats } from './grid-model.js'

// Rows have a fixed height (see .data-grid td in style.css), so only the rows
// near the viewport are rendered; spacer rows keep the scrollbar honest.
export const ROW_HEIGHT = 27
const FIRST_WINDOW = 120

const escapeCell = (value) => String(value ?? '')
  .replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;').replaceAll('"', '&quot;')

function cellHTML(value, row, col) {
  const text = value == null ? '<i>NULL</i>' : escapeCell(typeof value === 'object' ? JSON.stringify(value) : value)
  return `<td data-grid-row="${row}" data-grid-col="${col}">${text}</td>`
}

function bodyHTML(width, rows, start, end) {
  const spacer = (rowsHidden) => rowsHidden > 0 ? `<tr class="grid-spacer" aria-hidden="true"><td colspan="${width}" style="height:${rowsHidden * ROW_HEIGHT}px"></td></tr>` : ''
  let html = spacer(start)
  for (let r = start; r < end; r++) {
    html += '<tr>'
    for (let c = 0; c < width; c++) html += cellHTML(rows[r][c], r, c)
    html += '</tr>'
  }
  return html + spacer(rows.length - end)
}

export function gridHTML(columns, rows, view, escape) {
  const end = Math.min(rows.length, FIRST_WINDOW)
  return `<div class="table-scroll data-grid" tabindex="0" aria-rowcount="${rows.length}" aria-label="Результаты: клик — ячейка, Shift — диапазон, ⌘C — копировать, двойной клик — значение"><table><colgroup>${columns.map((name, col) => `<col style="width:${view.widths[col] || autoColumnWidth(name, rows, col)}px">`).join('')}</colgroup><thead><tr>${columns.map((column, col) => `<th aria-sort="${view.sort?.column === col ? view.perShard ? 'other' : view.sort.direction === 1 ? 'ascending' : 'descending' : 'none'}"><button data-grid-sort="${col}" title="${view.perShard ? 'Сортировать на каждом шарде отдельно' : 'Сортировать загруженные строки'}">${escape(column)} ${view.sort?.column === col ? view.sort.direction === 1 ? '↑' : '↓' : ''}${view.perShard && view.sort?.column === col ? ' по шардам' : ''}</button><span class="column-resizer" data-grid-resize="${col}" title="Изменить ширину колонки"></span></th>`).join('')}</tr></thead><tbody data-window="0:${end}">${bodyHTML(columns.length, rows, 0, end)}</tbody></table></div>`
}

export function bindGrid(card, rows, view, rerender, openValue) {
  const grid = card.querySelector('.data-grid')
  if (!grid) return
  const body = grid.querySelector('tbody')
  const width = grid.querySelectorAll('thead th').length
  const paint = () => {
    const bounds = selectionBounds(view.selection)
    grid.querySelectorAll('[data-grid-row]').forEach(cell => {
      const row = Number(cell.dataset.gridRow), col = Number(cell.dataset.gridCol)
      cell.classList.toggle('cell-selected', Boolean(bounds && row >= bounds.top && row <= bounds.bottom && col >= bounds.left && col <= bounds.right))
    })
    const copy = card.querySelector('[data-copy-cells]')
    if (copy) copy.disabled = !bounds
    const statsNode = card.querySelector('[data-grid-stats]')
    if (statsNode) {
      const stats = bounds && (bounds.bottom > bounds.top || bounds.right > bounds.left) ? selectionStats(rows, view.selection) : null
      statsNode.textContent = !stats ? '' : stats.numeric
        ? `${stats.cells} ячеек · Σ ${stats.sum} · ср. ${stats.avg} · мин ${stats.min} · макс ${stats.max}`
        : `${stats.cells} ячеек`
      statsNode.title = stats?.numeric && stats.numeric < stats.cells ? `Числовых: ${stats.numeric}` : ''
    }
  }
  let frame = 0
  const renderWindow = () => {
    frame = 0
    const { start, end } = visibleRange(grid.scrollTop, grid.clientHeight, rows.length, ROW_HEIGHT)
    const key = `${start}:${end}`
    if (body.dataset.window === key) return
    body.dataset.window = key
    body.innerHTML = bodyHTML(width, rows, start, end)
    paint()
  }
  grid.addEventListener('scroll', () => { if (!frame) frame = requestAnimationFrame(renderWindow) }, { passive: true })
  const copy = async () => {
    if (!view.selection) return
    try { await navigator.clipboard.writeText(selectionTSV(rows, view.selection)) }
    catch { grid.focus(); document.execCommand('copy') }
  }
  grid.addEventListener('copy', event => {
    if (!view.selection) return
    event.preventDefault(); event.clipboardData.setData('text/plain', selectionTSV(rows, view.selection))
  })
  card.querySelector('[data-copy-cells]')?.addEventListener('click', copy)
  // Delegated: rows come and go while scrolling.
  body.addEventListener('click', event => {
    const cell = event.target.closest('[data-grid-row]')
    if (!cell) return
    const point = { row: Number(cell.dataset.gridRow), col: Number(cell.dataset.gridCol) }
    view.selection = { anchor: event.shiftKey && view.selection ? view.selection.anchor : point, end: point }
    grid.focus(); paint()
  })
  body.addEventListener('dblclick', event => {
    const cell = event.target.closest('[data-grid-row]')
    if (cell) openValue(rows[Number(cell.dataset.gridRow)][Number(cell.dataset.gridCol)])
  })
  grid.querySelectorAll('[data-grid-sort]').forEach(button => button.addEventListener('click', () => {
    const column = Number(button.dataset.gridSort)
    if (view.onSort?.(column)) return
    view.sort = view.sort?.column === column ? view.sort.direction === 1 ? { column, direction: -1 } : null : { column, direction: 1 }
    view.selection = null; rerender()
  }))
  grid.querySelectorAll('[data-grid-resize]').forEach(handle => handle.addEventListener('pointerdown', event => {
    event.preventDefault(); handle.setPointerCapture(event.pointerId)
    const col = Number(handle.dataset.gridResize), start = event.clientX
    const element = grid.querySelectorAll('col')[col], width = handle.parentElement.getBoundingClientRect().width
    const move = e => { view.widths[col] = Math.max(70, Math.min(1200, width + e.clientX - start)); element.style.width = `${view.widths[col]}px` }
    const end = () => { handle.removeEventListener('pointermove', move); handle.removeEventListener('pointerup', end); handle.removeEventListener('pointercancel', end) }
    handle.addEventListener('pointermove', move); handle.addEventListener('pointerup', end); handle.addEventListener('pointercancel', end)
  }))
  renderWindow()
  paint()
}

export function openCellValue(value) {
  const text = formatCellValue(value)
  const overlay = document.createElement('div')
  overlay.className = 'modal-overlay'
  overlay.innerHTML = '<div class="modal cell-value-modal" role="dialog" aria-label="Значение ячейки"><h3>Значение ячейки</h3><textarea readonly spellcheck="false"></textarea><div class="modal-actions"><button class="secondary" data-close>Закрыть</button></div></div>'
  const textarea = overlay.querySelector('textarea')
  textarea.value = text
  const close = () => overlay.remove()
  overlay.querySelector('[data-close]').addEventListener('click', close)
  overlay.addEventListener('keydown', event => { if (event.key === 'Escape') { event.stopPropagation(); close() } })
  document.body.appendChild(overlay); textarea.focus(); textarea.select()
}
