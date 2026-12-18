// Settings & Sources container view with clean underline tabs:
// 数据源管理 | 下载与代理 | 站点 Cookies | 依赖工具

import { el, fmtBytes } from '../lib/dom.js'
import { icon } from '../lib/icons.js'
import { createSourcesView } from './sources.js'

export function createSettingsView({
  api,
  getSettings,
  getCookies,
  getTools,
  getSources,
  onReloadMeta,
  onReloadSources,
  onOpenDownloadDir,
}) {
  const root = el('div', { className: 'vdl-list' })
  let subTab = 'sources' // sources | general | cookies | tools

  const tabsBar = el('div', { className: 'vdl-tabs' })
  const body = el('div', { className: 'vdl-list' })
  root.append(tabsBar, body)

  const sourcesView = createSourcesView({
    api,
    getSources,
    getCookies,
    onReloadSources,
  })

  const renderGeneral = () => {
    const settings = getSettings?.()
    if (!settings) return el('div', { className: 'vdl-empty', textContent: '正在加载设置…' })

    const fDir = el('input', { className: 'db-input', value: settings.download_dir || '' })
    const fConc = el('input', { className: 'db-input', type: 'number', min: 1, max: 6, value: settings.max_concurrent || 2 })
    const fQual = el(
      'select',
      { className: 'vdl-select' },
      ...['best', '2160p', '1080p', '720p', '480p', 'audio'].map((v) =>
        el('option', { value: v, textContent: v === 'best' ? '最高画质' : v === 'audio' ? '仅音频' : v, selected: settings.default_quality === v }),
      ),
    )
    const fCont = el(
      'select',
      { className: 'vdl-select' },
      ...['mp4', 'mkv', 'webm', 'auto'].map((v) => el('option', { value: v, textContent: v.toUpperCase(), selected: settings.default_container === v })),
    )
    const fAudio = el(
      'select',
      { className: 'vdl-select' },
      ...['m4a', 'mp3', 'opus', 'flac', 'wav'].map((v) => el('option', { value: v, textContent: v.toUpperCase(), selected: settings.audio_format === v })),
    )
    const fStreamQual = el(
      'select',
      { className: 'vdl-select' },
      ...['720p', '1080p', '480p', 'best'].map((v) =>
        el('option', { value: v, textContent: v === 'best' ? '最高画质' : v, selected: (settings.stream_quality || '720p') === v }),
      ),
    )
    const fCacheSub = el('input', { className: 'db-input', value: settings.cache_subdir || 'cache', placeholder: '如 cache' })
    const fTmpl = el('input', { className: 'db-input db-mono', value: settings.filename_template || '' })
    const fProxy = el('input', { className: 'db-input', placeholder: '留空直连，如 HTTP 或 SOCKS5 代理地址', value: settings.proxy || '' })
    const fRate = el('input', { className: 'db-input', placeholder: '留空不限速，如 5M / 500K', value: settings.rate_limit || '' })
    const fSubLangs = el('input', { className: 'db-input', value: settings.sub_langs || '' })
    const fYtPath = el('input', { className: 'db-input db-mono', placeholder: '留空自动探测 PATH', value: settings.ytdlp_path || '' })
    const fFfPath = el('input', { className: 'db-input db-mono', placeholder: '留空自动探测 PATH', value: settings.ffmpeg_path || '' })

    const cEmbedSubs = el('input', { type: 'checkbox', checked: !!settings.embed_subs })
    const cWriteSubs = el('input', { type: 'checkbox', checked: !!settings.write_subs })
    const cThumb = el('input', { type: 'checkbox', checked: !!settings.embed_thumbnail })
    const cMeta = el('input', { type: 'checkbox', checked: !!settings.embed_metadata })
    const cAutoFallback = el('input', { type: 'checkbox', checked: settings.auto_fallback !== false })
    const saveMsg = el('span', { className: 'vdl-meta-line' })

    const saveBtn = el('button', {
      className: 'db-btn db-btn-primary vdl-btn-sm',
      type: 'button',
      textContent: '保存设置',
      onclick: async () => {
        saveBtn.disabled = true
        saveMsg.textContent = '保存中…'
        try {
          await api('settings', {
            method: 'PUT',
            body: JSON.stringify({
              download_dir: fDir.value.trim(),
              max_concurrent: Number(fConc.value) || 2,
              default_quality: fQual.value,
              default_container: fCont.value,
              audio_format: fAudio.value,
              stream_quality: fStreamQual.value,
              cache_subdir: fCacheSub.value.trim(),
              auto_fallback: cAutoFallback.checked,
              filename_template: fTmpl.value.trim(),
              proxy: fProxy.value.trim(),
              rate_limit: fRate.value.trim(),
              sub_langs: fSubLangs.value.trim(),
              embed_subs: cEmbedSubs.checked,
              write_subs: cWriteSubs.checked,
              embed_thumbnail: cThumb.checked,
              embed_metadata: cMeta.checked,
              ytdlp_path: fYtPath.value.trim(),
              ffmpeg_path: fFfPath.value.trim(),
            }),
          })
          saveMsg.textContent = '已保存'
          await onReloadMeta?.()
        } catch (e) {
          saveMsg.textContent = `保存失败：${e.message}`
        } finally {
          saveBtn.disabled = false
        }
      },
    })

    return el(
      'div',
      { className: 'vdl-section' },
      el('h3', { textContent: '下载、在线播放与代理设置' }),
      el(
        'div',
        { className: 'vdl-settings-grid' },
        el('div', { className: 'vdl-field' }, el('label', { textContent: '下载目录（本机/容器路径）' }), fDir),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '最大并发数 (1–6)' }), fConc),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '默认下载画质' }), fQual),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '默认在线播放画质' }), fStreamQual),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '默认容器格式' }), fCont),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '提取音频格式' }), fAudio),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '高清缓存子目录' }), fCacheSub),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '全局代理地址 (HTTP/SOCKS5)' }), fProxy),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '下载限速' }), fRate),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '默认字幕语言' }), fSubLangs),
        el('div', { className: 'vdl-field' }, el('label', { textContent: '文件名模板 (yt-dlp -o)' }), fTmpl),
        el('div', { className: 'vdl-field' }, el('label', { textContent: 'yt-dlp 路径覆盖（可选）' }), fYtPath),
        el('div', { className: 'vdl-field' }, el('label', { textContent: 'ffmpeg 路径覆盖（可选）' }), fFfPath),
      ),
      el(
        'div',
        { className: 'vdl-quick-opts' },
        el('label', { className: 'vdl-switch' }, cAutoFallback, '音乐 VIP / 失败自动跨源回退'),
        el('label', { className: 'vdl-switch' }, cEmbedSubs, '默认内封字幕'),
        el('label', { className: 'vdl-switch' }, cWriteSubs, '单独保存字幕文件'),
        el('label', { className: 'vdl-switch' }, cThumb, '内嵌视频封面'),
        el('label', { className: 'vdl-switch' }, cMeta, '写入媒体元数据'),
      ),
      el(
        'div',
        { className: 'vdl-actions' },
        saveBtn,
        el('button', { className: 'db-btn vdl-btn-sm', type: 'button', onclick: () => onOpenDownloadDir?.() }, icon('folder', 14), '打开下载目录'),
        saveMsg,
      ),
    )
  }

  const renderCookies = () => {
    const cookies = getCookies?.() || []
    const ckKey = el('input', { className: 'db-input', placeholder: '站点域名或 default（如 bilibili.com、youtube.com、music.163.com）' })
    const ckBody = el('textarea', { className: 'vdl-textarea', placeholder: '粘贴 Netscape 格式的 cookies.txt 内容（仅存连接器本机 0600 文件，不参与同步）' })
    const ckFile = el('input', { type: 'file', accept: '.txt,text/plain', style: { display: 'none' } })
    ckFile.onchange = async () => {
      const file = ckFile.files?.[0]
      if (!file) return
      ckBody.value = await file.text()
      if (!ckKey.value.trim()) {
        const base = file.name.replace(/\.txt$/i, '').replace(/^cookies[_.-]?/i, '')
        if (base) ckKey.value = base.toLowerCase()
      }
    }
    const ckMsg = el('span', { className: 'vdl-meta-line' })
    const ckSaveBtn = el('button', {
      className: 'db-btn db-btn-primary vdl-btn-sm',
      type: 'button',
      textContent: '保存 Cookie',
      onclick: async () => {
        if (!ckKey.value.trim() || !ckBody.value.trim()) {
          ckMsg.textContent = '请填写站点名和 Cookie 内容'
          return
        }
        ckSaveBtn.disabled = true
        try {
          await api('cookies', { method: 'POST', body: JSON.stringify({ key: ckKey.value.trim(), content: ckBody.value }) })
          ckKey.value = ''
          ckBody.value = ''
          ckMsg.textContent = '已保存（0600 权限落盘）'
          await onReloadMeta?.()
        } catch (e) {
          ckMsg.textContent = e.message
        } finally {
          ckSaveBtn.disabled = false
        }
      },
    })

    return el(
      'div',
      { className: 'vdl-section' },
      el('h3', { textContent: '站点 Cookies 管理' }),
      el('div', { className: 'vdl-meta-line', textContent: '按域名命名（如 bilibili.com、youtube.com、music.163.com）时自动匹配下载与在线源；命名为 default 作为全局兜底。' }),
      ...cookies.map((c) =>
        el(
          'div',
          { className: 'vdl-cookie-row' },
          el('div', {}, el('strong', { className: 'db-mono', textContent: c.key }), el('span', { className: 'vdl-meta-line', style: { display: 'inline', marginLeft: '10px' }, textContent: `${c.entries} 条 Cookie · ${fmtBytes(c.size)}` })),
          el('button', {
            className: 'vdl-icon-btn',
            type: 'button',
            title: '删除 Cookie',
            onclick: () => confirm(`删除「${c.key}」的 Cookie？`) && api(`cookies/${encodeURIComponent(c.key)}`, { method: 'DELETE' }).then(() => onReloadMeta?.()),
          }, icon('trash', 15)),
        ),
      ),
      ckKey,
      ckBody,
      ckFile,
      el(
        'div',
        { className: 'vdl-actions' },
        ckSaveBtn,
        el('button', { className: 'db-btn vdl-btn-sm', type: 'button', textContent: '从 .txt 文件导入', onclick: () => ckFile.click() }),
        ckMsg,
      ),
    )
  }

  const renderTools = () => {
    const tools = getTools?.()
    const updateOut = el('pre', { className: 'vdl-log', style: { display: 'none' } })
    const updateBtn = el('button', {
      className: 'db-btn db-btn-primary vdl-btn-sm',
      type: 'button',
      textContent: '检查 / 更新 yt-dlp',
      onclick: async () => {
        updateBtn.disabled = true
        updateOut.style.display = 'block'
        updateOut.textContent = '正在执行 yt-dlp -U…'
        try {
          const res = await api('tools/update-ytdlp', { method: 'POST' })
          updateOut.textContent = res.output || (res.ok ? '已检查更新' : res.error)
          await onReloadMeta?.()
        } catch (e) {
          updateOut.textContent = e.message
        } finally {
          updateBtn.disabled = false
        }
      },
    })

    return el(
      'div',
      { className: 'vdl-section' },
      el('h3', { textContent: '依赖工具状态' }),
      el(
        'div',
        { className: 'vdl-tool-row' },
        el(
          'div',
          { className: 'vdl-list', style: { gap: '6px' } },
          el('div', { textContent: `yt-dlp：${tools?.ytdlp?.installed ? `${tools.ytdlp.version} (${tools.ytdlp.path})` : '未安装'}` }),
          el('div', { className: 'vdl-meta-line', textContent: `ffmpeg：${tools?.ffmpeg?.installed ? `${tools.ffmpeg.version} (${tools.ffmpeg.path})` : '未安装（1080p+ 合流与抽音频需要 ffmpeg）'}` }),
        ),
        el(
          'div',
          { className: 'vdl-actions' },
          updateBtn,
          el('button', { className: 'db-btn vdl-btn-sm', type: 'button', onclick: () => onReloadMeta?.() }, icon('refresh', 14), '重新检测'),
        ),
      ),
      updateOut,
    )
  }

  const render = () => {
    const tabs = [
      { id: 'sources', label: '数据源管理' },
      { id: 'general', label: '下载与代理' },
      { id: 'cookies', label: '站点 Cookies' },
      { id: 'tools', label: '依赖工具' },
    ]
    tabsBar.replaceChildren(
      ...tabs.map((t) =>
        el('button', {
          className: `vdl-tab ${subTab === t.id ? 'active' : ''}`,
          type: 'button',
          textContent: t.label,
          onclick: () => { subTab = t.id; render() },
        }),
      ),
    )

    if (subTab === 'sources') {
      sourcesView.refresh()
      body.replaceChildren(sourcesView.node)
    } else if (subTab === 'general') {
      body.replaceChildren(renderGeneral())
    } else if (subTab === 'cookies') {
      body.replaceChildren(renderCookies())
    } else {
      body.replaceChildren(renderTools())
    }
  }

  render()
  return { node: root, refresh: render }
}
