// Dashbord Media Hub (影音中心) — Native ESM UI for Dashbord Dynamic External Connector.
// Zero build step; communicates strictly via ctx.connector.fetch (proxied same-origin by Dashbord).

import { createApi } from './lib/api.js'
import { el, fmtBytes, isActiveTask, taskStatusLabel } from './lib/dom.js'
import { icon } from './lib/icons.js'
import { createAudioEngine } from './player/audio-engine.js'
import { createMiniBar } from './player/mini-bar.js'
import { createSmartBar } from './views/smart-bar.js'
import { createVideoPlayer } from './views/video-player.js'
import { createFeedView } from './views/feed.js'
import { createSearchView } from './views/search.js'
import { createMusicView } from './views/music.js'
import { createCollectionsView } from './views/collections.js'
import { createCollectModal } from './views/collect-modal.js'
import { createQueueView } from './views/queue.js'
import { createLibraryView } from './views/library.js'
import { createSettingsView } from './views/settings.js'

const VALID_TABS = new Set(['feed', 'search', 'music', 'collections', 'queue', 'library', 'settings'])

/** @param {any} ctx */
export function activate(ctx) {
  const { api, thumbUrl, streamProxyUrl } = createApi(ctx)

  let tasks = []
  let settings = null
  let cookies = []
  let tools = null
  let sources = []
  let musicLibrary = { favorites: [], playlists: [], history: [] }
  let view = 'feed'
  let lastError = ''

  const hostTasks = new Map()
  const knownStatus = new Map()

  const pageListeners = new Set()
  const dockListeners = new Set()
  const widgetListeners = new Set()
  const progressListeners = new Set()
  const completedListeners = new Set()

  const loadMusicLibrary = async () => {
    try {
      musicLibrary = await api('music/library')
      setNav()
      pageListeners.forEach((fn) => fn('music'))
    } catch {}
  }

  // Global singleton music engine — survives tab switches and page unmount.
  const audioEngine = createAudioEngine({
    api,
    streamProxyUrl,
    thumbUrl,
    onLibraryChanged: () => void loadMusicLibrary(),
  })

  const isFavorited = (itemId) => (musicLibrary.favorites || []).some((f) => f.id === itemId)

  const toggleFavorite = async (item) => {
    if (!item?.id) return
    try {
      const res = await api('music/favorites/toggle', { method: 'POST', body: JSON.stringify(item) })
      if (res.library) musicLibrary = res.library
      setNav()
      pageListeners.forEach((fn) => fn('music'))
    } catch (e) {
      alert(e.message)
    }
  }

  let openCollectPicker = null
  const addToPlaylist = (itemOrItems, opts = {}) => {
    if (openCollectPicker) {
      openCollectPicker(itemOrItems, opts)
      return
    }
    alert('请先打开影音中心主页面以选择合集')
  }

  const updateDockBadge = () => {
    const activeCount = tasks.filter(isActiveTask).length
    if (activeCount > 0) {
      ctx.setRightDockBadge({ text: String(activeCount), pulse: true, tone: 'info' })
    } else if (audioEngine.getState().playing) {
      ctx.setRightDockBadge({ text: '♪', pulse: false, tone: 'ok' })
    } else {
      ctx.setRightDockBadge(null)
    }
  }

  const unsubBadge = audioEngine.subscribe(() => updateDockBadge())

  const setNav = () => {
    const queueCount = tasks.filter((t) => t.status !== 'completed').length
    const libCount = tasks.filter((t) => t.status === 'completed').length
    const colCount = (musicLibrary.playlists || []).length + (musicLibrary.favorites || []).length
    ctx.setPageNav(
      [
        { id: 'feed', label: '发现', icon: 'compass' },
        { id: 'search', label: '聚合搜索', icon: 'search' },
        { id: 'music', label: '音乐厅', icon: 'music' },
        { id: 'collections', label: '收藏合集', icon: 'star', badge: colCount || undefined },
        { id: 'queue', label: '下载队列', icon: 'list', badge: queueCount || undefined },
        { id: 'library', label: '本地媒体库', icon: 'book-open', badge: libCount || undefined },
        { id: 'settings', label: '数据源与设置', icon: 'settings' },
      ],
      view,
      (id) => {
        if (!VALID_TABS.has(id)) return
        view = id
        setNav()
        pageListeners.forEach((fn) => fn('nav'))
      },
    )
  }

  const syncHostNotifications = (nextTasks, initial = false) => {
    const leader = typeof ctx.isLeaderTab === 'function' ? ctx.isLeaderTab() : true
    for (const t of nextTasks) {
      const prev = knownStatus.get(t.id)
      knownStatus.set(t.id, t.status)
      if (!initial && t.status === 'completed' && prev && prev !== 'completed') {
        completedListeners.forEach((fn) => fn(t))
      }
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
        ctx.notify?.({ severity: 'ok', title: '媒体下载完成', detail: t.title, tab: 'library' }).catch(() => {})
        ctx.activity?.log({ summary: `下载媒体「${t.title}」`, detail: fmtBytes(t.file_size), severity: 'ok', tab: 'library' }).catch(() => {})
      } else if (t.status === 'failed' && prev && prev !== 'failed') {
        const hid = hostTasks.get(t.id)
        if (hid) {
          ctx.tasks?.update(hid, { status: 'error', stage: '失败', message: t.error || '' }).catch(() => {})
          hostTasks.delete(t.id)
        }
        ctx.notify?.({ severity: 'error', title: '媒体下载失败', detail: `${t.title}：${t.error || '未知错误'}`, tab: 'queue' }).catch(() => {})
      } else if (t.status === 'cancelled') {
        const hid = hostTasks.get(t.id)
        if (hid) {
          ctx.tasks?.update(hid, { status: 'cancelled', stage: '已取消' }).catch(() => {})
          hostTasks.delete(t.id)
        }
      }
    }
  }

  const notifyAll = (reason = 'all') => {
    updateDockBadge()
    setNav()
    pageListeners.forEach((fn) => fn(reason))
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
    notifyAll('tasks')
  }

  const loadSources = async () => {
    try {
      const res = await api('sources')
      sources = res.sources || []
      pageListeners.forEach((fn) => fn('sources'))
    } catch {}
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
      pageListeners.forEach((fn) => fn('meta'))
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

  // Live SSE listener + active download fallback poll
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
            } else if (evType === 'sources') {
              void loadSources()
            } else if (evType === 'music_library') {
              void loadMusicLibrary()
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
    if (!tasks.some(isActiveTask)) return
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
        notifyAll('tasks')
      } else {
        tasks = next
        for (const t of tasks) {
          if (isActiveTask(t)) progressListeners.forEach((fn) => fn(t))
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
  const downloadMediaItem = async (item, { cacheMode = false } = {}) => {
    if (!item?.web_url) {
      alert('该条目没有可下载的原始链接')
      return null
    }
    try {
      const isMusic = item.kind === 'music'
      return await enqueue({
        url: item.web_url,
        title: item.title,
        uploader: item.artist,
        duration: item.duration,
        thumbnail: item.cover,
        extractor: item.source_name,
        audio_only: isMusic,
        quality: isMusic ? 'audio' : (settings?.default_quality || '1080p'),
        subdir: cacheMode ? (settings?.cache_subdir || 'cache') : '',
      })
    } catch (e) {
      alert(`提交下载失败：${e.message}`)
      return null
    }
  }
  const downloadCollection = async (items, collectionTitle = '') => {
    if (!Array.isArray(items) || !items.length) return null
    try {
      const res = await api('tasks/batch', {
        method: 'POST',
        body: JSON.stringify({
          items,
          quality: settings?.default_quality || '1080p',
          container: settings?.default_container || 'mp4',
          audio_only: false,
          embed_subs: !!settings?.embed_subs,
          subdir: collectionTitle || '',
        }),
      })
      await loadTasks(false)
      return res
    } catch (e) {
      alert(`批量提交下载失败：${e.message}`)
      return null
    }
  }
  const cancelTask = (id) => api(`tasks/${id}/cancel`, { method: 'POST' }).catch((e) => alert(e.message))
  const retryTask = (id) => api(`tasks/${id}/retry`, { method: 'POST' }).catch((e) => alert(e.message))
  const openTaskDir = (id) => api(`tasks/${id}/open-dir`, { method: 'POST' }).catch((e) => alert(e.message))
  const openDownloadDir = () => api('open-dir', { method: 'POST' }).catch((e) => alert(e.message))
  const deleteTask = (id, delFile = false) =>
    api(`tasks/${id}${delFile ? '?delete_file=1' : ''}`, { method: 'DELETE' }).catch((e) => alert(e.message))

  // Global singleton video player — survives tab switches and page unmount as a bottom-right floating mini-player.
  let activeProbeUrl = null
  const videoPlayer = createVideoPlayer({
    api,
    streamProxyUrl,
    audioEngine,
    isFavorited,
    onToggleFavorite: (item) => toggleFavorite(item),
    onCollectItem: (items, opts) => addToPlaylist(items, opts),
    onDownloadItem: (item) => void downloadMediaItem(item),
    onDownloadCollection: (items, title) => downloadCollection(items, title),
    onProbeUrl: (u) => activeProbeUrl?.(u),
    onCacheAndPlay: (item) => downloadMediaItem(item, { cacheMode: true }),
    onExpandRequest: (targetTab) => ctx.navigate({ tab: targetTab || 'feed' }),
  })
  completedListeners.add((t) => videoPlayer.onTaskCompleted(t))

  const patchDockProgress = (root, task) => {
    const card = root.querySelector(`[data-task-id="${task.id}"]`)
    if (!card) return
    const fill = card.querySelector('[data-role="bar-fill"]')
    if (fill) {
      fill.style.width = `${Math.min(100, Math.max(0, task.progress || 0))}%`
      fill.className = `vdl-bar-fill ${task.status === 'merging' ? 'merging' : ''}`
    }
    const left = card.querySelector('[data-role="prog-left"]')
    if (left) left.textContent = `${taskStatusLabel(task)} · ${(task.progress || 0).toFixed(0)}%`
    const right = card.querySelector('[data-role="prog-right"]')
    if (right) right.textContent = task.speed || task.eta || ''
  }

  // ================================================================ Main Page
  ctx.registerPage(({ container, data }) => {
    if (data?.tab && VALID_TABS.has(data.tab)) {
      view = data.tab
    }
    setNav()

    const page = el('div', { className: 'vdl-page' })
    container.append(page)

    const headStatus = el('div', { className: 'vdl-head-status' })
    const head = el(
      'header',
      { className: 'vdl-head' },
      el('div', { className: 'vdl-head-left' }, el('h2', { className: 'db-title vdl-h', textContent: '影音中心' })),
      headStatus,
    )

    const switchView = (nextTab) => {
      if (!VALID_TABS.has(nextTab)) return
      view = nextTab
      setNav()
      syncVisibility()
    }

    const collectModal = createCollectModal({
      api,
      getMusicLibrary: () => musicLibrary,
      onReloadLibrary: loadMusicLibrary,
    })
    openCollectPicker = (items, opts) => collectModal.open(items, opts)

    const smartBar = createSmartBar({
      api,
      getCookies: () => cookies,
      getSettings: () => settings,
      onSearch: (q, k) => {
        switchView('search')
        searchView.search(q, k)
      },
      onPlayArtist: (name) => {
        void audioEngine.playArtist(name, { shuffle: false })
      },
      onPlayCollection: (col, idx) => {
        void videoPlayer.playCollection(col, idx, view)
      },
      onCollectItems: (items, opts) => addToPlaylist(items, opts),
      onEnqueued: () => {
        void loadTasks(false)
        switchView('queue')
      },
    })

    const playerSlot = el('div')
    activeProbeUrl = (u) => {
      smartBar.probeUrl(u)
      page.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }

    const feedView = createFeedView({
      api,
      thumbUrl,
      getSources: () => sources,
      isFavorited,
      onPlayVideo: (item) => void videoPlayer.playItem(item, view),
      onPlayMusic: (item) => audioEngine.playTrack(item),
      onToggleFavorite: (item) => void toggleFavorite(item),
      onCollectItem: (item) => addToPlaylist(item),
      onDownloadItem: (item) => void downloadMediaItem(item),
    })

    const searchView = createSearchView({
      api,
      thumbUrl,
      getSources: () => sources,
      isFavorited,
      onPlayVideo: (item) => void videoPlayer.playItem(item, view),
      onPlayMusic: (item, list) => audioEngine.playTrack(item, list),
      onEnqueueNext: (item) => audioEngine.enqueueNext(item),
      onPlayArtist: (name, opts) => void audioEngine.playArtist(name, opts),
      onToggleFavorite: (item) => void toggleFavorite(item),
      onAddToPlaylist: (item) => addToPlaylist(item),
      onDownloadItem: (item) => void downloadMediaItem(item),
    })

    const musicView = createMusicView({
      api,
      thumbUrl,
      audioEngine,
      getSources: () => sources,
      getMusicLibrary: () => musicLibrary,
      onReloadLibrary: loadMusicLibrary,
      onToggleFavorite: (item) => void toggleFavorite(item),
      onAddToPlaylist: (item) => addToPlaylist(item),
      onDownloadItem: (item) => void downloadMediaItem(item),
    })

    const collectionsView = createCollectionsView({
      api,
      thumbUrl,
      audioEngine,
      getMusicLibrary: () => musicLibrary,
      onReloadLibrary: loadMusicLibrary,
      onPlayVideo: (item) => void videoPlayer.playItem(item, view),
      onPlayCollection: (col, idx) => void videoPlayer.playCollection(col, idx, view),
      onPlayMusic: (item, list) => audioEngine.playTrack(item, list),
      onEnqueueNext: (item) => audioEngine.enqueueNext(item),
      onToggleFavorite: (item) => void toggleFavorite(item),
      onCollectItem: (item) => addToPlaylist(item),
      onDownloadItem: (item) => void downloadMediaItem(item),
      onDownloadCollection: (items, title) => downloadCollection(items, title),
    })

    const queueView = createQueueView({
      api,
      getTasks: () => tasks,
      getLastError: () => lastError,
      onCancel: cancelTask,
      onRetry: retryTask,
      onDelete: deleteTask,
    })

    const libraryView = createLibraryView({
      api,
      getTasks: () => tasks,
      isFavorited,
      onPreviewTask: (t) => videoPlayer.playLocalTask(t, view),
      onPlayAsMusic: (item) => audioEngine.playTrack(item),
      onEnqueueMusic: (item) => audioEngine.enqueueNext(item),
      onToggleFavorite: (item) => void toggleFavorite(item),
      onCollectItem: (item) => addToPlaylist(item),
      onOpenTaskDir: openTaskDir,
      onOpenDownloadDir: openDownloadDir,
      onDeleteTask: deleteTask,
    })

    const settingsView = createSettingsView({
      api,
      getSettings: () => settings,
      getCookies: () => cookies,
      getTools: () => tools,
      getSources: () => sources,
      onReloadMeta: loadMeta,
      onReloadSources: loadSources,
      onOpenDownloadDir: openDownloadDir,
    })

    const miniBar = createMiniBar({
      audioEngine,
      thumbUrl,
      isFavorited,
      onToggleFavorite: (item) => void toggleFavorite(item),
      onAddToPlaylist: (item) => addToPlaylist(item),
      onDownloadTrack: (item) => void downloadMediaItem(item),
    })

    page.append(
      head,
      smartBar.node,
      playerSlot,
      feedView.node,
      searchView.node,
      musicView.node,
      collectionsView.node,
      queueView.node,
      libraryView.node,
      settingsView.node,
      miniBar.node,
      collectModal.node,
    )
    videoPlayer.mountInline(playerSlot)

    const drawBadges = () => {
      if (!tools) return
      headStatus.replaceChildren(
        el(
          'span',
          { className: 'vdl-status-item' },
          el('span', { className: `vdl-dot ${tools.ytdlp?.installed ? 'vdl-dot-ok' : 'vdl-dot-err'}` }),
          tools.ytdlp?.installed ? `yt-dlp ${tools.ytdlp.version || '就绪'}` : '未检测到 yt-dlp',
        ),
        el(
          'span',
          { className: 'vdl-status-item' },
          el('span', { className: `vdl-dot ${tools.ffmpeg?.installed ? 'vdl-dot-ok' : 'vdl-dot-warn'}` }),
          tools.ffmpeg?.installed ? `ffmpeg ${tools.ffmpeg.version || '就绪'}` : '未检测到 ffmpeg',
        ),
      )
    }

    const syncVisibility = () => {
      smartBar.node.style.display = (view === 'settings' || view === 'music') ? 'none' : 'flex'
      feedView.node.style.display = view === 'feed' ? 'flex' : 'none'
      searchView.node.style.display = view === 'search' ? 'flex' : 'none'
      musicView.node.style.display = view === 'music' ? 'flex' : 'none'
      collectionsView.node.style.display = view === 'collections' ? 'flex' : 'none'
      queueView.node.style.display = view === 'queue' ? 'flex' : 'none'
      libraryView.node.style.display = view === 'library' ? 'flex' : 'none'
      settingsView.node.style.display = view === 'settings' ? 'flex' : 'none'

      videoPlayer.onTabChange(view)
      if (view === 'feed') feedView.ensureLoaded()
      if (view === 'music') musicView.refresh()
      if (view === 'collections') collectionsView.refresh()
      if (view === 'queue') queueView.refresh()
      if (view === 'library') libraryView.refresh()
      if (view === 'settings') settingsView.refresh()
    }

    const onUpdate = (reason) => {
      drawBadges()
      if (reason === 'meta' || reason === 'all') smartBar.refreshSelectors()
      if (reason === 'sources' || reason === 'all') {
        feedView.refreshSources()
        searchView.refresh()
        if (view === 'music') musicView.refresh()
        if (view === 'settings') settingsView.refresh()
      }
      if (reason === 'music' || reason === 'all') {
        miniBar.refresh()
        collectModal.refresh()
        feedView.refresh()
        searchView.refresh()
        if (view === 'music') musicView.refresh()
        if (view === 'collections') collectionsView.refresh()
        if (view === 'library') libraryView.refresh()
      }
      if (reason === 'tasks' || reason === 'all') {
        if (view === 'queue') queueView.refresh()
        if (view === 'library') libraryView.refresh()
      }
      if (reason === 'meta' && view === 'settings') {
        settingsView.refresh()
      }
      if (reason === 'nav') {
        syncVisibility()
      }
    }

    const onProgress = (t) => {
      if (view === 'queue') queueView.patchProgress(t)
    }

    pageListeners.add(onUpdate)
    progressListeners.add(onProgress)
    drawBadges()
    syncVisibility()

    // Dashbord keeps plugin pages alive by moving their host into <div id="plugin-parking" hidden>
    // instead of unmounting them when switching to Home or other modules. Watch #plugin-parking
    // and hashchange so the video seamlessly detaches to bottom-right global float when parked,
    // and re-docks inline when returning to 影音中心.
    const shadowHost = container.getRootNode?.()?.host || container
    const isPageParked = () => Boolean(shadowHost.closest?.('#plugin-parking') || shadowHost.closest?.('[hidden]'))
    let lastParked = isPageParked()
    const syncParkingState = () => {
      const parked = isPageParked()
      if (parked === lastParked) return
      lastParked = parked
      if (parked) {
        videoPlayer.detachToGlobalFloat()
      } else {
        videoPlayer.mountInline(playerSlot, view)
      }
    }

    let parkingObs = null
    const attachParkingObserver = () => {
      const parkingEl = document.getElementById('plugin-parking')
      if (!parkingEl || parkingObs) return
      parkingObs = new MutationObserver(syncParkingState)
      parkingObs.observe(parkingEl, { childList: true })
    }
    attachParkingObserver()
    const bodyObs = new MutationObserver(() => {
      attachParkingObserver()
      syncParkingState()
    })
    bodyObs.observe(document.body, { childList: true })
    window.addEventListener('hashchange', syncParkingState)
    window.addEventListener('popstate', syncParkingState)

    return () => {
      bodyObs.disconnect()
      parkingObs?.disconnect()
      window.removeEventListener('hashchange', syncParkingState)
      window.removeEventListener('popstate', syncParkingState)
      pageListeners.delete(onUpdate)
      progressListeners.delete(onProgress)
      activeProbeUrl = null
      openCollectPicker = null
      collectModal.destroy()
      miniBar.destroy()
      videoPlayer.detachToGlobalFloat()
    }
  })

  // ================================================================ Right Dock
  ctx.registerRightDock(({ container }) => {
    const dock = el('div', { className: 'vdl-dock' })
    container.append(dock)

    // --- Mini Music Player in Right Dock ---
    const mCover = el('img', { className: 'vdl-cover-xs', alt: '', style: { display: 'none' } })
    const mCoverFallback = el('div', { className: 'vdl-cover-xs vdl-cover-placeholder' }, icon('music', 16))
    const mTitle = el('div', { className: 'vdl-dock-title', textContent: '未播放音乐' })
    const mSub = el('div', { className: 'vdl-meta-line', textContent: '点击随心听或输入点播' })
    const mPlayBtn = el('button', { className: 'vdl-play-circle sm', type: 'button', title: '播放 / 暂停', onclick: () => audioEngine.togglePlay() }, icon('play', 14))
    const mQuickInput = el('input', { className: 'db-input', style: { flex: '1', minWidth: '0' }, placeholder: '歌手或歌名快速点播…' })
    const mQuickGo = el('button', { className: 'db-btn vdl-btn-sm', type: 'submit', textContent: '点播' })
    const mQuickForm = el('form', { className: 'vdl-dock-row' }, mQuickInput, mQuickGo)
    mQuickForm.onsubmit = async (e) => {
      e.preventDefault()
      const q = mQuickInput.value.trim()
      if (!q) return
      mQuickGo.disabled = true
      try {
        const res = await api(`search?q=${encodeURIComponent(q)}&kind=music&limit=10`)
        if (res.items?.length) {
          audioEngine.playTrack(res.items[0], res.items)
          mQuickInput.value = ''
        } else {
          await audioEngine.playArtist(q, { shuffle: true })
          mQuickInput.value = ''
        }
      } catch (err) {
        alert(err.message)
      } finally {
        mQuickGo.disabled = false
      }
    }

    const musicCard = el(
      'div',
      { className: 'vdl-dock-music' },
      el(
        'div',
        { className: 'vdl-dock-music-top' },
        mCover,
        mCoverFallback,
        el('div', { className: 'vdl-task-body' }, mTitle, mSub),
      ),
      el(
        'div',
        { className: 'vdl-transport' },
        el('button', { className: 'vdl-icon-btn', type: 'button', title: '上一首', onclick: () => void audioEngine.prev() }, icon('prev', 15)),
        mPlayBtn,
        el('button', { className: 'vdl-icon-btn', type: 'button', title: '下一首', onclick: () => void audioEngine.next(false) }, icon('next', 15)),
        el('button', { className: 'db-btn vdl-btn-sm', type: 'button', style: { marginLeft: 'auto' }, onclick: () => void audioEngine.startRadio({ mode: 'all' }) }, icon('radio', 13), '随心听'),
      ),
      mQuickForm,
    )

    let lastDockPlayKey = ''
    const syncDockMusic = (st) => {
      if (st.current) {
        if (st.current.cover) {
          mCover.src = thumbUrl(st.current.cover)
          mCover.style.display = 'block'
          mCoverFallback.style.display = 'none'
        } else {
          mCover.style.display = 'none'
          mCoverFallback.style.display = 'flex'
        }
        mTitle.textContent = st.current.title || '未知曲目'
        mSub.textContent = st.error || st.notice || [st.current.artist, st.resolvedSource || st.current.source_name].filter(Boolean).join(' · ')
      } else {
        mCover.style.display = 'none'
        mCoverFallback.style.display = 'flex'
        mTitle.textContent = '未播放音乐'
        mSub.textContent = st.error || st.notice || '点击随心听或输入点播'
      }
      const key = st.loading ? 'loading' : st.playing ? 'playing' : 'paused'
      if (key !== lastDockPlayKey) {
        lastDockPlayKey = key
        mPlayBtn.replaceChildren(st.loading ? icon('loader', 14, 'vdl-spin') : icon(st.playing ? 'pause' : 'play', 14))
      }
    }
    const unsubDockMusic = audioEngine.subscribe(syncDockMusic)

    // --- Quick URL Download Form ---
    const input = el('input', { className: 'db-input', type: 'url', placeholder: '粘贴视频链接快速下载…' })
    const qSel = el(
      'select',
      { className: 'vdl-select', style: { flex: '1' } },
      el('option', { value: '1080p', textContent: '1080p' }),
      el('option', { value: 'best', textContent: '最高画质' }),
      el('option', { value: '720p', textContent: '720p' }),
      el('option', { value: 'audio', textContent: '仅音频' }),
    )
    const goBtn = el('button', { className: 'db-btn db-btn-primary vdl-btn-sm', type: 'submit', textContent: '下载' })
    const msg = el('div', { className: 'vdl-meta-line' })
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
      textContent: '打开影音中心主页面 →',
      onclick: () => ctx.navigate({ tab: 'feed' }),
    })

    dock.append(musicCard, form, listBox, footer)

    const drawDock = () => {
      const active = tasks.filter(isActiveTask)
      const recentDone = tasks.filter((t) => t.status === 'completed').slice(0, 4)
      const shown = [...active, ...recentDone]
      listBox.replaceChildren(
        ...(shown.length
          ? shown.map((t) =>
              el(
                'div',
                { className: 'vdl-dock-item', dataset: { taskId: t.id } },
                el('div', { className: 'vdl-dock-title', textContent: t.title || t.url }),
                isActiveTask(t)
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
                        el('span', { dataset: { role: 'prog-left' }, textContent: `${taskStatusLabel(t)} · ${(t.progress || 0).toFixed(0)}%` }),
                        el('span', { dataset: { role: 'prog-right' }, textContent: t.speed || t.eta || '' }),
                      ),
                    )
                  : el(
                      'div',
                      { className: 'vdl-progress-meta' },
                      el('span', { textContent: fmtBytes(t.file_size) || '已完成' }),
                      el('button', {
                        className: 'vdl-icon-btn',
                        type: 'button',
                        title: '打开目录',
                        onclick: () => openTaskDir(t.id),
                      }, icon('folder', 14)),
                    ),
              ),
            )
          : [el('div', { className: 'vdl-empty', textContent: '暂无下载任务' })]),
      )
    }

    const onProgress = (t) => patchDockProgress(listBox, t)
    dockListeners.add(drawDock)
    progressListeners.add(onProgress)
    drawDock()
    return () => {
      unsubDockMusic()
      dockListeners.delete(drawDock)
      progressListeners.delete(onProgress)
    }
  })

  // ================================================================ Home Widgets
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
                  className: 'vdl-meta-line',
                  dataset: { role: 'widget-prog' },
                  textContent: isActiveTask(t) ? `${(t.progress || 0).toFixed(0)}%` : taskStatusLabel(t),
                }),
              ),
            )
          : [el('div', { className: 'vdl-meta-line', style: { padding: '6px 0' }, textContent: '暂无下载记录' })]),
      )
    }

    const onProgress = (t) => {
      const row = rows.querySelector(`[data-task-id="${t.id}"] [data-role="widget-prog"]`)
      if (row) row.textContent = isActiveTask(t) ? `${(t.progress || 0).toFixed(0)}%` : taskStatusLabel(t)
    }

    widgetListeners.add(drawWidget)
    progressListeners.add(onProgress)
    drawWidget()
    return () => {
      widgetListeners.delete(drawWidget)
      progressListeners.delete(onProgress)
    }
  })

  ctx.registerWidget('music', ({ container }) => {
    const box = el('div', { className: 'vdl-music-widget' })
    const cover = el('img', { className: 'vdl-cover-xs', alt: '', style: { display: 'none' } })
    const coverFallback = el('div', { className: 'vdl-cover-xs vdl-cover-placeholder' }, icon('music', 16))
    const title = el('div', { className: 'vdl-wtitle', style: { fontWeight: '600' }, textContent: '音乐随心听' })
    const sub = el('div', { className: 'vdl-meta-line', textContent: '一键开启随机播放' })
    const playBtn = el('button', { className: 'vdl-play-circle sm', type: 'button', title: '播放 / 暂停', onclick: () => audioEngine.togglePlay() }, icon('play', 14))
    const nextBtn = el('button', { className: 'vdl-icon-btn', type: 'button', title: '下一首', onclick: () => void audioEngine.next(false) }, icon('next', 15))
    const radioBtn = el('button', { className: 'db-btn vdl-btn-sm', type: 'button', style: { marginLeft: 'auto' }, onclick: () => void audioEngine.startRadio({ mode: 'all' }) }, icon('radio', 13), '随心听')

    box.append(
      el(
        'div',
        { className: 'vdl-dock-music-top', style: { cursor: 'pointer' }, onclick: () => ctx.navigate({ tab: 'music' }) },
        cover,
        coverFallback,
        el('div', { className: 'vdl-task-body' }, title, sub),
      ),
      el('div', { className: 'vdl-transport' }, playBtn, nextBtn, radioBtn),
    )
    container.append(box)

    let lastWKey = ''
    const unsub = audioEngine.subscribe((st) => {
      if (st.current) {
        if (st.current.cover) {
          cover.src = thumbUrl(st.current.cover)
          cover.style.display = 'block'
          coverFallback.style.display = 'none'
        } else {
          cover.style.display = 'none'
          coverFallback.style.display = 'flex'
        }
        title.textContent = st.current.title || '未知曲目'
        sub.textContent = st.error || st.notice || [st.current.artist, st.resolvedSource || st.current.source_name].filter(Boolean).join(' · ')
      } else {
        cover.style.display = 'none'
        coverFallback.style.display = 'flex'
        title.textContent = '音乐随心听'
        sub.textContent = '一键开启随机播放'
      }
      const key = st.loading ? 'loading' : st.playing ? 'playing' : 'paused'
      if (key !== lastWKey) {
        lastWKey = key
        playBtn.replaceChildren(st.loading ? icon('loader', 14, 'vdl-spin') : icon(st.playing ? 'pause' : 'play', 14))
      }
    })
    return () => unsub()
  })

  // ================================================================ Commands
  ctx.registerCommands([
    { id: 'feed', title: '打开发现推荐流', sub: '影音中心', run: () => ctx.navigate({ tab: 'feed' }) },
    { id: 'search', title: '打开全平台聚合搜索', sub: '影音中心', run: () => ctx.navigate({ tab: 'search' }) },
    { id: 'music', title: '打开音乐厅', sub: '影音中心', run: () => ctx.navigate({ tab: 'music' }) },
    { id: 'collections', title: '打开收藏合集', sub: '影音中心', run: () => ctx.navigate({ tab: 'collections' }) },
    { id: 'radio', title: '音乐：开启随心听电台', sub: '影音中心', run: () => void audioEngine.startRadio({ mode: 'all' }) },
    { id: 'toggle-music', title: '音乐：播放 / 暂停', sub: '影音中心', run: () => audioEngine.togglePlay() },
    { id: 'next-track', title: '音乐：下一首', sub: '影音中心', run: () => void audioEngine.next(false) },
    { id: 'prev-track', title: '音乐：上一首', sub: '影音中心', run: () => void audioEngine.prev() },
    { id: 'queue', title: '打开下载队列', sub: '影音中心', run: () => ctx.navigate({ tab: 'queue' }) },
    { id: 'library', title: '打开本地媒体库', sub: '影音中心', run: () => ctx.navigate({ tab: 'library' }) },
    { id: 'settings', title: '影音中心数据源与设置', sub: '影音中心', run: () => ctx.navigate({ tab: 'settings' }) },
  ])

  void loadTasks(true)
  void loadMeta()
  void loadSources()
  void loadMusicLibrary()
  void listen()

  return () => {
    clearInterval(pollTimer)
    ctl.abort()
    unsubBadge()
    audioEngine.destroy()
    videoPlayer.close()
    ctx.setRightDockBadge(null)
  }
}
