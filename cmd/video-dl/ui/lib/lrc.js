// LRC synchronized lyrics parser and binary-search active line lookup.

const TIME_RE = /\[(\d{1,2}):(\d{2})(?:[.:](\d{1,3}))?\]/g

/**
 * Parses LRC text into sorted [{ time: seconds, text: string }].
 * @param {string} raw
 * @returns {Array<{time: number, text: string}>}
 */
export function parseLrc(raw) {
  if (!raw || typeof raw !== 'string') return []
  const lines = []
  for (const row of raw.replace(/\r\n/g, '\n').split('\n')) {
    const matches = [...row.matchAll(TIME_RE)]
    if (!matches.length) continue
    const text = row.replace(TIME_RE, '').trim()
    if (!text) continue
    for (const m of matches) {
      const min = Number(m[1]) || 0
      const sec = Number(m[2]) || 0
      const fracStr = m[3] || '0'
      const frac = fracStr.length === 3 ? Number(fracStr) / 1000 : Number(fracStr) / Math.pow(10, fracStr.length)
      lines.push({ time: min * 60 + sec + frac, text })
    }
  }
  lines.sort((a, b) => a.time - b.time)
  return lines
}

/**
 * Returns the index of the active lyric line for currentTime (or -1 if before first line).
 * @param {Array<{time: number, text: string}>} lines
 * @param {number} currentTime
 */
export function findActiveLrcIndex(lines, currentTime) {
  if (!lines || !lines.length) return -1
  let lo = 0
  let hi = lines.length - 1
  let ans = -1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (lines[mid].time <= currentTime + 0.15) {
      ans = mid
      lo = mid + 1
    } else {
      hi = mid - 1
    }
  }
  return ans
}
