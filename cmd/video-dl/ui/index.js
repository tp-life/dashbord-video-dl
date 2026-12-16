// Dashbord Video Downloader — Native ESM UI for Dashbord Dynamic External Connector.
// Zero build step; communicates strictly via ctx.connector.fetch (proxied same-origin by Dashbord).

/** @param {any} ctx */
export function activate(ctx) {
  let tasks = []
  let settings = null
  let cookies = []
  let tools = null
  let view = 'queue' // 'queue' | 'library' | 'settings'
  let searchQuery = ''
  let previewTaskId = null
  let expandedLogs = new Set()
  let lastError = ''

  // Track host task tray IDs and prior task statuses for leader notifications.
  const hostTasks = new Map()
  const knownStatus = new Map()

  const listListeners = new Set()
  const settingsListeners = new Set()
  const dockListeners = new Set()
  const widgetListeners = new Set()
  const progressListeners = new Set()

  const proxyUrl = (path) => `/api/x/${encodeURIComponent(ctx.pluginId)}/${String(path).replace(/^\/+/, '')}`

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

  const el = (tag, props = {}, ...children) => {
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

  const fmtBytes = (n) => {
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

  const fmtDur = (sec) => {
    if (!sec || sec <= 0) return ''
    const h = Math.floor(sec / 3600)
    const m = Math.floor((sec % 3600) / 60)
    const s = Math.floor(sec % 60)
    const pad = (x) => String(x).padStart(2, '0')
    return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`
  }

  const isActive = (t) => t.status === 'queued' || t.status === 'downloading' || t.status === 'merging'

  const statusLabel = (t) => {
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

  const updateDockBadge = () => {
    const activeCount = tasks.filter(isActive).length
    if (activeCount > 0) {
      ctx.setRightDockBadge({ text: String(activeCount), pulse: true, tone: 'info' })
    } else {
      ctx.setRightDockBadge(null)
    }
  }

  const setNav = () => {
    const queueCount = tasks.filter((t) => t.status !== 'completed').length
    const libCount = tasks.filter((t) => t.status === 'completed').length
    ctx.setPageNav(
      [
        { id: 'queue', label: '下载队列', icon: 'list', badge: queueCount || undefined },
        { id: 'library', label: '媒体库', icon: 'book-open', badge: libCount || undefined },
        { id: 'settings', label: '设置与工具', icon: 'settings' },
      ],
      view,
      (id) => {
        view = id
        setNav()
        listListeners.forEach((fn) => fn())
        if (id === 'settings') settingsListeners.forEach((fn) => fn())
      },
    )
  }

  const syncHostNotifications = (nextTasks, initial = false) => {
    const leader = typeof ctx.isLeaderTab === 'function' ? ctx.isLeaderTab() : true
    for (const t of nextTasks) {
      const prev = knownStatus.get(t.id)
      knownStatus.set(t.id, t.status)
      if (initial || !leader || prev === t.status) continue

      if (t.status === 'downloading' && !hostTasks.has(t.id)) {
        ctx.tasks?.start({ title: `下载：${t.title}`, stage: '下载中', tab: 'queue' })
          .then((hid) => { if (hid) hostTasks.set(t.id, hid) })
          .catch(() => {})
      } else if (t.status === 'completed' && prev && prev !== 'completed') {
        const hid = hostTasks.get(t.id)
        if (hid) {
          ctx.tasks?.update(hid, { status: 'success', stage: '已完成', message: t.file_name || '' }).catch(() => {})
          hostTasks.delete(t.id)
        }
        ctx.notify?.({ severity: 'ok', title: '视频下载完成', detail: t.title, tab: 'library' }).catch(() => {})
        ctx.activity?.log({ summary: `下载视频「${t.title}」`, detail: fmtBytes(t.file_size), severity: 'ok', tab: 'library' }).catch(() => {})
      } else if (t.status === 'failed' && prev && prev !== 'failed') {
        const hid = hostTasks.get(t.id)
        if (hid) {
          ctx.tasks?.update(hid, { status: 'error', stage: '失败', message: t.error || '' }).catch(() => {})
          hostTasks.delete(t.id)
        }
        ctx.notify?.({ severity: 'error', title: '视频下载失败', detail: `${t.title}：${t.error || '未知错误'}`, tab: 'queue' }).catch(() => {})
      } else if (t.status === 'cancelled') {
        const hid = hostTasks.get(t.id)
        if (hid) {
          ctx.tasks?.update(hid, { status: 'cancelled', stage: '已取消' }).catch(() => {})
          hostTasks.delete(t.id)
        }
      }
    }
  }

  const notifyAll = () => {
    updateDockBadge()
    setNav()
    listListeners.forEach((fn) => fn())
    dockListeners.forEach((fn) => fn())
    widgetListeners.forEach((fn) => fn())
  }

  const loadTasks = async (initial = false) => {
    try {
      const res = await api('tasks')
      tasks = res.tasks || []
      lastError = ''
      syncHostNotifications(tasks, initial)
    } catch (e) {
      lastError = e.message
    }
    notifyAll()
  }

  const loadMeta = async () => {
    try {
      const [cfg, ck, tl] = await Promise.all([
        api('settings'),
        api('cookies'),
        api('tools'),
      ])
      settings = cfg
      cookies = ck.cookies || []
      tools = tl
      settingsListeners.forEach((fn) => fn())
      listListeners.forEach((fn) => fn())
    } catch (e) {
      lastError = e.message
    }
  }

  const upsertProgress = (patch) => {
    const idx = tasks.findIndex((t) => t.id === patch.id)
    if (idx < 0) return void loadTasks(false)
    tasks[idx] = { ...tasks[idx], ...patch }
    progressListeners.forEach((fn) => fn(tasks[idx]))
  }

  // Live SSE listener (with lightweight fallback poll if SSE is silent during active downloads)
  const ctl = new AbortController()
  let lastSSEAt = 0
  const listen = async () => {
    let delay = 1000
    while (!ctl.signal.aborted) {
      try {
        const res = await ctx.connector.fetch('events', {
          signal: ctl.signal,
          headers: { Accept: 'text/event-stream' },
        })
        if (!res.ok || !res.body) throw new Error(`HTTP ${res.status}`)
        delay = 1000
        lastSSEAt = Date.now()
        const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
        let buf = ''
        for (;;) {
          const { value, done } = await reader.read()
          if (done) break
          lastSSEAt = Date.now()
          buf += value.replace(/\r\n/g, '\n')
          let idx
          while ((idx = buf.indexOf('\n\n')) >= 0) {
            const block = buf.slice(0, idx)
            buf = buf.slice(idx + 2)
            let evType = ''
            let dataStr = ''
            for (const line of block.split('\n')) {
              if (line.startsWith('event:')) evType = line.slice(6).trim()
              else if (line.startsWith('data:')) dataStr += line.slice(5).trim()
            }
            if (!evType) continue
            if (evType === 'progress') {
              try { upsertProgress(JSON.parse(dataStr)) } catch {}
            } else if (evType === 'tasks') {
              void loadTasks(false)
            } else if (evType === 'settings' || evType === 'cookies' || evType === 'tools') {
              void loadMeta()
            }
          }
        }
      } catch {
        if (ctl.signal.aborted) return
      }
      await new Promise((r) => setTimeout(r, delay))
      delay = Math.min(delay * 2, 20000)
    }
  }

  const pollTimer = setInterval(async () => {
    if (ctl.signal.aborted) return
    if (!tasks.some(isActive)) return
    if (Date.now() - lastSSEAt < 3000) return
    try {
      const res = await api('tasks')
      const next = res.tasks || []
      const statusChanged =
        next.length !== tasks.length ||
        next.some((t, i) => !tasks[i] || tasks[i].id !== t.id || tasks[i].status !== t.status)
      if (statusChanged) {
        tasks = next
        syncHostNotifications(tasks, false)
        notifyAll()
      } else {
        tasks = next
        for (const t of tasks) {
          if (isActive(t)) progressListeners.forEach((fn) => fn(t))
        }
      }
    } catch {}
  }, 2000)

  // Task operations
  const enqueue = async (payload) => {
    const created = await api('tasks', { method: 'POST', body: JSON.stringify(payload) })
    await loadTasks(false)
    return created
  }
  const cancelTask = (id) => api(`tasks/${id}/cancel`, { method: 'POST' }).catch((e) => alert(e.message))
  const retryTask = (id) => api(`tasks/${id}/retry`, { method: 'POST' }).catch((e) => alert(e.message))
  const openTaskDir = (id) => api(`tasks/${id}/open-dir`, { method: 'POST' }).catch((e) => alert(e.message))
  const openDownloadDir = () => api('open-dir', { method: 'POST' }).catch((e) => alert(e.message))
  const deleteTask = (id, delFile = false) =>
    api(`tasks/${id}${delFile ? '?delete_file=1' : ''}`, { method: 'DELETE' })
      .then(() => {
        if (previewTaskId === id) previewTaskId = null
      })
      .catch((e) => alert(e.message))

  const patchProgressInContainer = (root, task) => {
    const card = root.querySelector(`[data-task-id="${task.id}"]`)
    if (!card) return
    const chip = card.querySelector('[data-role="status-chip"]')
    if (chip) chip.textContent = statusLabel(task)
    const fill = card.querySelector('[data-role="bar-fill"]')
    if (fill) {
      fill.style.width = `${Math.min(100, Math.max(0, task.progress || 0))}%`
      fill.className = `vdl-bar-fill ${task.status === 'merging' ? 'merging' : ''}`
    }
    const left = card.querySelector('[data-role="prog-left"]')
    if (left) {
      const bytes = task.total_bytes
        ? `${fmtBytes(task.downloaded_bytes)} / ${fmtBytes(task.total_bytes)}`
        : fmtBytes(task.downloaded_bytes)
      left.textContent = `${statusLabel(task)} · ${(task.progress || 0).toFixed(1)}%${bytes ? ` (${bytes})` : ''}`
    }
    const right = card.querySelector('[data-role="prog-right"]')
    if (right) {
      right.textContent = [task.speed, task.eta ? `剩余 ${task.eta}` : ''].filter(Boolean).join(' · ')
    }
  }

  // ================================================================ Main Page
  ctx.registerPage(({ container, data }) => {
    if (data?.tab && ['queue', 'library', 'settings'].includes(data.tab)) {
      view = data.tab
    }
    setNav()

    const page = el('div', { className: 'vdl-page' })
    container.append(page)

    const headBadges = el('div', { className: 'vdl-badges' })
    const head = el(
      'div',
      { className: 'vdl-head' },
      el('div', { className: 'vdl-head-left' }, el('h2', { className: 'db-title vdl-h', textContent: '视频下载器' })),
      headBadges,
    )

    // --- URL Composer ---
    const urlInput = el('input', {
      className: 'db-input vdl-url-input',
      type: 'url',
      placeholder: '粘贴 YouTube、B站、X/Twitter、抖音等视频链接…',
    })
    const probeBtn = el('button', { className: 'db-btn', type: 'button', textContent: '解析画质' })
    const dlBtn = el('button', { className: 'db-btn db-btn-primary', type: 'submit', textContent: '立即下载' })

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
    const subdirInput = el('input', { className: 'db-input vdl-subdir', placeholder: '可选子目录（如 教程）' })
    const embedSubCheck = el('input', { type: 'checkbox' })
    const composerMsg = el('div', { className: 'db-muted', style: { fontSize: '12.5px' } })
    const probeArea = el('div', { className: 'vdl-probe', style: { display: 'none' } })

    let currentProbe = null

    const refreshComposerSelectors = () => {
      const prevCookie = cookieSel.value
      cookieSel.replaceChildren(
        el('option', { value: '', textContent: 'Cookie: 按域名自动匹配' }),
        el('option', { value: 'none', textContent: '不使用 Cookie' }),
        ...cookies.map((c) => el('option', { value: c.key, textContent: `Cookie: ${c.key} (${c.entries}条)` })),
      )
      if (prevCookie) cookieSel.value = prevCookie
      if (settings) {
        if (!currentProbe) {
          qualitySel.value = settings.default_quality || '1080p'
          containerSel.value = settings.default_container || 'mp4'
          embedSubCheck.checked = !!settings.embed_subs
        }
      }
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

      const startProbeBtn = el('button', {
        className: 'db-btn db-btn-primary',
        type: 'button',
        textContent: '按所选参数加入下载',
        onclick: async () => {
          startProbeBtn.disabled = true
          try {
            let formatId = fmtSel.value
            let audioOnly = qualitySel.value === 'audio'
            if (formatId.startsWith('audio:')) {
              formatId = formatId.slice(6)
              audioOnly = true
            }
            const subLang = subSel.value
            await enqueue({
              url: p.url || urlInput.value.trim(),
              title: p.title,
              uploader: p.uploader,
              duration: p.duration,
              thumbnail: p.thumbnail,
              extractor: p.extractor,
              format_id: formatId,
              quality: qualitySel.value,
              container: containerSel.value,
              audio_only: audioOnly,
              sub_langs: subLang,
              embed_subs: embedSubCheck.checked || !!subLang,
              subdir: subdirInput.value.trim(),
              cookie_key: cookieSel.value,
            })
            urlInput.value = ''
            currentProbe = null
            composerMsg.textContent = ''
            renderProbePanel()
            view = 'queue'
            notifyAll()
          } catch (err) {
            composerMsg.textContent = `提交失败：${err.message}`
          } finally {
            startProbeBtn.disabled = false
          }
        },
      })

      const closeProbeBtn = el('button', {
        className: 'db-btn',
        type: 'button',
        textContent: '收起',
        onclick: () => {
          currentProbe = null
          renderProbePanel()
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
            el(
              'div',
              { className: 'vdl-meta-line' },
              p.extractor && el('span', { className: 'db-chip', textContent: p.extractor }),
              p.uploader && el('span', { textContent: p.uploader }),
              p.duration && el('span', { textContent: fmtDur(p.duration) }),
              p.cookie_matched && el('span', { className: 'vdl-pill vdl-pill-ok', textContent: `已匹配 Cookie: ${p.cookie_matched}` }),
            ),
            p.description && el('div', { className: 'db-muted', style: { fontSize: '12px' }, textContent: p.description }),
          ),
        ),
        el(
          'div',
          { className: 'vdl-probe-grid' },
          el('div', { className: 'vdl-field' }, el('label', { textContent: '指定流 / 画质' }), fmtSel),
          el('div', { className: 'vdl-field' }, el('label', { textContent: `字幕轨道（共 ${(p.subtitles || []).length} 条）` }), subSel),
        ),
        el('div', { className: 'vdl-actions' }, startProbeBtn, closeProbeBtn),
      )
    }

    probeBtn.onclick = async () => {
      const u = urlInput.value.trim()
      if (!u) return urlInput.focus()
      probeBtn.disabled = true
      composerMsg.textContent = '正在调用 yt-dlp 解析视频信息与可用画质…'
      try {
        currentProbe = await api('probe', {
          method: 'POST',
          body: JSON.stringify({ url: u, cookie_key: cookieSel.value }),
        })
        composerMsg.textContent = ''
        renderProbePanel()
      } catch (err) {
        composerMsg.textContent = err.message
      } finally {
        probeBtn.disabled = false
      }
    }

    const composerForm = el(
      'form',
      { className: 'db-card vdl-composer' },
      el('div', { className: 'vdl-url-row' }, urlInput, probeBtn, dlBtn),
      el(
        'div',
        { className: 'vdl-quick-opts' },
        qualitySel,
        containerSel,
        cookieSel,
        subdirInput,
        el('label', { className: 'vdl-check' }, embedSubCheck, '内封字幕'),
      ),
      composerMsg,
      probeArea,
    )

    composerForm.onsubmit = async (e) => {
      e.preventDefault()
      const u = urlInput.value.trim()
      if (!u) return urlInput.focus()
      dlBtn.disabled = true
      composerMsg.textContent = ''
      try {
        await enqueue({
          url: u,
          quality: qualitySel.value,
          container: containerSel.value,
          audio_only: qualitySel.value === 'audio',
          embed_subs: embedSubCheck.checked,
          subdir: subdirInput.value.trim(),
          cookie_key: cookieSel.value,
        })
        urlInput.value = ''
        currentProbe = null
        renderProbePanel()
        view = 'queue'
        notifyAll()
      } catch (err) {
        composerMsg.textContent = err.message
      } finally {
        dlBtn.disabled = false
      }
    }

    // --- Dynamic Body Sections ---
    const playerSlot = el('div')
    const queueView = el('div', { className: 'vdl-list' })
    const libraryView = el('div', { className: 'vdl-list' })
    const librarySearch = el('input', {
      className: 'db-input vdl-search',
      type: 'search',
      placeholder: '搜索标题、UP主、文件名…',
      value: searchQuery,
    })
    const libraryCount = el('span', { className: 'db-muted', style: { fontSize: '12.5px' } })
    const libraryOpenDirBtn = el('button', {
      className: 'db-btn vdl-btn-sm',
      type: 'button',
      textContent: '打开下载目录',
      onclick: () => openDownloadDir(),
    })
    const libraryClearBtn = el('button', {
      className: 'db-btn vdl-btn-sm',
      type: 'button',
      textContent: '清空记录（保留文件）',
      onclick: () => confirm('仅清空已完成列表记录，本地文件不会被删除，确认吗？') && api('tasks/clear', { method: 'POST', body: JSON.stringify({ scope: 'completed' }) }),
    })
    const libraryList = el('div', { className: 'vdl-list' })
    libraryView.append(
      el('div', { className: 'vdl-toolbar' }, librarySearch, el('div', { className: 'vdl-actions' }, libraryCount, libraryOpenDirBtn, libraryClearBtn)),
      libraryList,
    )
    const settingsView = el('div', { className: 'vdl-list' })

    page.append(head, composerForm, playerSlot, queueView, libraryView, settingsView)

    const drawBadges = () => {
      if (!tools) return
      headBadges.replaceChildren(
        el('span', {
          className: `vdl-pill ${tools.ytdlp?.installed ? 'vdl-pill-ok' : 'vdl-pill-err'}`,
          textContent: tools.ytdlp?.installed ? `yt-dlp ${tools.ytdlp.version || '就绪'}` : '未检测到 yt-dlp',
        }),
        el('span', {
          className: `vdl-pill ${tools.ffmpeg?.installed ? 'vdl-pill-ok' : 'vdl-pill-warn'}`,
          textContent: tools.ffmpeg?.installed ? `ffmpeg ${tools.ffmpeg.version || '就绪'}` : '未检测到 ffmpeg（高画质合流受限）',
        }),
      )
    }

    const drawPlayer = () => {
      const target = previewTaskId && tasks.find((t) => t.id === previewTaskId && t.status === 'completed' && t.file_exists)
      if (!target) {
        if (playerSlot.childNodes.length) playerSlot.replaceChildren()
        return
      }
      // Do not recreate player if same task is already mounted
      if (playerSlot.dataset.previewId === target.id) return
      playerSlot.dataset.previewId = target.id

      const streamURL = proxyUrl(`tasks/${target.id}/stream`)
      const mediaEl =
        target.media_kind === 'audio'
          ? el('audio', { className: 'vdl-audio', controls: true, autoplay: true, src: streamURL })
          : el('video', { className: 'vdl-video', controls: true, autoplay: true, playsInline: true, src: streamURL })

      playerSlot.replaceChildren(
        el(
          'div',
          { className: 'db-card vdl-player-card' },
          el(
            'div',
            { className: 'vdl-player-head' },
            el('strong', { textContent: `正在预览：${target.title}` }),
            el(
              'div',
              { className: 'vdl-actions' },
              el('button', {
                className: 'db-btn vdl-btn-sm',
                type: 'button',
                textContent: '打开目录',
                onclick: () => openTaskDir(target.id),
              }),
              el('button', {
                className: 'db-btn vdl-btn-sm',
                type: 'button',
                textContent: '关闭预览',
                onclick: () => {
                  previewTaskId = null
                  delete playerSlot.dataset.previewId
                  playerSlot.replaceChildren()
                },
              }),
            ),
          ),
          mediaEl,
        ),
      )
    }

    const renderTaskCard = (t) => {
      const actions = []
      if (isActive(t)) {
        actions.push(
          el('button', { className: 'db-btn vdl-btn-sm', type: 'button', textContent: '取消', onclick: () => cancelTask(t.id) }),
        )
      }
      if (t.status === 'failed' || t.status === 'cancelled') {
        actions.push(
          el('button', { className: 'db-btn db-btn-primary vdl-btn-sm', type: 'button', textContent: '重试', onclick: () => retryTask(t.id) }),
        )
      }
      if (t.status === 'completed') {
        if (t.file_exists && (t.media_kind === 'video' || t.media_kind === 'audio')) {
          actions.push(
            el('button', {
              className: 'db-btn db-btn-primary vdl-btn-sm',
              type: 'button',
              textContent: previewTaskId === t.id ? '预览中' : '在线预览',
              onclick: () => {
                previewTaskId = t.id
                delete playerSlot.dataset.previewId
                drawPlayer()
                page.scrollIntoView({ behavior: 'smooth', block: 'start' })
              },
            }),
          )
        }
        actions.push(
          el('button', {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            textContent: '打开目录',
            onclick: () => openTaskDir(t.id),
          }),
        )
      }
      if (t.log_tail?.length) {
        const open = expandedLogs.has(t.id)
        actions.push(
          el('button', {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            textContent: open ? '隐藏日志' : '日志',
            onclick: () => {
              if (expandedLogs.has(t.id)) expandedLogs.delete(t.id)
              else expandedLogs.add(t.id)
              drawLists()
            },
          }),
        )
      }
      if (t.status === 'completed' && t.file_exists) {
        actions.push(
          el('button', {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            title: '删除记录和本地文件',
            textContent: '删文件',
            onclick: () => confirm(`确定删除记录并移除本地文件「${t.file_name || t.title}」？`) && deleteTask(t.id, true),
          }),
        )
      }
      actions.push(
        el('button', {
          className: 'db-btn vdl-btn-sm',
          type: 'button',
          title: '仅删除记录',
          textContent: '✕',
          onclick: () => deleteTask(t.id, false),
        }),
      )

      const bytes = t.total_bytes
        ? `${fmtBytes(t.downloaded_bytes)} / ${fmtBytes(t.total_bytes)}`
        : fmtBytes(t.downloaded_bytes)

      const progBlock = isActive(t)
        ? el(
            'div',
            { className: 'vdl-progress-wrap' },
            el('div', { className: 'vdl-bar' }, el('div', {
              className: `vdl-bar-fill ${t.status === 'merging' ? 'merging' : ''}`,
              dataset: { role: 'bar-fill' },
              style: { width: `${Math.min(100, Math.max(0, t.progress || 0))}%` },
            })),
            el(
              'div',
              { className: 'vdl-progress-meta' },
              el('span', { dataset: { role: 'prog-left' }, textContent: `${statusLabel(t)} · ${(t.progress || 0).toFixed(1)}%${bytes ? ` (${bytes})` : ''}` }),
              el('span', { dataset: { role: 'prog-right' }, textContent: [t.speed, t.eta ? `剩余 ${t.eta}` : ''].filter(Boolean).join(' · ') }),
            ),
          )
        : null

      return el(
        'div',
        { className: 'db-card vdl-task', dataset: { taskId: t.id } },
        el(
          'div',
          { className: 'vdl-task-top' },
          t.thumbnail ? el('img', { className: 'vdl-thumb-sm', src: t.thumbnail, alt: '', referrerPolicy: 'no-referrer' }) : null,
          el(
            'div',
            { className: 'vdl-task-body' },
            el('div', { className: 'vdl-task-title', textContent: t.title || t.url }),
            el(
              'div',
              { className: 'vdl-meta-line' },
              el('span', { className: 'db-chip', dataset: { role: 'status-chip' }, textContent: statusLabel(t) }),
              t.extractor && el('span', { textContent: t.extractor }),
              t.uploader && el('span', { textContent: t.uploader }),
              t.duration && el('span', { textContent: fmtDur(t.duration) }),
              t.audio_only ? el('span', { textContent: `音频 · ${(t.audio_format || 'm4a').toUpperCase()}` }) : (t.quality && el('span', { textContent: t.quality })),
              t.file_size > 0 && el('span', { textContent: fmtBytes(t.file_size) }),
              t.rel_path && el('span', { className: 'db-mono', textContent: t.rel_path }),
              t.status === 'completed' && !t.file_exists && el('span', { className: 'vdl-pill-warn', textContent: '本地文件已移走' }),
            ),
          ),
          el('div', { className: 'vdl-actions' }, ...actions),
        ),
        progBlock,
        t.error ? el('div', { className: 'vdl-err-box', textContent: t.error }) : null,
        expandedLogs.has(t.id) && t.log_tail?.length ? el('pre', { className: 'vdl-log', textContent: t.log_tail.join('\n') }) : null,
      )
    }

    const drawLists = () => {
      drawBadges()
      refreshComposerSelectors()
      drawPlayer()

      composerForm.style.display = view === 'settings' ? 'none' : 'flex'
      queueView.style.display = view === 'queue' ? 'flex' : 'none'
      libraryView.style.display = view === 'library' ? 'flex' : 'none'
      settingsView.style.display = view === 'settings' ? 'flex' : 'none'

      if (view === 'queue') {
        const list = tasks.filter((t) => t.status !== 'completed')
        const hasFailed = list.some((t) => t.status === 'failed' || t.status === 'cancelled')
        const bar = el(
          'div',
          { className: 'vdl-toolbar' },
          el('span', { className: 'db-muted', textContent: lastError ? `连接异常：${lastError}` : `队列中 ${list.filter(isActive).length} 项，失败/已取消 ${list.filter((t) => !isActive(t)).length} 项` }),
          hasFailed
            ? el('button', {
                className: 'db-btn vdl-btn-sm',
                type: 'button',
                textContent: '清理失败/已取消记录',
                onclick: () => api('tasks/clear', { method: 'POST', body: JSON.stringify({ scope: 'failed' }) }).catch((e) => alert(e.message)),
              })
            : null,
        )
        queueView.replaceChildren(
          bar,
          ...(list.length ? list.map(renderTaskCard) : [el('div', { className: 'db-card vdl-empty', textContent: '队列为空，在上方粘贴链接即可开始下载' })]),
        )
      }

      if (view === 'library') {
        const done = tasks.filter((t) => t.status === 'completed')
        const q = searchQuery.trim().toLowerCase()
        const shown = q
          ? done.filter((t) => `${t.title} ${t.uploader || ''} ${t.file_name || ''} ${t.extractor || ''}`.toLowerCase().includes(q))
          : done

        libraryCount.textContent = `共 ${shown.length} 个文件`
        libraryClearBtn.style.display = done.length > 0 ? 'inline-flex' : 'none'
        libraryList.replaceChildren(
          ...(shown.length ? shown.map(renderTaskCard) : [el('div', { className: 'db-card vdl-empty', textContent: done.length ? '没有匹配的媒体记录' : '还没有已完成的下载' })]),
        )
      }
    }

    librarySearch.oninput = () => {
      searchQuery = librarySearch.value
      drawLists()
    }

    const drawSettings = () => {
      if (view !== 'settings' || !settings) return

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
      const fTmpl = el('input', { className: 'db-input db-mono', value: settings.filename_template || '' })
      const fProxy = el('input', { className: 'db-input', placeholder: 'http://127.0.0.1:7890 或 socks5://...', value: settings.proxy || '' })
      const fRate = el('input', { className: 'db-input', placeholder: '留空不限速，如 5M / 500K', value: settings.rate_limit || '' })
      const fSubLangs = el('input', { className: 'db-input', value: settings.sub_langs || '' })
      const fYtPath = el('input', { className: 'db-input db-mono', placeholder: '留空自动探测 PATH', value: settings.ytdlp_path || '' })
      const fFfPath = el('input', { className: 'db-input db-mono', placeholder: '留空自动探测 PATH', value: settings.ffmpeg_path || '' })

      const cEmbedSubs = el('input', { type: 'checkbox', checked: !!settings.embed_subs })
      const cWriteSubs = el('input', { type: 'checkbox', checked: !!settings.write_subs })
      const cThumb = el('input', { type: 'checkbox', checked: !!settings.embed_thumbnail })
      const cMeta = el('input', { type: 'checkbox', checked: !!settings.embed_metadata })
      const saveMsg = el('span', { className: 'db-muted', style: { fontSize: '12.5px' } })

      const saveBtn = el('button', {
        className: 'db-btn db-btn-primary',
        type: 'button',
        textContent: '保存设置',
        onclick: async () => {
          saveBtn.disabled = true
          saveMsg.textContent = '保存中…'
          try {
            settings = await api('settings', {
              method: 'PUT',
              body: JSON.stringify({
                download_dir: fDir.value.trim(),
                max_concurrent: Number(fConc.value) || 2,
                default_quality: fQual.value,
                default_container: fCont.value,
                audio_format: fAudio.value,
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
            void loadMeta()
          } catch (e) {
            saveMsg.textContent = `保存失败：${e.message}`
          } finally {
            saveBtn.disabled = false
          }
        },
      })

      const cfgCard = el(
        'div',
        { className: 'db-card vdl-section' },
        el('h3', { textContent: '下载与代理设置' }),
        el(
          'div',
          { className: 'vdl-settings-grid' },
          el('div', { className: 'vdl-field' }, el('label', { textContent: '下载目录（本机/容器路径）' }), fDir),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '最大并发数 (1–6)' }), fConc),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '默认画质' }), fQual),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '默认容器格式' }), fCont),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '提取音频格式' }), fAudio),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '代理地址 (HTTP/SOCKS5)' }), fProxy),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '下载限速' }), fRate),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '默认字幕语言' }), fSubLangs),
          el('div', { className: 'vdl-field' }, el('label', { textContent: '文件名模板 (yt-dlp -o)' }), fTmpl),
          el('div', { className: 'vdl-field' }, el('label', { textContent: 'yt-dlp 路径覆盖（可选）' }), fYtPath),
          el('div', { className: 'vdl-field' }, el('label', { textContent: 'ffmpeg 路径覆盖（可选）' }), fFfPath),
        ),
        el(
          'div',
          { className: 'vdl-quick-opts' },
          el('label', { className: 'vdl-check' }, cEmbedSubs, '默认内封字幕'),
          el('label', { className: 'vdl-check' }, cWriteSubs, '单独保存字幕文件'),
          el('label', { className: 'vdl-check' }, cThumb, '内嵌视频封面'),
          el('label', { className: 'vdl-check' }, cMeta, '写入媒体元数据'),
        ),
        el(
          'div',
          { className: 'vdl-actions' },
          saveBtn,
          el('button', { className: 'db-btn', type: 'button', textContent: '打开下载目录', onclick: () => openDownloadDir() }),
          saveMsg,
        ),
      )

      // --- Cookies Card ---
      const ckKey = el('input', { className: 'db-input', placeholder: '站点域名或 default（如 bilibili.com、youtube.com）' })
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
      const ckMsg = el('span', { className: 'db-muted', style: { fontSize: '12.5px' } })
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
            ckMsg.textContent = '已保存（已按 0600 权限落盘）'
            await loadMeta()
          } catch (e) {
            ckMsg.textContent = e.message
          } finally {
            ckSaveBtn.disabled = false
          }
        },
      })

      const cookieCard = el(
        'div',
        { className: 'db-card vdl-section' },
        el('h3', { textContent: '站点 Cookies 管理（用于高画质 / 会员 / 需登录站点）' }),
        el('div', { className: 'db-muted', style: { fontSize: '12.5px' }, textContent: '按域名命名（如 bilibili.com、youtube.com）时会自动匹配对应网站链接；命名为 default 时作为全局兜底。' }),
        ...cookies.map((c) =>
          el(
            'div',
            { className: 'vdl-cookie-row' },
            el('div', {}, el('strong', { className: 'db-mono', textContent: c.key }), el('span', { className: 'db-muted', style: { marginLeft: '10px', fontSize: '12px' }, textContent: `${c.entries} 条 Cookie · ${fmtBytes(c.size)}` })),
            el('button', {
              className: 'db-btn vdl-btn-sm',
              type: 'button',
              textContent: '删除',
              onclick: () => confirm(`删除「${c.key}」的 Cookie？`) && api(`cookies/${encodeURIComponent(c.key)}`, { method: 'DELETE' }).then(() => loadMeta()),
            }),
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

      // --- Tools Card ---
      const updateOut = el('pre', { className: 'vdl-log', style: { display: 'none' } })
      const updateBtn = el('button', {
        className: 'db-btn vdl-btn-sm',
        type: 'button',
        textContent: '检查 / 更新 yt-dlp',
        onclick: async () => {
          updateBtn.disabled = true
          updateOut.style.display = 'block'
          updateOut.textContent = '正在执行 yt-dlp -U…'
          try {
            const res = await api('tools/update-ytdlp', { method: 'POST' })
            updateOut.textContent = res.output || (res.ok ? '已检查更新' : res.error)
            if (res.tools) {
              tools = res.tools
              drawBadges()
            }
          } catch (e) {
            updateOut.textContent = e.message
          } finally {
            updateBtn.disabled = false
          }
        },
      })

      const toolsCard = el(
        'div',
        { className: 'db-card vdl-section' },
        el('h3', { textContent: '依赖工具状态' }),
        el(
          'div',
          { className: 'vdl-tool-row' },
          el(
            'div',
            {},
            el('div', { textContent: `yt-dlp：${tools?.ytdlp?.installed ? `${tools.ytdlp.version} (${tools.ytdlp.path})` : '未安装'}` }),
            el('div', { className: 'db-muted', style: { fontSize: '12.5px', marginTop: '4px' }, textContent: `ffmpeg：${tools?.ffmpeg?.installed ? `${tools.ffmpeg.version} (${tools.ffmpeg.path})` : '未安装（1080p+ 合流与抽音频需要 ffmpeg）'}` }),
          ),
          el(
            'div',
            { className: 'vdl-actions' },
            updateBtn,
            el('button', { className: 'db-btn vdl-btn-sm', type: 'button', textContent: '重新检测', onclick: () => loadMeta() }),
          ),
        ),
        updateOut,
      )

      settingsView.replaceChildren(cfgCard, cookieCard, toolsCard)
    }

    const onProgress = (t) => {
      if (view === 'queue') patchProgressInContainer(queueView, t)
    }

    listListeners.add(drawLists)
    settingsListeners.add(drawSettings)
    progressListeners.add(onProgress)
    drawLists()
    drawSettings()

    return () => {
      listListeners.delete(drawLists)
      settingsListeners.delete(drawSettings)
      progressListeners.delete(onProgress)
    }
  })

  // ================================================================ Right Dock
  ctx.registerRightDock(({ container }) => {
    const dock = el('div', { className: 'vdl-dock' })
    container.append(dock)

    const input = el('input', { className: 'db-input', type: 'url', placeholder: '粘贴视频链接快速下载…' })
    const qSel = el(
      'select',
      { className: 'vdl-select', style: { flex: '1' } },
      el('option', { value: '1080p', textContent: '1080p' }),
      el('option', { value: 'best', textContent: '最高画质' }),
      el('option', { value: '720p', textContent: '720p' }),
      el('option', { value: 'audio', textContent: '仅音频' }),
    )
    const goBtn = el('button', { className: 'db-btn db-btn-primary', type: 'submit', textContent: '下载' })
    const msg = el('div', { className: 'db-muted', style: { fontSize: '12px' } })
    const form = el('form', { className: 'vdl-dock-form' }, input, el('div', { className: 'vdl-dock-row' }, qSel, goBtn), msg)
    form.onsubmit = async (e) => {
      e.preventDefault()
      if (!input.value.trim()) return input.focus()
      goBtn.disabled = true
      msg.textContent = ''
      try {
        await enqueue({ url: input.value.trim(), quality: qSel.value, audio_only: qSel.value === 'audio' })
        input.value = ''
      } catch (err) {
        msg.textContent = err.message
      } finally {
        goBtn.disabled = false
      }
    }

    const listBox = el('div', { className: 'vdl-list' })
    const footer = el('button', {
      className: 'db-btn vdl-btn-sm',
      type: 'button',
      textContent: '打开视频下载器主页面 →',
      onclick: () => ctx.navigate({ tab: 'queue' }),
    })

    dock.append(form, listBox, footer)

    const drawDock = () => {
      const active = tasks.filter(isActive)
      const recentDone = tasks.filter((t) => t.status === 'completed').slice(0, 4)
      const shown = [...active, ...recentDone]
      listBox.replaceChildren(
        ...(shown.length
          ? shown.map((t) =>
              el(
                'div',
                { className: 'db-card vdl-dock-item', dataset: { taskId: t.id } },
                el('div', { className: 'vdl-dock-title', textContent: t.title || t.url }),
                isActive(t)
                  ? el(
                      'div',
                      { className: 'vdl-progress-wrap' },
                      el('div', { className: 'vdl-bar' }, el('div', {
                        className: `vdl-bar-fill ${t.status === 'merging' ? 'merging' : ''}`,
                        dataset: { role: 'bar-fill' },
                        style: { width: `${Math.min(100, Math.max(0, t.progress || 0))}%` },
                      })),
                      el(
                        'div',
                        { className: 'vdl-progress-meta' },
                        el('span', { dataset: { role: 'prog-left' }, textContent: `${statusLabel(t)} · ${(t.progress || 0).toFixed(0)}%` }),
                        el('span', { dataset: { role: 'prog-right' }, textContent: t.speed || t.eta || '' }),
                      ),
                    )
                  : el(
                      'div',
                      { className: 'vdl-progress-meta' },
                      el('span', { textContent: fmtBytes(t.file_size) || '已完成' }),
                      el('button', {
                        className: 'db-btn vdl-btn-sm',
                        type: 'button',
                        textContent: '打开目录',
                        onclick: () => openTaskDir(t.id),
                      }),
                    ),
              ),
            )
          : [el('div', { className: 'vdl-empty', textContent: '暂无下载任务' })]),
      )
    }

    const onProgress = (t) => patchProgressInContainer(listBox, t)
    dockListeners.add(drawDock)
    progressListeners.add(onProgress)
    drawDock()
    return () => {
      dockListeners.delete(drawDock)
      progressListeners.delete(onProgress)
    }
  })

  // ================================================================ Home Widget
  ctx.registerWidget('recent', ({ container }) => {
    const box = el('div', { className: 'vdl-widget' })
    const input = el('input', { className: 'db-input', style: { flex: '1', minWidth: '0' }, placeholder: '粘贴视频链接…' })
    const btn = el('button', { className: 'db-btn db-btn-primary vdl-btn-sm', type: 'submit', textContent: '下载' })
    const form = el('form', { className: 'vdl-wform' }, input, btn)
    form.onsubmit = async (e) => {
      e.preventDefault()
      if (!input.value.trim()) return
      btn.disabled = true
      try {
        await enqueue({ url: input.value.trim() })
        input.value = ''
      } catch (err) {
        alert(err.message)
      } finally {
        btn.disabled = false
      }
    }
    const rows = el('div')
    box.append(form, rows)
    container.append(box)

    const drawWidget = () => {
      const top = tasks.slice(0, 4)
      rows.replaceChildren(
        ...(top.length
          ? top.map((t) =>
              el(
                'div',
                { className: 'vdl-wrow', dataset: { taskId: t.id }, onclick: () => ctx.navigate({ tab: t.status === 'completed' ? 'library' : 'queue' }) },
                el('span', { className: 'vdl-wtitle', textContent: t.title || t.url }),
                el('span', {
                  className: 'db-muted db-mono',
                  dataset: { role: 'widget-prog' },
                  style: { fontSize: '12px' },
                  textContent: isActive(t) ? `${(t.progress || 0).toFixed(0)}%` : statusLabel(t),
                }),
              ),
            )
          : [el('div', { className: 'db-muted', style: { fontSize: '12.5px', padding: '6px 0' }, textContent: '暂无下载记录' })]),
      )
    }

    const onProgress = (t) => {
      const row = rows.querySelector(`[data-task-id="${t.id}"] [data-role="widget-prog"]`)
      if (row) row.textContent = isActive(t) ? `${(t.progress || 0).toFixed(0)}%` : statusLabel(t)
    }

    widgetListeners.add(drawWidget)
    progressListeners.add(onProgress)
    drawWidget()
    return () => {
      widgetListeners.delete(drawWidget)
      progressListeners.delete(onProgress)
    }
  })

  // ================================================================ Commands
  ctx.registerCommands([
    { id: 'queue', title: '打开视频下载队列', sub: '视频下载器', run: () => ctx.navigate({ tab: 'queue' }) },
    { id: 'library', title: '打开已下载媒体库', sub: '视频下载器', run: () => ctx.navigate({ tab: 'library' }) },
    { id: 'settings', title: '视频下载器设置与 Cookies', sub: '视频下载器', run: () => ctx.navigate({ tab: 'settings' }) },
  ])

  void loadTasks(true)
  void loadMeta()
  void listen()

  return () => {
    clearInterval(pollTimer)
    ctl.abort()
    ctx.setRightDockBadge(null)
  }
}
