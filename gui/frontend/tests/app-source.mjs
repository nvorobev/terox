// The application code is split into ES modules that share one `state`. Unit
// tests run individual functions in a vm context with stubbed collaborators,
// so they read the source of every module as one text.
import { readFileSync, readdirSync } from 'node:fs'

const dir = new URL('../src/', import.meta.url)
export const appSource = readdirSync(dir).filter((name) => name.endsWith('.js')).sort()
  .map((name) => readFileSync(new URL(name, dir), 'utf8')).join('\n')
