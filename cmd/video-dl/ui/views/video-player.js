// Global singleton video player supporting:
// - Online streams (muxed or separated DASH video+audio) and local completed tasks
// - Multi-part / Bilibili season / YouTube playlist episode selector, auto-next, and batch download
// - Automatic bottom-right floating mini-player when switching tabs or leaving the plugin page
// - Seamless DOM reparenting (moveBefore) without interrupting playback

import { el, fmtDur, fmtViews } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

export function createVideoPlayer({
  api,
  streamProxyUrl,
  audioEngine,
  isFavorited,
  onToggleFavorite,
  onCollectItem,
  onDownloadItem,
  onDownloadCollection,
  onProbeUrl,
  onCacheAndPlay,
  onExpandRequest,
}) {
  let inlineSlot = null
  let globalFloatHost = null
  let cardEl = null
  let videoEl = null
  let audioEl = null
  let expandBtn = null
  let miniBtn = null
  let collectionBox = null

  let activeKey = ''
  let originTab = ''
  let isMini = false
  let userPinnedMini = false
  let isDetached = false
  let abortCtl = null
  let collectionAbortCtl = null
  let pendingCacheTaskId = null
  let cleanupMedia = null

  // Active collection / multi-part state
  let activeCollection = null
  let activeEpIndex = -1
  let autoNext = true
  let selectedEpSet = new Set()

  const stopMedia = () => {
    if (cleanupMedia) {
      cleanupMedia()
      cleanupMedia = null
    }
    videoEl = null
    audioEl = null
  }

  const removeGlobalHost = () => {
    if (globalFloatHost) {
      globalFloatHost.remove()
      globalFloatHost = null
    }
  }

  const applyCardLayout = () => {
    if (!cardEl) return
    cardEl.classList.toggle('is-mini', isMini)
    if (expandBtn) expandBtn.style.display = isMini ? 'inline-flex' : 'none'
    if (miniBtn) miniBtn.style.display = isMini ? 'none' : 'inline-flex'

    if (isDetached && isMini) {
      // Inherits Dashbord's live CSS tokens directly from :root (both light and data-theme="dark")
      // and respects Dashbord's Right Dock / bottom bar layout offsets just like VideoFloatingDock.
      Object.assign(cardEl.style, {
        position: 'fixed',
        right: 'calc(var(--right-dock-w, 0px) + 1rem)',
        bottom: 'calc(var(--mobile-nav-h, 0px) + var(--ticker-h, 0px) + var(--corner-dock-h, 0px) + 1rem)',
        width: 'min(392px, calc(100vw - 1.5rem))',
        zIndex: '64',
        padding: '0',
        borderRadius: '12px',
        border: '1px solid var(--color-hairline, rgba(148, 163, 184, 0.3))',
        background: 'var(--surface-glass-strong, var(--color-canvas, #151923))',
        color: 'var(--color-ink, #f1f5f9)',
        backdropFilter: 'blur(18px) saturate(1.6)',
        WebkitBackdropFilter: 'blur(18px) saturate(1.6)',
        boxShadow: 'var(--shadow-2xl, 0 20px 48px rgba(0, 0, 0, 0.36))',
        display: 'flex',
        flexDirection: 'column',
        overflow: 'hidden',
        fontFamily: 'var(--font-sans, system-ui, -apple-system, sans-serif)',
      })
      if (videoEl) {
        Object.assign(videoEl.style, {
          width: '100%',
          maxHeight: '220px',
          borderRadius: '0',
          background: '#000',
          display: 'block',
        })
      }
    } else {
      cardEl.removeAttribute('style')
      if (videoEl) videoEl.removeAttribute('style')
    }
  }

  const reparentCard = (targetParent) => {
    if (!cardEl || !targetParent || cardEl.parentNode === targetParent) return
    const wasPlaying = videoEl && !videoEl.paused && !videoEl.ended
    if (typeof targetParent.moveBefore === 'function' && cardEl.isConnected && targetParent.isConnected) {
      try {
        targetParent.moveBefore(cardEl, null)
        return
      } catch {
        // fall back to append
      }
    }
    targetParent.append(cardEl)
    if (wasPlaying && videoEl) {
      videoEl.play().catch(() => {})
      if (audioEl) audioEl.play().catch(() => {})
    }
  }

  const setMini = (mini, pinnedByUser = false) => {
    if (!cardEl) return
    isMini = !!mini
    if (pinnedByUser) userPinnedMini = isMini
    if (!isMini) userPinnedMini = false
    applyCardLayout()
  }

  const mountInline = (slot, currentTab = '') => {
    inlineSlot = slot
    isDetached = false
    if (cardEl && inlineSlot) {
      if (!userPinnedMini && (!originTab || !currentTab || currentTab === originTab)) {
        isMini = false
      }
      reparentCard(inlineSlot)
      applyCardLayout()
    }
    removeGlobalHost()
  }

  const detachToGlobalFloat = () => {
    if (!cardEl || !activeKey || isDetached) {
      return
    }
    // Keep playing in bottom-right corner on document.body when Dashbord parks the plugin page
    // into #plugin-parking (keep-alive) or unmounts it.
    isMini = true
    isDetached = true
    if (!globalFloatHost) {
      globalFloatHost = document.createElement('div')
      globalFloatHost.setAttribute('data-vdl-global-pip', '1')
      const styleEl = document.createElement('style')
      styleEl.textContent = `
        [data-vdl-global-pip="1"] .vdl-hide-mini,
        [data-vdl-global-pip="1"] .vdl-player-sub { display: none !important; }
        [data-vdl-global-pip="1"] .vdl-player-head {
          display: flex; align-items: center; justify-content: space-between;
          gap: 8px; flex-wrap: nowrap;
          height: 36px; padding: 0 10px;
          border-bottom: 1px solid var(--color-hairline, rgba(148, 163, 184, 0.25));
          background: var(--color-canvas, transparent);
        }
        [data-vdl-global-pip="1"] .vdl-task-body { flex: 1 1 auto; min-width: 0; }
        [data-vdl-global-pip="1"] .vdl-player-title {
          font-size: 12px; font-weight: 550; line-height: 1.3;
          white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
          color: var(--color-ink, inherit);
        }
        [data-vdl-global-pip="1"] .vdl-player-actions {
          display: flex; align-items: center; gap: 2px; flex-shrink: 0;
        }
        [data-vdl-global-pip="1"] .vdl-icon-btn {
          display: inline-flex; align-items: center; justify-content: center;
          width: 26px; height: 26px; padding: 0; border: none; border-radius: 6px;
          background: transparent; color: var(--color-muted, #8b96ab); cursor: pointer;
        }
        [data-vdl-global-pip="1"] .vdl-icon-btn:hover {
          background: var(--color-surface-strong, rgba(148, 163, 184, 0.18));
          color: var(--color-ink, inherit);
        }
        [data-vdl-global-pip="1"] .vdl-audio { width: 100%; padding: 8px 10px; }
      `
      globalFloatHost.append(styleEl)
      document.body.append(globalFloatHost)
    }
    reparentCard(globalFloatHost)
    applyCardLayout()
  }

  const onTabChange = (currentTab) => {
    if (!cardEl || !activeKey || isDetached) return
    if (originTab && currentTab !== originTab) {
      setMini(true, false)
    } else if (!userPinnedMini && originTab && currentTab === originTab) {
      setMini(false, false)
    }
  }

  const close = () => {
    if (abortCtl) abortCtl.abort()
    if (collectionAbortCtl) collectionAbortCtl.abort()
    stopMedia()
    activeKey = ''
    originTab = ''
    isMini = false
    userPinnedMini = false
    isDetached = false
    pendingCacheTaskId = null
    activeCollection = null
    activeEpIndex = -1
    selectedEpSet.clear()
    if (cardEl) {
      cardEl.remove()
      cardEl = null
    }
    collectionBox = null
    expandBtn = null
    miniBtn = null
    removeGlobalHost()
  }

  const renderCollectionPanel = () => {
    if (!collectionBox) return
    if (!activeCollection || !activeCollection.items?.length || activeCollection.items.length <= 1) {
      collectionBox.style.display = 'none'
      collectionBox.replaceChildren()
      return
    }
    collectionBox.style.display = 'flex'
    const items = activeCollection.items
    const kindLabel =
      activeCollection.kind === 'multipart'
        ? '多P选集'
        : activeCollection.kind === 'season'
          ? '合集'
          : '播放列表'

    const selectedCount = items.filter((_, i) => selectedEpSet.has(i)).length
    const allSelected = selectedCount === items.length

    const autoNextInput = el('input', {
      type: 'checkbox',
      checked: autoNext,
      onchange: () => {
        autoNext = autoNextInput.checked
      },
    })

    const dlBtn = el(
      'button',
      {
        className: 'db-btn db-btn-primary vdl-btn-sm',
        type: 'button',
        disabled: selectedCount === 0,
        onclick: async () => {
          const picked = items.filter((_, i) => selectedEpSet.has(i))
          if (!picked.length) return
          dlBtn.disabled = true
          try {
            await onDownloadCollection?.(picked, activeCollection.title)
          } finally {
            dlBtn.disabled = false
          }
        },
      },
      icon('download', 13),
      `下载所选 (${selectedCount})`,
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

    const collectSelBtn = el(
      'button',
      {
        className: 'db-btn vdl-btn-sm',
        type: 'button',
        disabled: selectedCount === 0,
        onclick: () => {
          const picked = items.filter((_, i) => selectedEpSet.has(i))
          if (!picked.length) return
          onCollectItem?.(picked, { suggestedName: activeCollection.title || '', kind: 'video' })
        },
      },
      icon('listPlus', 13),
      `收藏所选 (${selectedCount})`,
    )

    const head = el(
      'div',
      { className: 'vdl-collection-head' },
      el(
        'div',
        { className: 'vdl-collection-meta' },
        el('span', { className: 'db-chip', textContent: kindLabel }),
        el('span', { className: 'vdl-collection-title', textContent: activeCollection.title || '合集' }),
        el('span', {
          className: 'vdl-meta-line',
          textContent: activeEpIndex >= 0 ? `第 ${activeEpIndex + 1} / ${items.length} 集` : `共 ${items.length} 集`,
        }),
      ),
      el(
        'div',
        { className: 'vdl-actions' },
        el('label', { className: 'vdl-switch' }, autoNextInput, '自动连播'),
        toggleAllBtn,
        collectSelBtn,
        dlBtn,
      ),
    )

    const listEl = el(
      'div',
      { className: 'vdl-collection-list' },
      ...items.map((ep, idx) => {
        const isCur = idx === activeEpIndex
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
            className: `vdl-ep-row ${isCur ? 'active' : ''}`,
            onclick: () => void playEpisodeAt(idx),
          },
          cb,
          el('span', { className: 'vdl-ep-idx', textContent: String(idx + 1).padStart(2, '0') }),
          el('span', { className: 'vdl-ep-title', textContent: ep.title, title: ep.title }),
          ep.duration ? el('span', { className: 'vdl-ep-dur', textContent: fmtDur(ep.duration) }) : null,
        )
      }),
    )

    collectionBox.replaceChildren(head, listEl)
  }

  const playEpisodeAt = async (idx) => {
    if (!activeCollection || !activeCollection.items?.length) return
    if (idx < 0 || idx >= activeCollection.items.length) return
    activeEpIndex = idx
    await playItem(activeCollection.items[idx], originTab, { keepCollection: true })
  }

  const probeCollectionForItem = async (item) => {
    if (!item?.web_url || item.source_id === 'local') return
    if (collectionAbortCtl) collectionAbortCtl.abort()
    collectionAbortCtl = new AbortController()
    const targetKey = item.id
    try {
      const res = await api('media/collection', {
        method: 'POST',
        signal: collectionAbortCtl.signal,
        body: JSON.stringify({ url: item.web_url, explicit: false }),
      })
      if (activeKey !== targetKey) return
      if (res?.items?.length > 1) {
        activeCollection = res
        const idx = res.items.findIndex(
          (ep) => ep.web_url === item.web_url || ep.id === item.id,
        )
        activeEpIndex = idx >= 0 ? idx : 0
        selectedEpSet = new Set(res.items.map((_, i) => i))
        renderCollectionPanel()
      }
    } catch {
      // Quiet background probe: ignore errors for single videos.
    }
  }

  const buildShell = ({ title, subtitle, extraActions = [] }) => {
    expandBtn = el('button', {
      className: 'vdl-icon-btn',
      type: 'button',
      title: '展开大图',
      style: { display: 'none' },
      onclick: () => {
        isMini = false
        userPinnedMini = false
        if (isDetached) {
          onExpandRequest?.(originTab)
        } else {
          applyCardLayout()
          inlineSlot?.scrollIntoView({ behavior: 'smooth', block: 'start' })
        }
      },
    }, icon('maximize', 15))

    miniBtn = el('button', {
      className: 'vdl-icon-btn',
      type: 'button',
      title: '右下角小窗播放',
      onclick: () => setMini(true, true),
    }, icon('pip', 15))

    const closeBtn = el('button', {
      className: 'vdl-icon-btn',
      type: 'button',
      title: '关闭播放器',
      onclick: close,
    }, icon('x', 16))

    const videoWrap = el('div', { className: 'vdl-player-stage' })
    collectionBox = el('div', { className: 'vdl-collection-box vdl-hide-mini', style: { display: 'none' } })
    const head = el(
      'div',
      { className: 'vdl-player-head' },
      el(
        'div',
        {
          className: 'vdl-task-body',
          style: { cursor: 'pointer' },
          onclick: () => {
            if (!isMini) return
            isMini = false
            userPinnedMini = false
            if (isDetached) onExpandRequest?.(originTab)
            else applyCardLayout()
          },
        },
        el('div', { className: 'vdl-probe-title vdl-player-title', textContent: title }),
        subtitle && el('div', { className: 'vdl-meta-line vdl-player-sub', textContent: subtitle }),
      ),
      el('div', { className: 'vdl-actions vdl-player-actions' }, ...extraActions, miniBtn, expandBtn, closeBtn),
    )

    const card = el('div', { className: 'vdl-player-card' }, head, videoWrap, collectionBox)
    return { card, videoWrap }
  }

  const mountCard = (card, { preserveMini = false } = {}) => {
    const prevMini = isMini
    const prevDetached = isDetached
    if (cardEl) cardEl.remove()
    cardEl = card
    isMini = preserveMini ? prevMini : false
    if (preserveMini && prevDetached && globalFloatHost) {
      isDetached = true
      globalFloatHost.append(cardEl)
      applyCardLayout()
    } else if (inlineSlot && !prevDetached) {
      isDetached = false
      inlineSlot.replaceChildren(cardEl)
      removeGlobalHost()
      applyCardLayout()
      if (!preserveMini) inlineSlot.scrollIntoView({ behavior: 'smooth', block: 'start' })
    } else {
      detachToGlobalFloat()
    }
    renderCollectionPanel()
  }

  const handleVideoEnded = () => {
    if (autoNext && activeCollection && activeEpIndex >= 0 && activeEpIndex + 1 < activeCollection.items.length) {
      void playEpisodeAt(activeEpIndex + 1)
    }
  }

  const playLocalTask = (task, currentTab = '') => {
    if (!task) return
    stopMedia()
    audioEngine.pauseForExternal()
    activeKey = `local:${task.id}`
    originTab = currentTab || originTab || 'library'
    activeCollection = null
    activeEpIndex = -1
    selectedEpSet.clear()

    const streamURL = streamProxyUrl(`/api/tasks/${task.id}/stream`)
    const { card, videoWrap } = buildShell({
      title: task.title,
      subtitle: ['本地媒体库', task.uploader, fmtDur(task.duration)].filter(Boolean).join(' · '),
    })

    const mediaEl =
      task.media_kind === 'audio'
        ? el('audio', { className: 'vdl-audio', controls: true, autoplay: true, src: streamURL })
        : el('video', { className: 'vdl-video', controls: true, autoplay: true, playsInline: true, src: streamURL })

    mediaEl.addEventListener('play', () => audioEngine.pauseForExternal())
    videoEl = mediaEl
    cleanupMedia = () => {
      mediaEl.pause()
      mediaEl.removeAttribute('src')
    }
    videoWrap.replaceChildren(mediaEl)
    mountCard(card)
  }

  const mountSyncedPlayer = (videoWrap, videoURL, audioURL) => {
    const vEl = el('video', {
      className: 'vdl-video',
      controls: true,
      autoplay: true,
      playsInline: true,
      src: videoURL,
    })
    vEl.addEventListener('play', () => audioEngine.pauseForExternal())
    vEl.addEventListener('ended', handleVideoEnded)
    videoEl = vEl

    if (!audioURL) {
      cleanupMedia = () => {
        vEl.pause()
        vEl.removeAttribute('src')
      }
      videoWrap.replaceChildren(vEl)
      applyCardLayout()
      return
    }

    // Companion hidden audio element synchronized with video-only DASH stream.
    const aEl = el('audio', { preload: 'auto', src: audioURL, style: { display: 'none' } })
    aEl.volume = vEl.volume
    aEl.muted = vEl.muted
    audioEl = aEl

    const syncAudioPlay = () => {
      audioEngine.pauseForExternal()
      if (Math.abs((aEl.currentTime || 0) - (vEl.currentTime || 0)) > 0.2) {
        try { aEl.currentTime = vEl.currentTime } catch {}
      }
      aEl.playbackRate = vEl.playbackRate || 1
      aEl.play().catch(() => {})
    }

    vEl.addEventListener('play', syncAudioPlay)
    vEl.addEventListener('playing', () => {
      if (!vEl.paused) syncAudioPlay()
    })
    vEl.addEventListener('pause', () => aEl.pause())
    vEl.addEventListener('waiting', () => aEl.pause())
    vEl.addEventListener('ended', () => aEl.pause())
    vEl.addEventListener('seeking', () => {
      try { aEl.currentTime = vEl.currentTime } catch {}
    })
    vEl.addEventListener('seeked', () => {
      try { aEl.currentTime = vEl.currentTime } catch {}
      if (!vEl.paused) aEl.play().catch(() => {})
    })
    vEl.addEventListener('volumechange', () => {
      aEl.volume = vEl.volume
      aEl.muted = vEl.muted
    })
    vEl.addEventListener('ratechange', () => {
      aEl.playbackRate = vEl.playbackRate || 1
    })
    vEl.addEventListener('timeupdate', () => {
      if (!vEl.paused && !aEl.paused && Math.abs((aEl.currentTime || 0) - (vEl.currentTime || 0)) > 0.35) {
        try { aEl.currentTime = vEl.currentTime } catch {}
      }
    })

    cleanupMedia = () => {
      vEl.pause()
      vEl.removeAttribute('src')
      aEl.pause()
      aEl.removeAttribute('src')
    }
    videoWrap.replaceChildren(vEl, aEl)
    applyCardLayout()
  }

  const playItem = async (item, currentTab = '', { keepCollection = false } = {}) => {
    if (!item) return
    if (abortCtl) abortCtl.abort()
    abortCtl = new AbortController()
    stopMedia()
    audioEngine.pauseForExternal()
    activeKey = item.id
    originTab = currentTab || originTab || 'feed'
    pendingCacheTaskId = null

    if (!keepCollection) {
      activeCollection = null
      activeEpIndex = -1
      selectedEpSet.clear()
    }

    const statusEl = el('div', { className: 'vdl-empty', textContent: '正在解析在线视频流…' })
    const favBtn = el('button', {
      className: `vdl-icon-btn vdl-hide-mini ${isFavorited?.(item.id) ? 'is-fav' : ''}`,
      type: 'button',
      title: isFavorited?.(item.id) ? '取消收藏' : '红心收藏',
      onclick: async () => {
        await onToggleFavorite?.(item)
        const nowFav = !!isFavorited?.(item.id)
        favBtn.classList.toggle('is-fav', nowFav)
        favBtn.title = nowFav ? '取消收藏' : '红心收藏'
        favBtn.replaceChildren(icon(nowFav ? 'heartFilled' : 'heart', 15))
      },
    }, icon(isFavorited?.(item.id) ? 'heartFilled' : 'heart', 15))
    const collectBtn = el('button', {
      className: 'vdl-icon-btn vdl-hide-mini',
      type: 'button',
      title: '收藏到合集',
      onclick: () => onCollectItem?.(item),
    }, icon('listPlus', 15))
    const extraActions = [
      favBtn,
      collectBtn,
      item.web_url && item.source_id !== 'local' && el(
        'button',
        {
          className: 'db-btn db-btn-primary vdl-btn-sm vdl-hide-mini',
          type: 'button',
          onclick: () => onDownloadItem?.(item),
        },
        icon('download', 14),
        '下载',
      ),
      item.web_url && item.source_id !== 'local' && el(
        'button',
        {
          className: 'db-btn vdl-btn-sm vdl-hide-mini',
          type: 'button',
          onclick: async () => {
            statusEl.textContent = '已加入高清缓存队列，完成后将自动切换本地高清播放…'
            const t = await onCacheAndPlay?.(item)
            if (t?.id) pendingCacheTaskId = t.id
          },
        },
        icon('zap', 14),
        '高清缓存',
      ),
      item.web_url && item.source_id !== 'local' && el('button', {
        className: 'vdl-icon-btn vdl-hide-mini',
        type: 'button',
        title: '选择清晰度与字幕',
        onclick: () => onProbeUrl?.(item.web_url),
      }, icon('sliders', 15)),
      item.web_url && el('a', {
        className: 'vdl-icon-btn vdl-hide-mini',
        href: item.web_url,
        target: '_blank',
        rel: 'noreferrer',
        title: '在原站打开',
      }, icon('external', 15)),
    ].filter(Boolean)

    const { card, videoWrap } = buildShell({
      title: item.title,
      subtitle: [item.source_name, item.artist, fmtDur(item.duration), fmtViews(item.view_count)].filter(Boolean).join(' · '),
      extraActions,
    })
    videoWrap.replaceChildren(statusEl)
    mountCard(card, { preserveMini: keepCollection })

    if (!keepCollection) {
      void probeCollectionForItem(item)
    }

    try {
      const res = await api('media/resolve', {
        method: 'POST',
        signal: abortCtl.signal,
        body: JSON.stringify({ item, prefer: 'video', fallback: false }),
      })
      if (activeKey !== item.id) return
      mountSyncedPlayer(
        videoWrap,
        streamProxyUrl(res.stream_url),
        res.audio_stream_url ? streamProxyUrl(res.audio_stream_url) : '',
      )
    } catch (err) {
      if (err?.name === 'AbortError') return
      videoWrap.replaceChildren(
        el('div', { className: 'vdl-err-box', textContent: `在线秒开解析失败：${err.message}。建议使用上方「下载」或「高清缓存」。` }),
      )
    }
  }

  const playCollection = async (collection, startIndex = 0, currentTab = '') => {
    if (!collection?.items?.length) return
    activeCollection = collection
    const idx = Math.max(0, Math.min(startIndex, collection.items.length - 1))
    activeEpIndex = idx
    selectedEpSet = new Set(collection.items.map((_, i) => i))
    await playItem(collection.items[idx], currentTab, { keepCollection: true })
  }

  const onTaskCompleted = (task) => {
    if (pendingCacheTaskId && task?.id === pendingCacheTaskId && task.file_exists) {
      pendingCacheTaskId = null
      playLocalTask(task, originTab)
    }
  }

  return {
    playItem,
    playCollection,
    playLocalTask,
    mountInline,
    detachToGlobalFloat,
    onTabChange,
    setMini,
    onTaskCompleted,
    close,
  }
}
