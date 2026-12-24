// Terox Desktop — params. Parameters in console queries: ":name" (the saved
// query convention) and "$1". Values are bound by the core as safe literals.
import { positionalToNamed } from './sql-format.js'
import { BindQuery, QueryParams } from '../wailsjs/go/main/App'
import { executionTarget, state } from './state.js'
import { errorMessage, escapeHTML, icon, showModal } from './ui.js'

async function bindParams(sqlText) {
  const target = executionTarget()
  const labels = new Map()
  try {
    const named = positionalToNamed(sqlText, labels)
    const names = await QueryParams(named)
    if (target !== executionTarget()) return null
    if (!names?.length) return sqlText
    const values = await askParams(names, labels)
    if (values === null || target !== executionTarget()) return null
    if (values === false) return sqlText
    return await BindQuery({ sql: named, values })
  } catch (error) {
    if (target !== executionTarget()) return null
    await showModal({ title: 'Не удалось подставить параметры', text: errorMessage(error), confirmLabel: 'Закрыть', danger: true })
    return null
  }
}

// Resolves with values, null to cancel, or false to run the text as written
// (":x" can also be an array slice such as arr[lo:hi]).
function askParams(names, labels = new Map()) {
  const label = name => labels.get(name) || ':' + name
  return new Promise((resolve) => {
    const scope = `${state.service || ''}/${state.storage || ''}`
    const byScope = state.paramValues || (state.paramValues = {})
    const remembered = byScope[scope] || (byScope[scope] = Object.create(null))
    const overlay = document.createElement('div')
    overlay.className = 'modal-overlay'
    overlay.innerHTML = `<form class="modal param-modal" role="dialog" aria-modal="true" aria-label="Параметры запроса"><div class="settings-head"><div><span class="eyebrow">Параметры</span><h3>Значения для запроса</h3><p>Числа подставляются как числа, остальное — как строки в кавычках.</p></div><button type="button" class="icon-button" data-close aria-label="Закрыть">${icon('close')}</button></div>
      <div class="param-fields">${names.map((name) => `<label class="setting-field"><span>${escapeHTML(label(name))}</span><input data-param="${escapeHTML(name)}" value="${escapeHTML(remembered[label(name)] ?? '')}" autocomplete="off" spellcheck="false"/></label>`).join('')}</div>
      <div class="modal-actions"><button type="button" class="secondary" data-cancel>Отмена</button><button type="button" class="secondary" data-raw title="Выполнить текст без подстановки">Без подстановки</button><button class="run" type="submit">Выполнить</button></div></form>`
    document.body.appendChild(overlay)
    const finish = (value) => { overlay.remove(); resolve(value) }
    overlay.querySelector('[data-close]').addEventListener('click', () => finish(null))
    overlay.querySelector('[data-cancel]').addEventListener('click', () => finish(null))
    overlay.querySelector('[data-raw]').addEventListener('click', () => finish(false))
    overlay.querySelector('form').addEventListener('submit', (event) => {
      event.preventDefault()
      const values = Object.create(null)
      overlay.querySelectorAll('[data-param]').forEach((input) => { values[input.dataset.param] = input.value; remembered[label(input.dataset.param)] = input.value })
      finish(values)
    })
    const first = overlay.querySelector('[data-param]')
    first?.focus(); first?.select()
  })
}

export { askParams, bindParams }
