// Keep the same exclusions as CLI history for automatic draft storage.
export function draftSQL(sql) {
  return /password|secret|(?:create|alter)\s+(?:user|role)/i.test(sql) ? '' : sql
}

export function encodeWorkspace(tabs, activeTabId) {
  return JSON.stringify({ version: 1, activeTabId, tabs: tabs.map(tab => ({
    id: tab.id, autoTitle: tab.autoTitle, title: draftSQL(tab.title), sql: draftSQL(tab.sql || ''), service: tab.service || '', storage: tab.storage || '',
    positions: [...(tab.positions || [])], selector: tab.selector || '',
    selection: !draftSQL(tab.sql) ? undefined : tab.editorSession ? tab.editorSession.state.selection.toJSON() : tab.savedSelection,
    table: tab.table ? { schema: tab.table.schema, name: tab.table.name, where: draftSQL(tab.table.where), order: tab.table.order, limit: tab.table.limit } : undefined,
    migration: tab.migration ? { on: Boolean(tab.migration.on), name: tab.migration.name, canary: tab.migration.canary, batch: tab.migration.batch, reapply: Boolean(tab.migration.reapply) } : undefined,
  })) })
}

export function decodeWorkspace(raw, services) {
  try {
    const saved = JSON.parse(raw)
    if (saved?.version !== 1 || !Array.isArray(saved.tabs)) return null
    // Every tab was closed on purpose.
    if (!saved.tabs.length) return { tabs: [], activeTabId: 0 }
    const restoreBatch = value => {
      if (value === undefined) return 8
      if (value === null || String(value).trim() === '') return ''
      const size = Number(value)
      return Number.isSafeInteger(size) && size >= 0 ? size : ''
    }
    const ids = new Set()
    const tabs = saved.tabs.filter(tab => Number.isInteger(tab.id) && tab.id > 0 && typeof tab.sql === 'string' && !ids.has(tab.id) && ids.add(tab.id)).map(tab => {
      const storage = services.find(service => service.name === tab.service)?.storages.find(storage => storage.name === tab.storage)
      const positions = storage && Array.isArray(tab.positions) ? [...new Set(tab.positions.filter(p => Number.isInteger(p) && p >= 0 && p < storage.count))] : []
      return { id: tab.id, autoTitle: typeof tab.autoTitle === 'boolean' ? tab.autoTitle : undefined, title: String(tab.title || `Консоль ${tab.id}`), sql: draftSQL(tab.sql),
        service: storage ? tab.service : '', storage: storage ? tab.storage : '', positions,
        selector: positions.length === storage?.count ? 'all' : positions.length === 1 ? `${positions[0]}..${positions[0]}` : positions.join(','),
        savedSelection: draftSQL(tab.sql) ? tab.selection : undefined, writeMode: false, response: null, error: '',
        table: tab.table && typeof tab.table.schema === 'string' && typeof tab.table.name === 'string' ? { schema: tab.table.schema, name: tab.table.name, where: draftSQL(String(tab.table.where || '')), order: tab.table.order?.column ? { column: String(tab.table.order.column), desc: Boolean(tab.table.order.desc) } : null, limit: Number.isInteger(tab.table.limit) && tab.table.limit > 0 ? tab.table.limit : 100 } : undefined,
        migration: tab.migration && typeof tab.migration === 'object' ? { on: Boolean(tab.migration.on), name: String(tab.migration.name || 'migration.sql'), canary: tab.migration.canary !== false, batch: restoreBatch(tab.migration.batch), reapply: false } : undefined }
    })
    if (!tabs.length) return null
    return { tabs, activeTabId: tabs.some(tab => tab.id === saved.activeTabId) ? saved.activeTabId : tabs[0].id }
  } catch { return null }
}
