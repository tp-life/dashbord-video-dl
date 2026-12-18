// Floating glassmorphic mini-player bar with synchronized lyric line,
// custom progress slider, expandable queue drawer, and clickable LRC lyrics drawer.

import { el, fmtDur } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

const MODE_META = {
  loop: { label: '列表循环', icon: 'repeat' },
  order: { label: '顺序播放', icon: 'order' },
  single: { label: '单曲循环', icon: 'repeatOne' },
  shuffle: { label: '随机播放', icon: 'shuffle' },
}

export function createMiniBar({ audioEngine, thumbUrl, isFavorited, onToggleFavorite, onAddToPlaylist, onDownloadTrack }) {
  let openDrawer = null // null | 'queue' | 'lyrics'
  let lastState = audioEngine.getState()
  let lastTrackId = ''
  let lastLyricIdx = -1
  let lastPlayState = ''

  const root = el('div', { className: 'vdl-minibar-wrap' })
  const drawer = el('div', { className: 'vdl-drawer', style: { display: 'none' } })
  const bar = el('div', { className: 'vdl-minibar' })
  root.append(drawer, bar)

  const renderDrawer = (st) => {
    if (!openDrawer) {
      drawer.style.display = 'none'
      return
    }
    drawer.style.display = 'flex'

    if (openDrawer === 'queue') {
      const head = el(
        'div',
        { className: 'vdl-drawer-head' },
        el('strong', { textContent: `播放队列 (${st.queue.length})${st.radio ? ' · 随心听电台' : ''}` }),
        el(
          'div',
          { className: 'vdl-actions' },
          st.queue.length > 0 && el('button', {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            textContent: '清空',
            onclick: () => audioEngine.clearQueue(),
          }),
          el('button', {
            className: 'vdl-icon-btn',
            type: 'button',
            title: '收起',
            onclick: () => { openDrawer = null; renderDrawer(lastState); syncActiveButtons() },
          }, icon('x', 15)),
        ),
      )
      const list = el(
        'div',
        { className: 'vdl-drawer-body' },
        ...(st.queue.length
          ? st.queue.map((item, idx) =>
              el(
                'div',
                { className: `vdl-queue-row ${idx === st.index ? 'active' : ''}` },
                el(
                  'div',
                  {
                    className: 'vdl-queue-info',
                    onclick: () => audioEngine.playTrack(item),
                  },
                  el('span', { className: 'vdl-queue-title', textContent: item.title }),
                  el('span', { className: 'vdl-meta-line', textContent: [item.artist, item.source_name, fmtDur(item.duration)].filter(Boolean).join(' · ') }),
                ),
                el('button', {
                  className: 'vdl-icon-btn',
                  type: 'button',
                  title: '移出队列',
                  onclick: (e) => { e.stopPropagation(); audioEngine.removeFromQueue(idx) },
                }, icon('x', 14)),
              ),
            )
          : [el('div', { className: 'vdl-empty', textContent: '播放队列为空，点击「随心听」或搜索点歌开始播放' })]),
      )
      drawer.replaceChildren(head, list)
      return
    }

    if (openDrawer === 'lyrics') {
      const head = el(
        'div',
        { className: 'vdl-drawer-head' },
        el('strong', { textContent: st.current ? `歌词 · ${st.current.title}` : '歌词' }),
        el(
          'div',
          { className: 'vdl-actions' },
          st.lyricsSource && el('span', { className: 'vdl-meta-line', textContent: `来源：${st.lyricsSource}` }),
          el('button', {
            className: 'vdl-icon-btn',
            type: 'button',
            title: '收起',
            onclick: () => { openDrawer = null; renderDrawer(lastState); syncActiveButtons() },
          }, icon('x', 15)),
        ),
      )
      const body = el(
        'div',
        { className: 'vdl-drawer-body vdl-lrc-box' },
        ...(st.lyrics.length
          ? st.lyrics.map((line, i) =>
              el('div', {
                className: `vdl-lrc-line ${i === st.lyricIndex ? 'active' : ''}`,
                dataset: { lrcIdx: String(i) },
                textContent: line.text,
                onclick: () => audioEngine.seekTo(line.time),
              }),
            )
          : [el('div', { className: 'vdl-empty', textContent: st.current ? '暂无同步歌词' : '尚未播放曲目' })]),
      )
      drawer.replaceChildren(head, body)
      const activeEl = body.querySelector('.vdl-lrc-line.active')
      if (activeEl) {
        activeEl.scrollIntoView({ block: 'center', behavior: 'smooth' })
      }
    }
  }

  // Static bar controls updated incrementally on timeupdate.
  const coverImg = el('img', { className: 'vdl-mini-cover', alt: '', style: { display: 'none' } })
  const coverFallback = el('div', { className: 'vdl-mini-cover vdl-cover-placeholder' }, icon('music', 18))
  const titleEl = el('div', { className: 'vdl-mini-title', textContent: '未播放音乐' })
  const subEl = el('div', { className: 'vdl-mini-sub', textContent: '点击随心听或搜索点歌开始播放' })
  const noticeEl = el('div', { className: 'vdl-mini-notice' })

  const modeBtn = el('button', { className: 'vdl-icon-btn', type: 'button', title: '列表循环', onclick: () => audioEngine.cycleMode() }, icon('repeat', 15))
  const prevBtn = el('button', { className: 'vdl-icon-btn', type: 'button', title: '上一首', onclick: () => void audioEngine.prev() }, icon('prev', 16))
  const playBtn = el('button', { className: 'vdl-play-circle', type: 'button', title: '播放 / 暂停', onclick: () => audioEngine.togglePlay() }, icon('play', 16))
  const nextBtn = el('button', { className: 'vdl-icon-btn', type: 'button', title: '下一首', onclick: () => void audioEngine.next(false) }, icon('next', 16))
  const radioBtn = el('button', { className: 'vdl-icon-btn', type: 'button', title: '随心听电台', onclick: () => void audioEngine.startRadio({ mode: 'all' }) }, icon('radio', 16))

  const timeCur = el('span', { textContent: '0:00' })
  const seekRange = el('input', {
    className: 'vdl-range vdl-seek',
    type: 'range',
    min: '0',
    max: '100',
    value: '0',
  })
  let seeking = false
  const updateSeekPct = (val, max) => {
    const pct = max > 0 ? Math.min(100, Math.max(0, (val / max) * 100)) : 0
    seekRange.style.setProperty('--pct', `${pct}%`)
  }
  seekRange.oninput = () => {
    seeking = true
    updateSeekPct(Number(seekRange.value) || 0, Number(seekRange.max) || 1)
  }
  seekRange.onchange = () => {
    seeking = false
    audioEngine.seekTo(Number(seekRange.value) || 0)
  }
  const timeTot = el('span', { textContent: '0:00' })

  const favBtn = el('button', {
    className: 'vdl-icon-btn',
    type: 'button',
    title: '收藏 / 取消收藏',
    onclick: () => lastState.current && onToggleFavorite?.(lastState.current),
  }, icon('heart', 15))
  const plBtn = el('button', {
    className: 'vdl-icon-btn',
    type: 'button',
    title: '加入歌单',
    onclick: () => lastState.current && onAddToPlaylist?.(lastState.current),
  }, icon('listPlus', 16))
  const dlBtn = el('button', {
    className: 'vdl-icon-btn',
    type: 'button',
    title: '下载到本地',
    onclick: () => lastState.current && onDownloadTrack?.(lastState.current),
  }, icon('download', 15))
  const lrcBtn = el('button', {
    className: 'vdl-icon-btn',
    type: 'button',
    title: '同步歌词',
    onclick: () => {
      openDrawer = openDrawer === 'lyrics' ? null : 'lyrics'
      renderDrawer(lastState)
      syncActiveButtons()
    },
  }, icon('lyrics', 16))
  const queueBtn = el('button', {
    className: 'vdl-icon-btn',
    type: 'button',
    title: '播放队列',
    onclick: () => {
      openDrawer = openDrawer === 'queue' ? null : 'queue'
      renderDrawer(lastState)
      syncActiveButtons()
    },
  }, icon('queue', 16))

  const volRange = el('input', {
    className: 'vdl-range vdl-vol',
    type: 'range',
    min: '0',
    max: '1',
    step: '0.05',
    value: String(lastState.volume),
    title: '音量',
    oninput: () => {
      const v = Number(volRange.value)
      volRange.style.setProperty('--pct', `${Math.round(v * 100)}%`)
      audioEngine.setVolume(v)
    },
  })
  volRange.style.setProperty('--pct', `${Math.round(lastState.volume * 100)}%`)

  const syncActiveButtons = () => {
    lrcBtn.classList.toggle('is-active', openDrawer === 'lyrics')
    queueBtn.classList.toggle('is-active', openDrawer === 'queue')
  }

  bar.append(
    el(
      'div',
      { className: 'vdl-mini-left' },
      coverImg,
      coverFallback,
      el('div', { className: 'vdl-mini-info' }, titleEl, subEl, noticeEl),
    ),
    el(
      'div',
      { className: 'vdl-mini-center' },
      el('div', { className: 'vdl-transport' }, modeBtn, prevBtn, playBtn, nextBtn, radioBtn),
      el('div', { className: 'vdl-seek-row' }, timeCur, seekRange, timeTot),
    ),
    el(
      'div',
      { className: 'vdl-mini-right' },
      favBtn,
      plBtn,
      dlBtn,
      lrcBtn,
      queueBtn,
      el('div', { className: 'vdl-vol-wrap' }, icon('volume', 15), volRange),
    ),
  )

  const sync = (st) => {
    lastState = st
    const cur = st.current
    if (cur) {
      if (cur.cover) {
        coverImg.src = thumbUrl(cur.cover)
        coverImg.style.display = 'block'
        coverFallback.style.display = 'none'
      } else {
        coverImg.style.display = 'none'
        coverFallback.style.display = 'flex'
      }
      titleEl.textContent = cur.title || '未知曲目'
      const activeLrc = st.lyricIndex >= 0 && st.lyrics[st.lyricIndex] ? st.lyrics[st.lyricIndex].text : ''
      subEl.textContent = activeLrc || [cur.artist, st.resolvedSource || cur.source_name].filter(Boolean).join(' · ')
      const fav = !!isFavorited?.(cur.id)
      favBtn.classList.toggle('is-fav', fav)
      favBtn.replaceChildren(icon(fav ? 'heartFilled' : 'heart', 15))
      dlBtn.style.display = cur.web_url && cur.source_id !== 'local' ? 'inline-flex' : 'none'
    } else {
      coverImg.style.display = 'none'
      coverFallback.style.display = 'flex'
      titleEl.textContent = '未播放音乐'
      subEl.textContent = '点击随心听或搜索点歌开始播放'
      favBtn.classList.remove('is-fav')
      favBtn.replaceChildren(icon('heart', 15))
      dlBtn.style.display = 'none'
    }

    if (st.error) {
      noticeEl.textContent = st.error
      noticeEl.className = 'vdl-mini-notice vdl-status-text err'
    } else if (st.notice) {
      noticeEl.textContent = st.notice
      noticeEl.className = 'vdl-mini-notice vdl-status-text warn'
    } else {
      noticeEl.textContent = ''
      noticeEl.className = 'vdl-mini-notice'
    }

    const playKey = st.loading ? 'loading' : st.playing ? 'playing' : 'paused'
    if (playKey !== lastPlayState) {
      lastPlayState = playKey
      playBtn.replaceChildren(
        st.loading ? icon('loader', 16, 'vdl-spin') : icon(st.playing ? 'pause' : 'play', 16),
      )
    }

    const m = MODE_META[st.mode] || MODE_META.loop
    modeBtn.title = m.label
    modeBtn.replaceChildren(icon(m.icon, 15))
    radioBtn.classList.toggle('is-active', !!st.radio)
    queueBtn.title = `播放队列 (${st.queue.length})`

    const dur = st.duration || 0
    timeCur.textContent = fmtDur(st.currentTime) || '0:00'
    timeTot.textContent = fmtDur(dur) || '0:00'
    if (!seeking) {
      const maxVal = Math.max(1, Math.floor(dur))
      const curVal = Math.floor(st.currentTime || 0)
      seekRange.max = String(maxVal)
      seekRange.value = String(curVal)
      updateSeekPct(curVal, maxVal)
    }

    if (openDrawer === 'queue') {
      if (cur?.id !== lastTrackId || drawer.childNodes.length === 0) {
        renderDrawer(st)
      }
    } else if (openDrawer === 'lyrics') {
      if (cur?.id !== lastTrackId || st.lyricIndex !== lastLyricIdx) {
        renderDrawer(st)
      }
    }
    lastTrackId = cur?.id || ''
    lastLyricIdx = st.lyricIndex
  }

  const unsub = audioEngine.subscribe(sync)

  return {
    node: root,
    refresh: () => sync(audioEngine.getState()),
    destroy: () => unsub(),
  }
}
