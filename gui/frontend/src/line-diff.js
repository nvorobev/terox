// Line diff (longest common subsequence) for small texts such as table DDL.
export function lineDiff(before, after) {
  const a = String(before).split('\n'), b = String(after).split('\n')
  const out = []
  let start = 0, n = a.length, m = b.length
  while (start < n && start < m && a[start] === b[start]) out.push({ kind: 'same', text: a[start++] })
  while (n > start && m > start && a[n - 1] === b[m - 1]) { n--; m-- }

  // At most 16 MB of LCS state. For a very large changed block preserve
  // every line as a replacement rather than freezing the window.
  const width = m - start + 1
  const size = (n - start + 1) * width
  let i = start, j = start
  if (i < n && j < m && size <= 4_000_000) {
    const lcs = new Uint32Array(size)
    const at = (x, y) => (x - start) * width + y - start
    for (let x = n - 1; x >= start; x--) {
      for (let y = m - 1; y >= start; y--) {
        const index = at(x, y)
        lcs[index] = a[x] === b[y] ? lcs[index + width + 1] + 1 : Math.max(lcs[index + width], lcs[index + 1])
      }
    }
    while (i < n && j < m) {
      if (a[i] === b[j]) { out.push({ kind: 'same', text: a[i] }); i++; j++ }
      else if (lcs[at(i + 1, j)] >= lcs[at(i, j + 1)]) out.push({ kind: 'removed', text: a[i++] })
      else out.push({ kind: 'added', text: b[j++] })
    }
  }
  while (i < n) out.push({ kind: 'removed', text: a[i++] })
  while (j < m) out.push({ kind: 'added', text: b[j++] })
  while (i < a.length) out.push({ kind: 'same', text: a[i++] })
  return out
}
