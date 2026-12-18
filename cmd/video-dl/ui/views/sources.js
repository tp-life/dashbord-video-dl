// Data Sources Management view: enable/disable via pill switches, reorder, test connectivity,
// edit builtin/custom sources, reset builtin defaults, and add custom sources.

import { el } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

const CUSTOM_TYPES = [
  { value: 'custom_meting', label: '自建 Meting 音乐 API', hint: '支持网易/QQ/酷狗等聚合搜歌与直链解析' },
  { value: 'custom_netease', label: '自建 NeteaseCloudMusicApi', hint: '配合网易云 API 实例与可选 Cookie 使用' },
  { value: 'subsonic', label: 'Subsonic / Navidrome 自建曲库', hint: '支持搜歌、歌手连播、随机电台与无损直链' },
  { value: 'rss', label: 'RSS / Atom 播客或视频订阅源', hint: '支持 RSS 2.0 / Atom / YouTube 频道订阅' },
  { value: 'json_feed', label: '自定义 JSON Feed 聚合源', hint: '支持 {query} 与 {page} 占位符模板' },
]

const CAP_LABELS = {
  video_search: '视频搜索',
  video_feed: '视频推荐',
  music_search: '音乐搜索',
  music_feed: '音乐电台',
  lyrics: '歌词',
  stream_resolve: '流解析',
}

export function createSourcesView({ api, getSources, getCookies, onReloadSources }) {
  const root = el('div', { className: 'vdl-list' })
  let editingId = ''
  let showAddForm = false
  const testResults = new Map()

  const moveSource = async (id, delta) => {
    const list = [...(getSources?.() || [])]
    const idx = list.findIndex((s) => s.id === id)
    const target = idx + delta
    if (idx < 0 || target < 0 || target >= list.length) return
    ;[list[idx], list[target]] = [list[target], list[idx]]
    try {
      await api('sources/reorder', {
        method: 'POST',
        body: JSON.stringify({ ids: list.map((s) => s.id) }),
      })
      await onReloadSources?.()
    } catch (e) {
      alert(e.message)
    }
  }

  const toggleEnabled = async (src, enabled) => {
    try {
      await api(`sources/${encodeURIComponent(src.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ ...src, enabled }),
      })
      await onReloadSources?.()
    } catch (e) {
      alert(e.message)
    }
  }

  const runTest = async (src) => {
    testResults.set(src.id, { testing: true })
    render()
    try {
      const res = await api(`sources/${encodeURIComponent(src.id)}/test`, { method: 'POST' })
      testResults.set(src.id, { testing: false, ...res })
    } catch (e) {
      testResults.set(src.id, { testing: false, ok: false, message: e.message })
    }
    render()
  }

  const renderEditForm = (src) => {
    const cookies = getCookies?.() || []
    const fName = el('input', { className: 'db-input', value: src.name || '' })
    const fBase = el('input', { className: 'db-input', value: src.base_url || '', placeholder: '接口根地址或订阅 URL（内置源可留空）' })
    const fProxy = el('input', { className: 'db-input', value: src.proxy || '', placeholder: '留空继承全局代理，填 direct 强制直连' })
    const fCookie = el(
      'select',
      { className: 'vdl-select' },
      el('option', { value: '', textContent: '按域名自动匹配 Cookie' }),
      el('option', { value: 'none', textContent: '不使用 Cookie' }),
      ...cookies.map((c) => el('option', { value: c.key, textContent: `${c.key} (${c.entries}条)`, selected: src.cookie_key === c.key })),
    )
    if (src.cookie_key) fCookie.value = src.cookie_key

    const fUser = el('input', { className: 'db-input', value: src.auth?.username || '', placeholder: 'Subsonic 用户名（可选）' })
    const fPass = el('input', {
      className: 'db-input',
      type: 'password',
      placeholder: src.auth?.has_secret ? '已保存密钥（留空保持不变）' : '密码（可选）',
    })
    const fToken = el('input', {
      className: 'db-input',
      type: 'password',
      placeholder: src.auth?.has_secret ? '已保存 Token（留空保持不变）' : 'Bearer Token（可选）',
    })

    const opts = { ...(src.options || {}) }
    const optInputs = {}
    const extraFields = []
    if (src.type === 'bilibili') {
      optInputs.default_category = el('input', { className: 'db-input', value: opts.default_category || 'popular', placeholder: 'popular / rank / all' })
      extraFields.push(el('div', { className: 'vdl-field' }, el('label', { textContent: '默认推荐分区' }), optInputs.default_category))
    } else if (src.type === 'youtube') {
      optInputs.channels = el('input', { className: 'db-input', value: opts.channels || '', placeholder: '多个频道 UC... ID 用逗号分隔' })
      optInputs.region = el('input', { className: 'db-input', value: opts.region || 'US', placeholder: '地区代码，如 US / JP / TW' })
      extraFields.push(
        el('div', { className: 'vdl-field' }, el('label', { textContent: '订阅 YouTube 频道 ID（可选）' }), optInputs.channels),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '地区代码' }), optInputs.region),
      )
    } else if (src.type === 'meting' || src.type === 'custom_meting') {
      optInputs.provider = el(
        'select',
        { className: 'vdl-select' },
        ...['netease', 'tencent', 'kugou', 'kuwo', 'baidu'].map((p) =>
          el('option', { value: p, textContent: p, selected: (opts.provider || 'netease') === p }),
        ),
      )
      extraFields.push(el('div', { className: 'vdl-field' }, el('label', { textContent: 'Meting 音乐平台' }), optInputs.provider))
    } else if (src.type === 'json_feed') {
      optInputs.kind = el(
        'select',
        { className: 'vdl-select' },
        el('option', { value: 'video', textContent: '视频', selected: (opts.kind || 'video') === 'video' }),
        el('option', { value: 'music', textContent: '音乐', selected: opts.kind === 'music' }),
      )
      extraFields.push(el('div', { className: 'vdl-field' }, el('label', { textContent: '默认内容类型' }), optInputs.kind))
    }

    const msgEl = el('span', { className: 'vdl-meta-line' })
    const saveBtn = el('button', {
      className: 'db-btn db-btn-primary vdl-btn-sm',
      type: 'button',
      textContent: '保存修改',
      onclick: async () => {
        saveBtn.disabled = true
        msgEl.textContent = '保存中…'
        try {
          const nextOpts = { ...opts }
          for (const [k, node] of Object.entries(optInputs)) {
            nextOpts[k] = node.value.trim()
          }
          const payload = {
            ...src,
            name: fName.value.trim() || src.name,
            base_url: fBase.value.trim(),
            proxy: fProxy.value.trim(),
            cookie_key: fCookie.value,
            options: nextOpts,
            auth: {
              username: fUser.value.trim(),
              password: fPass.value,
              token: fToken.value,
            },
          }
          await api(`sources/${encodeURIComponent(src.id)}`, {
            method: 'PUT',
            body: JSON.stringify(payload),
          })
          editingId = ''
          await onReloadSources?.()
        } catch (e) {
          msgEl.textContent = `保存失败：${e.message}`
        } finally {
          saveBtn.disabled = false
        }
      },
    })

    const showAuth = src.type === 'subsonic' || src.type === 'json_feed' || !src.builtin

    return el(
      'div',
      { className: 'vdl-probe', style: { display: 'flex' } },
      el(
        'div',
        { className: 'vdl-settings-grid' },
        el('div', { className: 'vdl-field' }, el('label', { textContent: '显示名称' }), fName),
        src.type !== 'local' && el('div', { className: 'vdl-field' }, el('label', { textContent: '接口地址 / URL' }), fBase),
        src.type !== 'local' && el('div', { className: 'vdl-field' }, el('label', { textContent: '单源代理覆盖' }), fProxy),
        src.type !== 'local' && el('div', { className: 'vdl-field' }, el('label', { textContent: '绑定 Cookie' }), fCookie),
        ...extraFields,
        showAuth && el('div', { className: 'vdl-field' }, el('label', { textContent: '认证用户名' }), fUser),
        showAuth && el('div', { className: 'vdl-field' }, el('label', { textContent: '认证密码（仅本机 0600 保存）' }), fPass),
        showAuth && el('div', { className: 'vdl-field' }, el('label', { textContent: '认证 Token（可选）' }), fToken),
      ),
      el(
        'div',
        { className: 'vdl-actions' },
        saveBtn,
        el('button', { className: 'db-btn vdl-btn-sm', type: 'button', textContent: '取消', onclick: () => { editingId = ''; render() } }),
        msgEl,
      ),
    )
  }

  const renderAddForm = () => {
    const fType = el(
      'select',
      { className: 'vdl-select' },
      ...CUSTOM_TYPES.map((t) => el('option', { value: t.value, textContent: t.label })),
    )
    const hintEl = el('div', { className: 'vdl-meta-line', textContent: CUSTOM_TYPES[0].hint })
    const fName = el('input', { className: 'db-input', placeholder: '例如：我的 Navidrome / 自建 Meting / 科技播客' })
    const fBase = el('input', { className: 'db-input', placeholder: '输入接口根地址或 RSS 订阅链接' })
    const fProxy = el('input', { className: 'db-input', placeholder: '可选：留空继承全局代理，或填 direct' })
    const fUser = el('input', { className: 'db-input', placeholder: 'Subsonic 用户名（仅 Subsonic 需要）' })
    const fPass = el('input', { className: 'db-input', type: 'password', placeholder: 'Subsonic 密码（仅 Subsonic 需要）' })
    const fToken = el('input', { className: 'db-input', type: 'password', placeholder: '可选 Bearer Token' })
    const fProvider = el(
      'select',
      { className: 'vdl-select' },
      ...['netease', 'tencent', 'kugou', 'kuwo'].map((p) => el('option', { value: p, textContent: p })),
    )

    const authRow = el('div', { className: 'vdl-settings-grid' })
    const syncTypeFields = () => {
      const t = CUSTOM_TYPES.find((x) => x.value === fType.value)
      hintEl.textContent = t ? t.hint : ''
      const extras = []
      if (fType.value === 'custom_meting') {
        extras.push(el('div', { className: 'vdl-field' }, el('label', { textContent: 'Meting 音乐平台' }), fProvider))
      }
      if (fType.value === 'subsonic') {
        extras.push(
          el('div', { className: 'vdl-field' }, el('label', { textContent: '用户名' }), fUser),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '密码' }), fPass),
        )
      }
      if (fType.value === 'json_feed' || fType.value === 'custom_netease') {
        extras.push(el('div', { className: 'vdl-field' }, el('label', { textContent: 'Bearer Token（可选）' }), fToken))
      }
      authRow.replaceChildren(...extras)
    }
    fType.onchange = syncTypeFields
    syncTypeFields()

    const msgEl = el('span', { className: 'vdl-meta-line' })
    const createBtn = el('button', {
      className: 'db-btn db-btn-primary vdl-btn-sm',
      type: 'button',
      textContent: '添加数据源',
      onclick: async () => {
        if (!fName.value.trim() || !fBase.value.trim()) {
          msgEl.textContent = '请填写名称与接口地址'
          return
        }
        createBtn.disabled = true
        msgEl.textContent = '添加中…'
        try {
          const options = {}
          if (fType.value === 'custom_meting') options.provider = fProvider.value
          await api('sources', {
            method: 'POST',
            body: JSON.stringify({
              name: fName.value.trim(),
              type: fType.value,
              enabled: true,
              base_url: fBase.value.trim(),
              proxy: fProxy.value.trim(),
              options,
              auth: {
                username: fUser.value.trim(),
                password: fPass.value,
                token: fToken.value,
              },
            }),
          })
          showAddForm = false
          await onReloadSources?.()
        } catch (e) {
          msgEl.textContent = `添加失败：${e.message}`
        } finally {
          createBtn.disabled = false
        }
      },
    })

    return el(
      'div',
      { className: 'vdl-section' },
      el('h3', { textContent: '新增自定义数据源' }),
      hintEl,
      el(
        'div',
        { className: 'vdl-settings-grid' },
        el('div', { className: 'vdl-field' }, el('label', { textContent: '协议类型' }), fType),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '数据源名称' }), fName),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '接口地址 / 订阅 URL' }), fBase),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '代理覆盖（可选）' }), fProxy),
      ),
      authRow,
      el(
        'div',
        { className: 'vdl-actions' },
        createBtn,
        el('button', { className: 'db-btn vdl-btn-sm', type: 'button', textContent: '取消', onclick: () => { showAddForm = false; render() } }),
        msgEl,
      ),
    )
  }

  const render = () => {
    const sources = getSources?.() || []
    const topBar = el(
      'div',
      { className: 'vdl-toolbar' },
      el('span', { className: 'vdl-meta-line', textContent: '按优先级从上到下排序：靠前的音乐源会在跨源回退与搜索聚合中优先匹配。' }),
      el(
        'button',
        {
          className: 'db-btn db-btn-primary vdl-btn-sm',
          type: 'button',
          onclick: () => { showAddForm = !showAddForm; render() },
        },
        icon(showAddForm ? 'x' : 'plus', 14),
        showAddForm ? '收起表单' : '添加自定义源',
      ),
    )

    const cards = sources.map((src, idx) => {
      const tr = testResults.get(src.id)
      const capText = (src.capabilities || []).map((c) => CAP_LABELS[c] || c).join(' · ')
      const enCheck = el('input', {
        type: 'checkbox',
        checked: !!src.enabled,
        onchange: () => void toggleEnabled(src, enCheck.checked),
      })

      let testStatus = null
      if (tr) {
        if (tr.testing) {
          testStatus = el('span', { className: 'vdl-status-text', textContent: '测速中…' })
        } else {
          testStatus = el('span', {
            className: `vdl-status-text ${tr.ok ? 'ok' : 'err'}`,
            textContent: tr.ok
              ? `可用 · ${tr.latency_ms}ms${tr.sample_count ? ` (${tr.sample_count}条)` : ''}`
              : `不可用：${tr.message || '连接失败'}`,
          })
        }
      }

      const metaParts = [
        src.builtin ? '内置' : '自定义',
        src.type,
        capText,
        src.proxy ? `代理 ${src.proxy}` : '',
        src.auth?.has_secret ? '已配置密钥' : '',
      ].filter(Boolean)

      return el(
        'div',
        { className: 'vdl-task' },
        el(
          'div',
          { className: 'vdl-task-top' },
          el(
            'div',
            { className: 'vdl-task-body' },
            el(
              'div',
              { className: 'vdl-actions' },
              el('label', { className: 'vdl-switch', style: { fontWeight: '600' } }, enCheck, src.name),
              testStatus,
            ),
            el(
              'div',
              { className: 'vdl-meta-line' },
              el('span', { textContent: metaParts.join(' · ') }),
              src.base_url && el('span', { className: 'db-mono', textContent: src.base_url }),
            ),
          ),
          el(
            'div',
            { className: 'vdl-actions' },
            el('button', { className: 'vdl-icon-btn', type: 'button', disabled: idx === 0, title: '上移优先级', onclick: () => void moveSource(src.id, -1) }, icon('arrowUp', 15)),
            el('button', { className: 'vdl-icon-btn', type: 'button', disabled: idx === sources.length - 1, title: '下移优先级', onclick: () => void moveSource(src.id, 1) }, icon('arrowDown', 15)),
            el('button', { className: 'db-btn vdl-btn-sm', type: 'button', textContent: '测试', onclick: () => void runTest(src) }),
            el('button', {
              className: 'db-btn vdl-btn-sm',
              type: 'button',
              textContent: editingId === src.id ? '收起' : '编辑',
              onclick: () => { editingId = editingId === src.id ? '' : src.id; render() },
            }),
            src.builtin
              ? el('button', {
                  className: 'vdl-icon-btn',
                  type: 'button',
                  title: '重置为默认配置',
                  onclick: async () => {
                    if (!confirm(`将内置源「${src.name}」恢复为默认配置？`)) return
                    await api(`sources/${encodeURIComponent(src.id)}/reset`, { method: 'POST' })
                    editingId = ''
                    await onReloadSources?.()
                  },
                }, icon('refresh', 14))
              : el('button', {
                  className: 'vdl-icon-btn',
                  type: 'button',
                  title: '删除自定义源',
                  onclick: async () => {
                    if (!confirm(`确定删除自定义数据源「${src.name}」？`)) return
                    await api(`sources/${encodeURIComponent(src.id)}`, { method: 'DELETE' })
                    editingId = ''
                    await onReloadSources?.()
                  },
                }, icon('trash', 14)),
          ),
        ),
        editingId === src.id ? renderEditForm(src) : null,
      )
    })

    root.replaceChildren(topBar, showAddForm ? renderAddForm() : null, ...cards)
  }

  render()
  return { node: root, refresh: render }
}
