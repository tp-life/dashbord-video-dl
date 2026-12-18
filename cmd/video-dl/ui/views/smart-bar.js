// Unified smart command bar: paste URL to probe/download (single video or collection/playlist),
// or type keywords to search videos/music/artists.

import { el, fmtBytes, fmtDur, isHttpUrl } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

export function createSmartBar({
  api,
  getCookies,
  getSettings,
  onSearch,
  onPlayArtist,
  onPlayCollection,
  onCollectItems,
  onEnqueued,
}) {
  const wrap = el('div', { className: 'vdl-composer' })
  const leadIcon = el('span', { className: 'vdl-smart-lead' }, icon('search', 17))
  const input = el('input', {
    className: 'vdl-smart-input',
    type: 'text',
    placeholder: '搜索音乐、视频、歌手，或粘贴任意视频 / 合集链接解析下载…',
  })

  const primaryBtn = el('button', { className: 'db-btn db-btn-primary vdl-btn-sm', type: 'submit', textContent: '搜索' })
  const probeBtn = el('button', { className: 'db-btn vdl-btn-sm', type: 'button', style: { display: 'none' } }, icon('sliders', 14), '解析画质')
  const colBtn = el('button', { className: 'db-btn vdl-btn-sm', type: 'button', style: { display: 'none' } }, icon('list', 14), '解析合集')
  const searchVideoBtn = el('button', { className: 'vdl-quick-link', type: 'button' }, icon('video', 14), '搜视频')
  const searchMusicBtn = el('button', { className: 'vdl-quick-link', type: 'button' }, icon('music', 14), '搜音乐')
  const playArtistBtn = el('button', { className: 'vdl-quick-link', type: 'button' }, icon('user', 14), '播此歌手')

  const qualitySel = el(
    'select',
    { className: 'vdl-select', title: '清晰度预设' },
    el('option', { value: 'best', textContent: '最高画质' }),
    el('option', { value: '2160p', textContent: '4K (2160p)' }),
    el('option', { value: '1080p', textContent: '1080p', selected: true }),
    el('option', { value: '720p', textContent: '720p' }),
    el('option', { value: '480p', textContent: '480p' }),
    el('option', { value: 'audio', textContent: '仅音频' }),
  )
  const containerSel = el(
    'select',
    { className: 'vdl-select', title: '输出封装格式' },
    el('option', { value: 'mp4', textContent: 'MP4' }),
    el('option', { value: 'mkv', textContent: 'MKV' }),
    el('option', { value: 'webm', textContent: 'WebM' }),
    el('option', { value: 'auto', textContent: '自动封装' }),
  )
  const cookieSel = el('select', { className: 'vdl-select', title: 'Cookie 配置' })
  const subdirInput = el('input', { className: 'db-input vdl-subdir', placeholder: '可选子目录（如 合集名）' })
  const embedSubCheck = el('input', { type: 'checkbox' })
  const dlOptsRow = el(
    'div',
    { className: 'vdl-quick-opts', style: { display: 'none' } },
    qualitySel,
    containerSel,
    cookieSel,
    subdirInput,
    el('label', { className: 'vdl-switch' }, embedSubCheck, '内封字幕'),
  )
  const quickSearchRow = el(
    'div',
    { className: 'vdl-quick-opts' },
    searchVideoBtn,
    searchMusicBtn,
    playArtistBtn,
  )

  const msgEl = el('div', { className: 'vdl-meta-line' })
  const probeArea = el('div', { className: 'vdl-probe', style: { display: 'none' } })
  let currentProbe = null
  let currentCollection = null
  let selectedEpSet = new Set()

  const updateModeUI = () => {
    const urlMode = isHttpUrl(input.value)
    leadIcon.replaceChildren(icon(urlMode ? 'link' : 'search', 17))
    primaryBtn.textContent = urlMode ? '立即下载' : '搜索'
    probeBtn.style.display = urlMode ? 'inline-flex' : 'none'
    colBtn.style.display = urlMode ? 'inline-flex' : 'none'
    dlOptsRow.style.display = urlMode ? 'flex' : 'none'
    quickSearchRow.style.display = urlMode ? 'none' : 'flex'
  }

  input.oninput = updateModeUI

  const refreshSelectors = () => {
    const cookies = getCookies?.() || []
    const settings = getSettings?.()
    const prevCookie = cookieSel.value
    cookieSel.replaceChildren(
      el('option', { value: '', textContent: 'Cookie: 按域名自动匹配' }),
      el('option', { value: 'none', textContent: '不使用 Cookie' }),
      ...cookies.map((c) => el('option', { value: c.key, textContent: `Cookie: ${c.key} (${c.entries}条)` })),
    )
    if (prevCookie) cookieSel.value = prevCookie
    if (settings && !currentProbe && !currentCollection) {
      qualitySel.value = settings.default_quality || '1080p'
      containerSel.value = settings.default_container || 'mp4'
      embedSubCheck.checked = !!settings.embed_subs
    }
  }

  const renderCollectionPanel = () => {
    if (!currentCollection) {
      probeArea.style.display = 'none'
      probeArea.replaceChildren()
      return
    }
    const col = currentCollection
    const items = col.items || []
    probeArea.style.display = 'flex'
    const selectedCount = items.filter((_, i) => selectedEpSet.has(i)).length
    const allSelected = items.length > 0 && selectedCount === items.length

    const playBtn = el(
      'button',
      {
        className: 'db-btn vdl-btn-sm',
        type: 'button',
        disabled: items.length === 0,
        onclick: () => {
          const firstIdx = items.findIndex((_, i) => selectedEpSet.has(i))
          onPlayCollection?.(col, firstIdx >= 0 ? firstIdx : 0)
        },
      },
      icon('play', 14),
      '在线连播',
    )

    const batchBtn = el(
      'button',
      {
        className: 'db-btn db-btn-primary vdl-btn-sm',
        type: 'button',
        disabled: selectedCount === 0,
        onclick: async () => {
          const picked = items.filter((_, i) => selectedEpSet.has(i))
          if (!picked.length) return
          batchBtn.disabled = true
          msgEl.textContent = `正在将 ${picked.length} 集加入下载队列…`
          try {
            const res = await api('tasks/batch', {
              method: 'POST',
              body: JSON.stringify({
                items: picked,
                quality: qualitySel.value,
                container: containerSel.value,
                audio_only: qualitySel.value === 'audio',
                embed_subs: embedSubCheck.checked,
                subdir: subdirInput.value.trim() || col.title || '',
                cookie_key: cookieSel.value,
              }),
            })
            msgEl.textContent = `已将 ${res.count || picked.length} 集加入下载队列${res.subdir ? `（子目录：${res.subdir}）` : ''}`
            input.value = ''
            currentCollection = null
            selectedEpSet.clear()
            updateModeUI()
            renderCollectionPanel()
            onEnqueued?.()
          } catch (err) {
            msgEl.textContent = `批量提交失败：${err.message}`
          } finally {
            batchBtn.disabled = false
          }
        },
      },
      icon('download', 14),
      `批量加入下载 (${selectedCount})`,
    )

    const toggleAllBtn = el('button', {
      className: 'db-btn vdl-btn-sm',
      type: 'button',
      textContent: allSelected ? '全不选' : '全选',
      onclick: () => {
        if (allSelected) selectedEpSet.clear()
        else items.forEach((_, i) => selectedEpSet.add(i))
        renderCollectionPanel()
      },
    })

    const listEl = el(
      'div',
      { className: 'vdl-collection-list' },
      ...items.map((ep, idx) => {
        const cb = el('input', {
          type: 'checkbox',
          checked: selectedEpSet.has(idx),
          onclick: (e) => e.stopPropagation(),
          onchange: () => {
            if (cb.checked) selectedEpSet.add(idx)
            else selectedEpSet.delete(idx)
            renderCollectionPanel()
          },
        })
        return el(
          'div',
          {
            className: 'vdl-ep-row',
            onclick: () => onPlayCollection?.(col, idx),
          },
          cb,
          el('span', { className: 'vdl-ep-idx', textContent: String(idx + 1).padStart(2, '0') }),
          el('span', { className: 'vdl-ep-title', textContent: ep.title, title: ep.title }),
          ep.duration ? el('span', { className: 'vdl-ep-dur', textContent: fmtDur(ep.duration) }) : null,
        )
      }),
    )

    const collectBtn = el(
      'button',
      {
        className: 'db-btn vdl-btn-sm',
        type: 'button',
        disabled: selectedCount === 0,
        onclick: () => {
          const picked = items.filter((_, i) => selectedEpSet.has(i))
          if (!picked.length) return
          onCollectItems?.(picked, { suggestedName: col.title || '', kind: 'video' })
        },
      },
      icon('listPlus', 14),
      `收藏所选 (${selectedCount})`,
    )

    probeArea.replaceChildren(
      el(
        'div',
        { className: 'vdl-collection-head' },
        el(
          'div',
          { className: 'vdl-collection-meta' },
          el('span', { className: 'db-chip', textContent: col.kind === 'multipart' ? '多P选集' : col.kind === 'season' ? '合集' : '播放列表' }),
          el('span', { className: 'vdl-probe-title', textContent: col.title || '视频合集' }),
          el('span', { className: 'vdl-meta-line', textContent: [col.source_name, col.author, `共 ${items.length} 集`].filter(Boolean).join(' · ') }),
        ),
        el(
          'div',
          { className: 'vdl-actions' },
          toggleAllBtn,
          collectBtn,
          playBtn,
          batchBtn,
          el('button', {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            textContent: '收起',
            onclick: () => {
              currentCollection = null
              selectedEpSet.clear()
              renderCollectionPanel()
            },
          }),
        ),
      ),
      listEl,
    )
  }

  const renderProbePanel = () => {
    if (!currentProbe) {
      probeArea.style.display = 'none'
      probeArea.replaceChildren()
      return
    }
    const p = currentProbe
    probeArea.style.display = 'flex'
    const fmtSel = el(
      'select',
      { className: 'vdl-select' },
      el('option', { value: '', textContent: '使用上方清晰度预设（自动选最佳音视频合并）' }),
      ...(p.video_formats || []).map((f) => {
        const label = [
          f.height ? `${f.height}p` : f.resolution || f.format_id,
          f.fps ? `${Math.round(f.fps)}fps` : '',
          f.ext.toUpperCase(),
          f.vcodec || '',
          f.has_audio ? '含音频' : '纯视频+自动合流',
          fmtBytes(f.filesize),
        ].filter(Boolean).join(' · ')
        return el('option', { value: f.format_id, textContent: `${label} [${f.format_id}]` })
      }),
      ...(p.audio_formats || []).map((f) => {
        const label = [
          '仅音频',
          f.ext.toUpperCase(),
          f.acodec || '',
          f.abr ? `${Math.round(f.abr)}kbps` : '',
          fmtBytes(f.filesize),
        ].filter(Boolean).join(' · ')
        return el('option', { value: `audio:${f.format_id}`, textContent: `${label} [${f.format_id}]` })
      }),
    )
    const subSel = el(
      'select',
      { className: 'vdl-select' },
      el('option', { value: '', textContent: '不单独指定字幕（按默认设置）' }),
      ...(p.subtitles || []).map((s) =>
        el('option', { value: s.lang, textContent: `${s.lang}${s.name ? ` (${s.name})` : ''}${s.auto ? ' [自动]' : ''}` }),
      ),
    )

    const startBtn = el('button', {
      className: 'db-btn db-btn-primary vdl-btn-sm',
      type: 'button',
      textContent: '按所选参数加入下载',
      onclick: async () => {
        startBtn.disabled = true
        try {
          let formatId = fmtSel.value
          let audioOnly = qualitySel.value === 'audio'
          if (formatId.startsWith('audio:')) {
            formatId = formatId.slice(6)
            audioOnly = true
          }
          await api('tasks', {
            method: 'POST',
            body: JSON.stringify({
              url: p.url || input.value.trim(),
              title: p.title,
              uploader: p.uploader,
              duration: p.duration,
              thumbnail: p.thumbnail,
              extractor: p.extractor,
              format_id: formatId,
              quality: qualitySel.value,
              container: containerSel.value,
              audio_only: audioOnly,
              sub_langs: subSel.value,
              embed_subs: embedSubCheck.checked || !!subSel.value,
              subdir: subdirInput.value.trim(),
              cookie_key: cookieSel.value,
            }),
          })
          input.value = ''
          currentProbe = null
          msgEl.textContent = ''
          updateModeUI()
          renderProbePanel()
          onEnqueued?.()
        } catch (err) {
          msgEl.textContent = `提交失败：${err.message}`
        } finally {
          startBtn.disabled = false
        }
      },
    })

    probeArea.replaceChildren(
      el(
        'div',
        { className: 'vdl-probe-head' },
        p.thumbnail ? el('img', { className: 'vdl-thumb', src: p.thumbnail, alt: '', referrerPolicy: 'no-referrer' }) : null,
        el(
          'div',
          { className: 'vdl-probe-meta' },
          el('div', { className: 'vdl-probe-title', textContent: p.title || p.url }),
          el('div', {
            className: 'vdl-meta-line',
            textContent: [p.extractor, p.uploader, fmtDur(p.duration), p.cookie_matched ? `已匹配 Cookie: ${p.cookie_matched}` : ''].filter(Boolean).join(' · '),
          }),
          p.description && el('div', { className: 'vdl-meta-line', textContent: p.description }),
        ),
      ),
      el(
        'div',
        { className: 'vdl-probe-grid' },
        el('div', { className: 'vdl-field' }, el('label', { textContent: '指定流 / 画质' }), fmtSel),
        el('div', { className: 'vdl-field' }, el('label', { textContent: `字幕轨道（共 ${(p.subtitles || []).length} 条）` }), subSel),
      ),
      el(
        'div',
        { className: 'vdl-actions' },
        startBtn,
        el('button', {
          className: 'db-btn vdl-btn-sm',
          type: 'button',
          textContent: '收起',
          onclick: () => { currentProbe = null; renderProbePanel() },
        }),
      ),
    )
  }

  const runProbe = async (targetUrl) => {
    const u = (targetUrl || input.value).trim()
    if (!u) return input.focus()
    input.value = u
    updateModeUI()
    probeBtn.disabled = true
    currentCollection = null
    msgEl.textContent = '正在调用 yt-dlp 解析视频信息与可用画质…'
    try {
      currentProbe = await api('probe', {
        method: 'POST',
        body: JSON.stringify({ url: u, cookie_key: cookieSel.value }),
      })
      msgEl.textContent = ''
      renderProbePanel()
    } catch (err) {
      msgEl.textContent = err.message
    } finally {
      probeBtn.disabled = false
    }
  }

  const runProbeCollection = async (targetUrl) => {
    const u = (targetUrl || input.value).trim()
    if (!u) return input.focus()
    input.value = u
    updateModeUI()
    colBtn.disabled = true
    currentProbe = null
    msgEl.textContent = '正在展开合集 / 多P / 播放列表目录…'
    try {
      const res = await api('media/collection', {
        method: 'POST',
        body: JSON.stringify({ url: u, explicit: true }),
      })
      if (!res?.items?.length || res.items.length <= 1) {
        msgEl.textContent = '未检测到多集内容（该链接为单个视频），可直接点击「解析画质」或「立即下载」。'
        currentCollection = null
        renderCollectionPanel()
        return
      }
      currentCollection = res
      selectedEpSet = new Set(res.items.map((_, i) => i))
      if (!subdirInput.value.trim() && res.title) {
        subdirInput.value = res.title.slice(0, 48)
      }
      msgEl.textContent = ''
      renderCollectionPanel()
    } catch (err) {
      msgEl.textContent = `解析合集失败：${err.message}`
    } finally {
      colBtn.disabled = false
    }
  }

  probeBtn.onclick = () => void runProbe()
  colBtn.onclick = () => void runProbeCollection()
  searchVideoBtn.onclick = () => {
    const q = input.value.trim()
    if (!q) return input.focus()
    onSearch?.(q, 'video')
  }
  searchMusicBtn.onclick = () => {
    const q = input.value.trim()
    if (!q) return input.focus()
    onSearch?.(q, 'music')
  }
  playArtistBtn.onclick = () => {
    const q = input.value.trim()
    if (!q) return input.focus()
    onPlayArtist?.(q)
  }

  const form = el(
    'form',
    { className: 'vdl-composer-form' },
    el(
      'div',
      { className: 'vdl-url-row' },
      el('div', { className: 'vdl-smart-input-wrap' }, leadIcon, input),
      colBtn,
      probeBtn,
      primaryBtn,
    ),
    quickSearchRow,
    dlOptsRow,
    msgEl,
    probeArea,
  )

  form.onsubmit = async (e) => {
    e.preventDefault()
    const val = input.value.trim()
    if (!val) return input.focus()
    if (!isHttpUrl(val)) {
      onSearch?.(val, 'all')
      return
    }
    primaryBtn.disabled = true
    msgEl.textContent = ''
    try {
      await api('tasks', {
        method: 'POST',
        body: JSON.stringify({
          url: val,
          quality: qualitySel.value,
          container: containerSel.value,
          audio_only: qualitySel.value === 'audio',
          embed_subs: embedSubCheck.checked,
          subdir: subdirInput.value.trim(),
          cookie_key: cookieSel.value,
        }),
      })
      input.value = ''
      currentProbe = null
      currentCollection = null
      updateModeUI()
      renderProbePanel()
      onEnqueued?.()
    } catch (err) {
      msgEl.textContent = err.message
    } finally {
      primaryBtn.disabled = false
    }
  }

  wrap.append(form)
  refreshSelectors()
  updateModeUI()

  return {
    node: wrap,
    refreshSelectors,
    probeUrl: (u) => void runProbe(u),
    probeCollection: (u) => void runProbeCollection(u),
    setQuery: (q) => { input.value = q || ''; updateModeUI() },
  }
}
