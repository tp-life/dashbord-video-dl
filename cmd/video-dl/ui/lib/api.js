// API & proxy URL helpers bound to Dashbord connector ctx.

export function createApi(ctx) {
  const proxyUrl = (path) =>
    `/api/x/${encodeURIComponent(ctx.pluginId)}/${String(path).replace(/^\/+/, '')}`

  const api = async (path, init = {}) => {
    const headers = { ...(init.headers || {}) }
    if (init.body && !headers['Content-Type']) {
      headers['Content-Type'] = 'application/json'
    }
    const res = await ctx.connector.fetch(path, { ...init, headers })
    const body = await res.json().catch(() => ({}))
    if (!res.ok) throw new Error(body.error || `HTTP ${res.status}`)
    return body
  }

  const thumbUrl = (raw) => {
    if (!raw) return ''
    if (raw.startsWith('/api/')) return proxyUrl(raw.replace(/^\/api\//, ''))
    return proxyUrl(`media/thumb?u=${encodeURIComponent(raw)}`)
  }

  const streamProxyUrl = (apiStreamPath) => {
    if (!apiStreamPath) return ''
    return proxyUrl(String(apiStreamPath).replace(/^\/?api\//, ''))
  }

  return { api, proxyUrl, thumbUrl, streamProxyUrl }
}
