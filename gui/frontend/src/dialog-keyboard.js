export function handleDialogKeyboard(event, doc = document) {
  if (event.key !== 'Tab' && event.key !== 'Escape') return
  const overlays = doc.querySelectorAll('.modal-overlay')
  const overlay = overlays[overlays.length - 1]
  if (!overlay) return
  if (event.key === 'Escape') {
    const cancel = overlay.querySelector('[data-cancel], [data-close]')
    if (cancel) { event.preventDefault(); event.stopImmediatePropagation(); cancel.click() }
    return
  }
  const controls = [...overlay.querySelectorAll('button, input, select, textarea, [tabindex]')]
    .filter(control => !control.disabled && control.tabIndex >= 0 && control.getClientRects().length)
  if (!controls.length) { event.preventDefault(); return }
  const index = controls.indexOf(doc.activeElement)
  if (index < 0 || (!event.shiftKey && index === controls.length - 1) || (event.shiftKey && index === 0)) {
    event.preventDefault()
    controls[event.shiftKey ? controls.length - 1 : 0].focus()
  }
}
