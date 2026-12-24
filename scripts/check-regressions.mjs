import { readFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

const counts = [28, 11, 13, 17, 16, 21, 24, 23, 31, 26, 33, 31, 36, 37, 8, 4, 12, 2, 2]

export function check(journal, goJSON, tap, expected = counts) {
  const passed = new Set()
  let go = 0, live = 0, js = 0
  for (const line of goJSON.trim().split('\n')) {
    if (!line) continue
    const { Test: name, Action: action } = JSON.parse(line)
    if (!name) continue
    if (action === 'skip' || action === 'fail') throw Error(action + ': ' + name)
    if (action !== 'pass') continue
    passed.add(name)
    go++
    if (name.startsWith('TestLive')) live++
  }
  for (const line of tap.split('\n')) {
    if (/^not ok |^ok .* # (SKIP|TODO)\b/i.test(line)) throw Error(line)
    const result = line.match(/^ok \d+ - (.+)$/)
    if (result) { passed.add(result[1]); js++ }
  }
  const pending = new Set(expected.flatMap((n, i) => Array.from({ length: n }, (_, j) => 'A' + (i + 1) + '.' + (j + 1))))
  const total = pending.size
  for (const line of journal.split('\n').filter(line => line.startsWith('| A'))) {
    const row = line.match(/^\| (A\d+\.\d+) \| [^|]+ \| (.+) \|$/)
    if (!row || !pending.delete(row[1])) throw Error('Invalid or duplicate journal row: ' + line)
    for (const ref of row[2].split('<br>')) {
      const name = ref.match(/^`([^`]+)`$/)?.[1]
      if (!passed.has(name)) throw Error(row[1] + ': test did not pass: ' + ref)
    }
  }
  if (pending.size) throw Error('Missing journal rows: ' + [...pending].join(', '))
  return { go, live, js, scenarios: total }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const read = path => readFileSync(path, 'utf8')
  console.log('Verified:', check(read(new URL('./regression-journal.md', import.meta.url)), read(process.argv[2]), read(process.argv[3])))
}
