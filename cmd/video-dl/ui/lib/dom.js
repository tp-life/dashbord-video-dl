// Lightweight DOM builder and formatting helpers.

export function el(tag, props = {}, ...children) {
  const node = document.createElement(tag)
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue
    if (k === 'dataset') Object.assign(node.dataset, v)
    else if (k === 'style' && typeof v === 'object') Object.assign(node.style, v)
    else if (k in node) node[k] = v
    else node.setAttribute(k, String(v))
  }
  for (const c of children.flat()) {
    if (c !== null && c !== undefined && c !== false) node.append(c)
  }
  return node
}

export function fmtBytes(n) {
  if (!n || n <= 0) return ''
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

export function fmtDur(sec) {
  if (!sec || sec <= 0 || !Number.isFinite(sec)) return ''
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  const pad = (x) => String(x).padStart(2, '0')
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
}

export function fmtViews(n) {
  if (!n || n <= 0) return ''
  if (n >= 100000000) return `${(n / 100000000).toFixed(1)}亿播放`
  if (n >= 10000) return `${(n / 10000).toFixed(1)}万播放`
  return `${n} 播放`
}

export function isActiveTask(t) {
  return t.status === 'queued' || t.status === 'downloading' || t.status === 'merging'
}

export function taskStatusLabel(t) {
  switch (t.status) {
    case 'queued': return '排队中'
    case 'downloading': return t.stage || '下载中'
    case 'merging': return t.stage || '合并/转码中'
    case 'completed': return '已完成'
    case 'failed': return '失败'
    case 'cancelled': return '已取消'
    default: return t.status
  }
}

export function isHttpUrl(text) {
  return /^https?:\/\/\S+/i.test(String(text || '').trim())
}
