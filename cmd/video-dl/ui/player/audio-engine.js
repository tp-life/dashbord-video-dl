// Global singleton music engine with cross-source fallback, radio refill,
// synchronized LRC lyrics, MediaSession, and 3-layer cross-module audio exclusion.

import { parseLrc, findActiveLrcIndex } from '../lib/lrc.js'

const MODES = ['loop', 'order', 'single', 'shuffle']

export function createAudioEngine({ api, streamProxyUrl, thumbUrl, onLibraryChanged }) {
  const audio = new Audio()
  audio.preload = 'auto'

  const state = {
    queue: [],
    index: -1,
    current: null,
    playing: false,
    loading: false,
    currentTime: 0,
    duration: 0,
    volume: 0.85,
    mode: 'loop', // loop | order | single | shuffle
    radio: null,  // { mode, source, artist } | null
    notice: '',
    error: '',
    pausedByExternal: false,
    resolvedSource: '',
    lyrics: [],
    lyricsSource: '',
    lyricIndex: -1,
    consecutiveFailures: 0,
  }
  audio.volume = state.volume

  const listeners = new Set()
  const emit = () => listeners.forEach((fn) => { try { fn(getState()) } catch {} })
  const getState = () => ({ ...state, queue: [...state.queue] })

  let resolveAbort = null
  let lyricAbort = null
  let refillingRadio = false

  // ================================================================ Cross-module exclusion
  const pauseForExternal = () => {
    if (!audio.paused) {
      audio.pause()
      state.playing = false
      state.pausedByExternal = true
      state.notice = '已为其他媒体暂停'
      emit()
    }
  }

  const onGlobalPlayCapture = (e) => {
    const target = e?.target
    if (target && target !== audio && target instanceof HTMLMediaElement) {
      pauseForExternal()
    }
  }

  window.addEventListener('play', onGlobalPlayCapture, true)
  document.addEventListener('play', onGlobalPlayCapture, true)

  // Layer 2: prototype-level lightweight wrapper for Shadow DOM media elements
  // whose native `play` event is non-composed and doesn't reach window/document.
  const origProtoPlay = HTMLMediaElement.prototype.play
  const wrappedProtoPlay = function (...args) {
    if (this !== audio) {
      pauseForExternal()
    }
    return origProtoPlay.apply(this, args)
  }
  try {
    HTMLMediaElement.prototype.play = wrappedProtoPlay
  } catch {}

  // ================================================================ Audio DOM events
  audio.addEventListener('play', () => {
    state.playing = true
    state.pausedByExternal = false
    emit()
  })
  audio.addEventListener('pause', () => {
    state.playing = false
    emit()
  })
  audio.addEventListener('timeupdate', () => {
    state.currentTime = audio.currentTime || 0
    if (Number.isFinite(audio.duration) && audio.duration > 0) {
      state.duration = audio.duration
    }
    const nextIdx = findActiveLrcIndex(state.lyrics, state.currentTime)
    if (nextIdx !== state.lyricIndex) {
      state.lyricIndex = nextIdx
    }
    emit()
  })
  audio.addEventListener('loadedmetadata', () => {
    if (Number.isFinite(audio.duration) && audio.duration > 0) {
      state.duration = audio.duration
      emit()
    }
  })
  audio.addEventListener('ended', () => {
    if (state.mode === 'single') {
      audio.currentTime = 0
      audio.play().catch(() => {})
      return
    }
    void next(true)
  })
  audio.addEventListener('error', () => {
    if (!state.current || state.loading) return
    state.error = '音频播放中断，尝试切换下一首'
    state.consecutiveFailures++
    emit()
    if (state.consecutiveFailures < 3 && state.queue.length > 1) {
      setTimeout(() => void next(true), 800)
    } else if (state.consecutiveFailures >= 3) {
      state.error = '连续 3 首播放失败，已停止自动跳曲'
      state.playing = false
      emit()
    }
  })

  // ================================================================ MediaSession
  const syncMediaSession = (item) => {
    if (!('mediaSession' in navigator) || !item) return
    try {
      const artwork = item.cover ? [{ src: thumbUrl(item.cover), sizes: '300x300', type: 'image/jpeg' }] : []
      navigator.mediaSession.metadata = new MediaMetadata({
        title: item.title || '未知曲目',
        artist: item.artist || item.source_name || '',
        album: item.album || '',
        artwork,
      })
      navigator.mediaSession.setActionHandler('play', () => togglePlay())
      navigator.mediaSession.setActionHandler('pause', () => togglePlay())
      navigator.mediaSession.setActionHandler('previoustrack', () => void prev())
      navigator.mediaSession.setActionHandler('nexttrack', () => void next(false))
    } catch {}
  }

  // ================================================================ Core Playback
  const fetchLyricsFor = async (item) => {
    if (lyricAbort) lyricAbort.abort()
    lyricAbort = new AbortController()
    state.lyrics = []
    state.lyricsSource = ''
    state.lyricIndex = -1
    emit()
    try {
      const qs = new URLSearchParams({
        source_id: item.source_id || '',
        id: item.id || '',
        title: item.title || '',
        artist: item.artist || '',
      })
      const res = await api(`music/lyrics?${qs.toString()}`, { signal: lyricAbort.signal })
      if (state.current?.id === item.id) {
        state.lyrics = parseLrc(res.lrc || '')
        state.lyricsSource = res.source_name || ''
        state.lyricIndex = findActiveLrcIndex(state.lyrics, state.currentTime)
        emit()
      }
    } catch {}
  }

  const maybeRefillRadio = async () => {
    if (!state.radio || refillingRadio) return
    const remaining = state.queue.length - 1 - state.index
    if (remaining > 2) return
    refillingRadio = true
    try {
      const exclude = state.queue.slice(-40).map((it) => it.id).join(',')
      const qs = new URLSearchParams({
        mode: state.radio.mode || 'all',
        source: state.radio.source || '',
        artist: state.radio.artist || '',
        exclude_ids: exclude,
        limit: '12',
      })
      const res = await api(`music/radio?${qs.toString()}`)
      const existing = new Set(state.queue.map((it) => it.id))
      const fresh = (res.items || []).filter((it) => !existing.has(it.id))
      if (fresh.length) {
        state.queue.push(...fresh)
        emit()
      }
    } catch {} finally {
      refillingRadio = false
    }
  }

  const loadAndPlayIndex = async (idx) => {
    if (idx < 0 || idx >= state.queue.length) return
    if (resolveAbort) resolveAbort.abort()
    resolveAbort = new AbortController()

    const item = state.queue[idx]
    state.index = idx
    state.current = item
    state.loading = true
    state.error = ''
    state.notice = ''
    state.currentTime = 0
    state.duration = item.duration || 0
    state.pausedByExternal = false
    emit()

    void fetchLyricsFor(item)
    void maybeRefillRadio()

    try {
      const res = await api('media/resolve', {
        method: 'POST',
        signal: resolveAbort.signal,
        body: JSON.stringify({ item, prefer: 'audio', fallback: true }),
      })
      if (state.current?.id !== item.id) return

      state.resolvedSource = res.resolved_source || item.source_name || ''
      if (res.fallback_used) {
        state.notice = `已自动切换至 ${state.resolvedSource} 音源`
      }
      audio.src = streamProxyUrl(res.stream_url)
      audio.load()
      await audio.play()
      state.loading = false
      state.playing = true
      state.consecutiveFailures = 0
      syncMediaSession(item)
      emit()

      // Record history in background
      api('music/history', { method: 'POST', body: JSON.stringify(item) })
        .then(() => onLibraryChanged?.())
        .catch(() => {})
    } catch (err) {
      if (err?.name === 'AbortError') return
      state.loading = false
      state.playing = false
      state.error = err?.message || '解析音源失败'
      state.consecutiveFailures++
      emit()
      if (state.consecutiveFailures < 3 && state.queue.length > 1) {
        setTimeout(() => void next(true), 900)
      } else if (state.consecutiveFailures >= 3) {
        state.error = `连续 3 首解析失败（${err?.message || '无可用源'}），已停止自动跳曲`
        emit()
      }
    }
  }

  const playTrack = (item, list = null) => {
    if (!item) return
    state.consecutiveFailures = 0
    if (Array.isArray(list) && list.length) {
      state.radio = null
      state.queue = [...list]
      const idx = state.queue.findIndex((x) => x.id === item.id)
      void loadAndPlayIndex(idx >= 0 ? idx : 0)
      return
    }
    const existingIdx = state.queue.findIndex((x) => x.id === item.id)
    if (existingIdx >= 0) {
      void loadAndPlayIndex(existingIdx)
      return
    }
    const insertAt = state.index >= 0 ? state.index + 1 : 0
    state.queue.splice(insertAt, 0, item)
    void loadAndPlayIndex(insertAt)
  }

  const enqueueNext = (item) => {
    if (!item) return
    const existingIdx = state.queue.findIndex((x) => x.id === item.id)
    if (existingIdx >= 0) {
      state.queue.splice(existingIdx, 1)
      if (existingIdx < state.index) state.index--
    }
    const pos = state.index >= 0 ? state.index + 1 : 0
    state.queue.splice(pos, 0, item)
    if (!state.current) {
      void loadAndPlayIndex(0)
    } else {
      state.notice = `已插播：${item.title}`
      emit()
    }
  }

  const startRadio = async ({ mode = 'all', source = '', artist = '' } = {}) => {
    state.loading = true
    state.error = ''
    state.notice = artist ? `正在开启「${artist}」电台…` : '正在开启随心听…'
    emit()
    try {
      const qs = new URLSearchParams({ mode, source, artist, limit: '15' })
      const res = await api(`music/radio?${qs.toString()}`)
      const items = res.items || []
      if (!items.length) {
        throw new Error('未获取到可播曲目，请检查已启用的音乐数据源')
      }
      state.radio = { mode, source, artist }
      state.queue = items
      state.consecutiveFailures = 0
      await loadAndPlayIndex(0)
    } catch (err) {
      state.loading = false
      state.error = err.message
      emit()
    }
  }

  const playArtist = async (name, { shuffle = false, source = '', artistId = '' } = {}) => {
    const q = String(name || '').trim()
    if (!q) return
    state.loading = true
    state.error = ''
    state.notice = `正在加载歌手「${q}」歌曲…`
    emit()
    try {
      const qs = new URLSearchParams({ name: q, artist_id: artistId, source, limit: '25' })
      const res = await api(`music/artist?${qs.toString()}`)
      const items = [...(res.items || [])]
      if (!items.length) throw new Error(`未找到歌手「${q}」的可播歌曲`)
      if (shuffle) {
        for (let i = items.length - 1; i > 0; i--) {
          const j = Math.floor(Math.random() * (i + 1))
          ;[items[i], items[j]] = [items[j], items[i]]
        }
      }
      state.radio = shuffle ? { mode: 'artist', source, artist: q } : null
      state.queue = items
      state.consecutiveFailures = 0
      await loadAndPlayIndex(0)
    } catch (err) {
      state.loading = false
      state.error = err.message
      emit()
    }
  }

  const togglePlay = () => {
    if (!state.current) {
      if (state.queue.length) void loadAndPlayIndex(0)
      else void startRadio({ mode: 'all' })
      return
    }
    if (audio.paused) {
      state.pausedByExternal = false
      audio.play().catch((e) => {
        state.error = e.message
        emit()
      })
    } else {
      audio.pause()
    }
  }

  const next = async (fromAuto = false) => {
    if (!state.queue.length) return
    if (!fromAuto) state.consecutiveFailures = 0
    if (state.mode === 'shuffle' && state.queue.length > 1) {
      let nextIdx = state.index
      while (nextIdx === state.index) {
        nextIdx = Math.floor(Math.random() * state.queue.length)
      }
      await loadAndPlayIndex(nextIdx)
      return
    }
    let nextIdx = state.index + 1
    if (nextIdx >= state.queue.length) {
      if (state.mode === 'order' && fromAuto && !state.radio) {
        state.playing = false
        emit()
        return
      }
      nextIdx = 0
    }
    await loadAndPlayIndex(nextIdx)
  }

  const prev = async () => {
    if (!state.queue.length) return
    state.consecutiveFailures = 0
    if (audio.currentTime > 3) {
      audio.currentTime = 0
      return
    }
    const prevIdx = state.index > 0 ? state.index - 1 : state.queue.length - 1
    await loadAndPlayIndex(prevIdx)
  }

  const seekTo = (sec) => {
    if (!Number.isFinite(sec)) return
    audio.currentTime = Math.max(0, Math.min(sec, state.duration || sec))
    state.currentTime = audio.currentTime
    emit()
  }

  const setVolume = (v) => {
    const vol = Math.max(0, Math.min(1, Number(v) || 0))
    audio.volume = vol
    state.volume = vol
    emit()
  }

  const cycleMode = () => {
    const idx = (MODES.indexOf(state.mode) + 1) % MODES.length
    state.mode = MODES[idx]
    emit()
  }

  const removeFromQueue = (idx) => {
    if (idx < 0 || idx >= state.queue.length) return
    const removingCurrent = idx === state.index
    state.queue.splice(idx, 1)
    if (idx < state.index) state.index--
    if (removingCurrent) {
      if (state.queue.length) {
        void loadAndPlayIndex(Math.min(idx, state.queue.length - 1))
      } else {
        audio.pause()
        audio.removeAttribute('src')
        state.current = null
        state.index = -1
        state.playing = false
        emit()
      }
    } else {
      emit()
    }
  }

  const clearQueue = () => {
    audio.pause()
    audio.removeAttribute('src')
    state.queue = []
    state.index = -1
    state.current = null
    state.playing = false
    state.radio = null
    state.lyrics = []
    emit()
  }

  const subscribe = (fn) => {
    listeners.add(fn)
    fn(getState())
    return () => listeners.delete(fn)
  }

  const destroy = () => {
    if (resolveAbort) resolveAbort.abort()
    if (lyricAbort) lyricAbort.abort()
    audio.pause()
    audio.removeAttribute('src')
    window.removeEventListener('play', onGlobalPlayCapture, true)
    document.removeEventListener('play', onGlobalPlayCapture, true)
    try {
      if (HTMLMediaElement.prototype.play === wrappedProtoPlay) {
        HTMLMediaElement.prototype.play = origProtoPlay
      }
    } catch {}
    if ('mediaSession' in navigator) {
      try {
        navigator.mediaSession.metadata = null
        navigator.mediaSession.setActionHandler('play', null)
        navigator.mediaSession.setActionHandler('pause', null)
        navigator.mediaSession.setActionHandler('previoustrack', null)
        navigator.mediaSession.setActionHandler('nexttrack', null)
      } catch {}
    }
    listeners.clear()
  }

  return {
    getState,
    subscribe,
    playTrack,
    enqueueNext,
    startRadio,
    playArtist,
    togglePlay,
    next,
    prev,
    seekTo,
    setVolume,
    cycleMode,
    removeFromQueue,
    clearQueue,
    pauseForExternal,
    destroy,
  }
}
