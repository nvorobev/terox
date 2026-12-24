import './style.css'
import { EventsOn } from '../wailsjs/runtime/runtime'
import { updateProgress } from './editor.js'
import { scheduleLiveRender } from './results.js'
import { init } from './shell.js'
import { state } from './state.js'

EventsOn('query:progress', (progress) => {
  for (const operation of state.operations.values()) {
    if (operation.runId !== progress.runId) continue
    operation.progress = progress
    if (progress.status && operation.partial) {
      operation.partial.push({ ...progress.status, rowCount: progress.status.rows || 0, columns: progress.columns || [], rows: progress.rows || [] })
      scheduleLiveRender(operation)
    }
  }
  updateProgress()
})

init()
