// Terox Desktop — ui. Generated from the former single main.js; see README.
import { state } from './state.js'

const escapeHTML = (value) => String(value ?? '')
  .replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')
  .replaceAll('"', '&quot;').replaceAll("'", '&#039;')

const iconPaths = {
  query: '<rect x="3.5" y="5" width="17" height="14" rx="2"/><path d="m7.5 10 2.5 2-2.5 2m5 0h4"/>',
  tools: '<path d="M3 12h4l3-7 4 14 3-7h4"/>',
  migration: '<path d="M12 15V4m0 0L8 8m4-4 4 4M5 15v4h14v-4"/>',
  library: '<circle cx="12" cy="12" r="8"/><path d="M12 8v4l3 2"/>',
  maintenance: '<path d="M14.7 6.3a4 4 0 0 0-5.4 5.1L4 16.7 7.3 20l5.3-5.3a4 4 0 0 0 5.1-5.4l-2.6 2.6-2.4-.6-.6-2.4z"/>',
  commands: '<path d="m5 8 4 4-4 4m7 0h7"/>',
  sidebar: '<rect x="3.5" y="5" width="17" height="14" rx="2"/><path d="M9.5 5v14"/>',
  theme: '<circle cx="12" cy="12" r="8"/><path d="M12 4a8 8 0 0 0 0 16z" fill="currentColor" stroke="none"/>',
  settings: '<path d="M4 7h9m5 0h2M4 17h3m5 0h8"/><circle cx="15.5" cy="7" r="2.2"/><circle cx="9.5" cy="17" r="2.2"/>',
  reload: '<path d="M19 12a7 7 0 1 1-2.05-4.95M19 4.5V9h-4.5"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  close: '<path d="m6.5 6.5 11 11m0-11-11 11"/>',
  chevron: '<path d="m9 6 6 6-6 6"/>',
  down: '<path d="m6 9 6 6 6-6"/>',
  play: '<path d="M8 5.5v13l11-6.5z" fill="currentColor" stroke="none"/>',
  stop: '<rect x="6.5" y="6.5" width="11" height="11" rx="2" fill="currentColor" stroke="none"/>',
  lock: '<rect x="5.5" y="10.5" width="13" height="9" rx="2"/><path d="M8.5 10.5V8a3.5 3.5 0 0 1 7 0v2.5"/>',
  unlock: '<rect x="5.5" y="10.5" width="13" height="9" rx="2"/><path d="M8.5 10.5V8a3.5 3.5 0 0 1 6.7-1.4"/>',
  table: '<rect x="4" y="5" width="16" height="14" rx="1.5"/><path d="M4 10h16M10 10v9"/>',
  view: '<path d="M3 12s3.5-6 9-6 9 6 9 6-3.5 6-9 6-9-6-9-6z"/><circle cx="12" cy="12" r="2.5"/>',
  schema: '<path d="M4 7.5A1.5 1.5 0 0 1 5.5 6H10l2 2h6.5A1.5 1.5 0 0 1 20 9.5v7a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 16.5z"/>',
  db: '<ellipse cx="12" cy="6.5" rx="7" ry="2.5"/><path d="M5 6.5v11c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5v-11M5 12c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5"/>',
  search: '<circle cx="11" cy="11" r="6"/><path d="m20 20-4.5-4.5"/>',
  save: '<path d="M7 4.5h10v15l-5-3.5-5 3.5z"/>',
  repeat: '<path d="m17 3 3 3-3 3M4 11V9a3 3 0 0 1 3-3h13M7 21l-3-3 3-3m13-2v2a3 3 0 0 1-3 3H4"/>',
  undo: '<path d="M9 7 5 11l4 4M5 11h9a5 5 0 0 1 0 10h-3"/>',
  more: '<circle cx="6" cy="12" r="1.4" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.4" fill="currentColor" stroke="none"/><circle cx="18" cy="12" r="1.4" fill="currentColor" stroke="none"/>',
  clock: '<circle cx="12" cy="12" r="8"/><path d="M12 8v4l2.5 2.5"/>',
  download: '<path d="M12 4v11m0 0-4-4m4 4 4-4M5 19h14"/>',
  plan: '<circle cx="6" cy="6" r="2"/><circle cx="18" cy="6" r="2"/><circle cx="12" cy="18" r="2"/><path d="M8 6h8M7 8l4 8m6-8-4 8"/>',
  format: '<path d="M4 6h16M8 11h12M8 16h8M4 20h10"/>',
  pin: '<path d="M9 4h6l-1 6 4 4H6l4-4zM12 14v6"/>',
  copy: '<rect x="8" y="8" width="11" height="11" rx="1.5"/><path d="M5 15V6.5A1.5 1.5 0 0 1 6.5 5H15"/>',
}

function icon(name) {
  return `<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">${iconPaths[name] || ''}</svg>`
}

function applyTheme() {
  document.documentElement.dataset.theme = state.theme
  const button = document.querySelector('#theme-toggle')
  if (button) {
    button.title = state.theme === 'dark' ? 'Включить светлую тему' : 'Включить тёмную тему'
  }
}

function toggleTheme() {
  state.theme = state.theme === 'dark' ? 'light' : 'dark'
  localStorage.setItem('terox.theme', state.theme)
  applyTheme()
}

function settingInput(id, name, value, hint, type = 'text', min = undefined) {
  return `<label class="setting-field"><span>${name}<small>${hint}</small></span><input id="${id}" type="${type}" value="${escapeHTML(value)}" ${min !== undefined ? `min="${min}"` : ''} spellcheck="false"/></label>`
}

function showModal({ title, text, phrase = '', confirmLabel = 'Продолжить', danger = false }) {
  return new Promise((resolve) => {
    const previousFocus = document.activeElement
    const overlay = document.createElement('div')
    overlay.className = 'modal-overlay'
    overlay.innerHTML = `<div class="modal" role="dialog" aria-modal="true" aria-label="${escapeHTML(title)}">
      <div class="modal-icon ${danger ? 'danger' : ''}">${danger ? '!' : '◇'}</div>
      <h3>${escapeHTML(title)}</h3><p>${escapeHTML(text)}</p>
      ${phrase ? `<label class="confirm-phrase">Введите <b>${escapeHTML(phrase)}</b><input spellcheck="false" autocomplete="off" /></label>` : ''}
      <div class="modal-actions"><button class="secondary" data-cancel>Отмена</button><button class="run ${danger ? 'danger-button' : ''}" data-confirm ${phrase ? 'disabled' : ''}>${escapeHTML(confirmLabel)}</button></div>
    </div>`
    document.body.appendChild(overlay)
    const finish = (value) => { overlay.remove(); if (previousFocus?.isConnected) previousFocus.focus(); resolve(value) }
    overlay.querySelector('[data-cancel]').addEventListener('click', () => finish(false))
    overlay.addEventListener('mousedown', (event) => { if (event.target === overlay) finish(false) })
    const confirm = overlay.querySelector('[data-confirm]')
    confirm.addEventListener('click', () => finish(true))
    const input = overlay.querySelector('input')
    if (input) {
      input.addEventListener('input', () => { confirm.disabled = input.value.trim() !== phrase })
      input.addEventListener('keydown', (event) => {
        if (event.key === 'Enter' && !confirm.disabled) finish(true)
        if (event.key === 'Escape') finish(false)
      })
      requestAnimationFrame(() => input.focus())
    } else requestAnimationFrame(() => confirm.focus())
  })
}

function quoteCommandArg(value) { return `"${String(value).replaceAll('\\', '\\\\').replaceAll('"', '\\"')}"` }

function stripANSI(value) { return String(value || '').replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, '') }

function askText({ title, text = '', value = '', placeholder = '', confirmLabel = 'Сохранить' }) {
  return new Promise((resolve) => {
    const overlay = document.createElement('div')
    overlay.className = 'modal-overlay'
    overlay.innerHTML = `<form class="modal" role="dialog" aria-modal="true" aria-label="${escapeHTML(title)}"><h3>${escapeHTML(title)}</h3>${text ? `<p>${escapeHTML(text)}</p>` : ''}<label class="confirm-phrase"><input value="${escapeHTML(value)}" placeholder="${escapeHTML(placeholder)}" maxlength="60" autocomplete="off" spellcheck="false"/></label><div class="modal-actions"><button type="button" class="secondary" data-cancel>Отмена</button><button type="submit" class="run">${escapeHTML(confirmLabel)}</button></div></form>`
    document.body.appendChild(overlay)
    const input = overlay.querySelector('input')
    const finish = (result) => { overlay.remove(); resolve(result) }
    overlay.querySelector('[data-cancel]').addEventListener('click', () => finish(null))
    overlay.addEventListener('mousedown', (event) => { if (event.target === overlay) finish(null) })
    overlay.querySelector('form').addEventListener('submit', (event) => { event.preventDefault(); finish(input.value.trim() || null) })
    input.focus(); input.select()
  })
}

function toggleSet(set, key) { set.has(key) ? set.delete(key) : set.add(key) }

function showContextMenu(x, y, title, items, onClose = null) {
  const prev = document.querySelector('.object-actions-menu')
  if (prev) prev._close ? prev._close() : prev.remove()
  if (!items.length) return
  const menu = document.createElement('div')
  menu.className = 'object-actions-menu'; menu.setAttribute('role', 'menu')
  menu.innerHTML = `<strong>${escapeHTML(title)}</strong>${items.map((item, index) => `<button role="menuitem" class="${item.danger ? 'danger' : ''}" data-menu-item="${index}">${escapeHTML(item.label)}</button>`).join('')}`
  document.body.appendChild(menu)
  menu.style.left = `${Math.max(8, Math.min(x, window.innerWidth - menu.offsetWidth - 8))}px`
  menu.style.top = `${Math.max(8, Math.min(y, window.innerHeight - menu.offsetHeight - 8))}px`
  const close = () => { menu.remove(); document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', keyboard); onClose?.() }
  menu._close = close
  const outside = (event) => { if (!menu.contains(event.target)) close() }
  const keyboard = (event) => {
    if (event.key === 'Escape') { event.preventDefault(); close() }
    if (['ArrowDown', 'ArrowUp'].includes(event.key)) {
      event.preventDefault()
      const buttons = [...menu.querySelectorAll('button')]
      buttons[(buttons.indexOf(document.activeElement) + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length].focus()
    }
  }
  menu.querySelectorAll('[data-menu-item]').forEach((button) => button.addEventListener('click', () => { const item = items[Number(button.dataset.menuItem)]; close(); item.run() }))
  document.addEventListener('pointerdown', outside); document.addEventListener('keydown', keyboard)
  menu.querySelector('button').focus()
}

function queryTitle(sqlText) {
  const compact = sqlText.replace(/--.*$/gm, '').replace(/\s+/g, ' ').trim()
  return compact.length > 28 ? `${compact.slice(0, 28)}…` : compact || 'SQL'
}

function errorMessage(error) {
  return error?.message || String(error || 'Неизвестная ошибка')
}

function plural(value, one, few, many) {
  const n = Math.abs(value) % 100
  const n1 = n % 10
  if (n > 10 && n < 20) return many
  if (n1 > 1 && n1 < 5) return few
  if (n1 === 1) return one
  return many
}

// Infrastructure errors come from drivers in English and are written for
// logs. The interface shows a short explanation; the original text stays in
// a tooltip for whoever needs to debug it. SQL errors from the user's own
// query are not translated: PostgreSQL's message is exactly what is needed.
const HUMAN_ERRORS = [
  [/catalog query failed/i, 'Не удалось прочитать структуру базы: нет связи с шардами или не хватает прав на каталог'],
  [/password authentication failed|authentication failed|no pg_hba\.conf entry/i, 'Не удалось войти в базу: проверьте пользователя и пароль в config.yaml'],
  [/permission denied/i, 'Не хватает прав у пользователя базы'],
  [/connection refused|dial error|no such host|could not connect|failed to connect|server closed the connection|connection reset|broken pipe|network is unreachable/i, 'Нет связи с базой'],
  [/statement timeout|canceling statement due to statement timeout/i, 'Запрос прерван по statement_timeout'],
  [/context deadline exceeded|i\/o timeout|timeout/i, 'База не ответила вовремя'],
  [/context canceled|cancell?ed/i, 'Остановлено'],
  [/too many connections|remaining connection slots/i, 'У базы закончились свободные соединения'],
  [/does not exist/i, null],
]

function humanError(error) {
  const raw = errorMessage(error)
  for (const [pattern, text] of HUMAN_ERRORS) if (pattern.test(raw)) return text || raw
  return raw
}

// A short message with the original one on hover.
function errorHTML(error) {
  const raw = errorMessage(error), text = humanError(error)
  return text === raw ? escapeHTML(raw) : `<span title="${escapeHTML(raw)}">${escapeHTML(text)}</span>`
}

export { HUMAN_ERRORS, applyTheme, askText, errorHTML, errorMessage, escapeHTML, humanError, icon, iconPaths, plural, queryTitle, quoteCommandArg, settingInput, showContextMenu, showModal, stripANSI, toggleSet, toggleTheme }
