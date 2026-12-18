// Music Center view: Unified Song & Artist Search, Radio ("随心听"),
// Favorites, Custom Playlists, and Play History.

import { el, fmtDur } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

export function createMusicView({
  api,
  thumbUrl,
  audioEngine,
  getSources,
  getMusicLibrary,
  onReloadLibrary,
  onToggleFavorite,
  onAddToPlaylist,
  onDownloadItem,
}) {
  const root = el('div', { className: 'vdl-list' })
  let subTab = 'discover' // discover | favorites | playlists | history
  let selectedPlaylistId = ''

  // Unified music search state (songs + artists in one box)
  let query = ''
  let sourceFilter = ''
  let searchLoading = false
  let trackResults = []
  let artistResults = []
  let searchErrors = []
  let searchAbort = null

  // --- Unified Search Bar inside Music Center ---
  const searchInput = el('input', {
    className: 'vdl-smart-input',
    type: 'text',
    placeholder: '搜索歌曲、歌手或专辑，回车同时匹配单曲与歌手电台…',
  })
  const clearBtn = el('button', {
    className: 'vdl-icon-btn',
    type: 'button',
    title: '清空搜索',
    style: { display: 'none' },
    onclick: () => {
      searchInput.value = ''
      query = ''
      trackResults = []
      artistResults = []
      searchErrors = []
      clearBtn.style.display = 'none'
      render()
    },
  }, icon('x', 15))
  const srcSel = el('select', { className: 'vdl-select', title: '按音乐源筛选' })
  srcSel.onchange = () => {
    sourceFilter = srcSel.value
    if (query) void runMusicSearch(query)
  }
  const searchSubmitBtn = el('button', { className: 'db-btn db-btn-primary vdl-btn-sm', type: 'submit', textContent: '搜索' })

  const searchForm = el(
    'form',
    { className: 'vdl-composer' },
    el(
      'div',
      { className: 'vdl-url-row' },
      el('div', { className: 'vdl-smart-input-wrap' }, el('span', { className: 'vdl-smart-lead' }, icon('search', 17)), searchInput, clearBtn),
      srcSel,
      searchSubmitBtn,
    ),
  )

  searchInput.oninput = () => {
    clearBtn.style.display = searchInput.value.trim() ? 'inline-flex' : 'none'
  }

  searchForm.onsubmit = (e) => {
    e.preventDefault()
    const q = searchInput.value.trim()
    if (!q) {
      query = ''
      trackResults = []
      artistResults = []
      searchErrors = []
      render()
      return
    }
    subTab = 'discover'
    void runMusicSearch(q)
  }

  const runMusicSearch = async (q) => {
    query = String(q || '').trim()
    clearBtn.style.display = query ? 'inline-flex' : 'none'
    if (!query) {
      trackResults = []
      artistResults = []
      searchErrors = []
      render()
      return
    }
    if (searchAbort) searchAbort.abort()
    searchAbort = new AbortController()
    searchLoading = true
    render()

    try {
      const baseQs = { q: query, source: sourceFilter, page: '1' }
      const [musicRes, artistRes] = await Promise.all([
        api(`search?${new URLSearchParams({ ...baseQs, kind: 'music', limit: '24' }).toString()}`, { signal: searchAbort.signal }),
        api(`search?${new URLSearchParams({ ...baseQs, kind: 'artist', limit: '6' }).toString()}`, { signal: searchAbort.signal }).catch(() => ({ items: [], source_errors: [] })),
      ])
      trackResults = (musicRes.items || []).filter((it) => it.kind === 'music')
      const seenArtists = new Set()
      artistResults = (artistRes.items || []).filter((it) => {
        if (it.kind !== 'artist') return false
        const key = `${it.source_id}:${(it.title || '').toLowerCase()}`
        if (seenArtists.has(key)) return false
        seenArtists.add(key)
        return true
      })
      searchErrors = musicRes.source_errors || []
    } catch (err) {
      if (err?.name === 'AbortError') return
      trackResults = []
      artistResults = []
      searchErrors = [{ source_id: 'music', source_name: '音乐搜索', error: err.message }]
    } finally {
      searchLoading = false
      render()
    }
  }

  const tabsBar = el('div', { className: 'vdl-tabs' })
  const body = el('div', { className: 'vdl-list' })
  root.append(searchForm, tabsBar, body)

  const syncSourceSelector = () => {
    const musicSources = (getSources?.() || []).filter(
      (s) => s.enabled && ((s.capabilities || []).includes('music_search') || (s.capabilities || []).includes('music_feed')),
    )
    const prev = sourceFilter
    srcSel.replaceChildren(
      el('option', { value: '', textContent: '全部音乐源' }),
      ...musicSources.map((s) => el('option', { value: s.id, textContent: s.name })),
    )
    srcSel.value = prev
  }

  const renderTrackSurface = (items, extraActionsFor) => {
    const lib = getMusicLibrary?.() || { favorites: [] }
    const playingId = audioEngine.getState().current?.id || ''
    return el(
      'div',
      { className: 'vdl-list-surface' },
      ...items.map((item) => {
        const fav = (lib.favorites || []).some((f) => f.id === item.id)
        const isCurrent = playingId && playingId === item.id
        const extras = extraActionsFor ? extraActionsFor(item) : []
        return el(
          'div',
          { className: `vdl-list-row ${isCurrent ? 'is-playing' : ''}` },
          el(
            'div',
            {
              className: 'vdl-track-main',
              onclick: () => audioEngine.playTrack(item, items),
            },
            item.cover
              ? el('img', { className: 'vdl-cover-xs', src: thumbUrl(item.cover), alt: '', loading: 'lazy' })
              : el('div', { className: 'vdl-cover-xs vdl-cover-placeholder' }, icon('music', 16)),
            el(
              'div',
              { className: 'vdl-task-body' },
              el('div', { className: 'vdl-task-title', textContent: item.title }),
              el(
                'div',
                { className: 'vdl-meta-line' },
                el('span', { textContent: [item.artist, item.album, item.source_name, fmtDur(item.duration)].filter(Boolean).join(' · ') }),
                item.vip_only && el('span', { className: 'vdl-status-text warn', textContent: 'VIP自动回退' }),
              ),
            ),
          ),
          el(
            'div',
            { className: 'vdl-actions' },
            el('button', {
              className: 'vdl-play-circle sm',
              type: 'button',
              title: '播放',
              onclick: () => audioEngine.playTrack(item, items),
            }, icon('play', 14)),
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '插播到下一首',
              onclick: () => audioEngine.enqueueNext(item),
            }, icon('plus', 15)),
            el('button', {
              className: `vdl-icon-btn ${fav ? 'is-fav' : ''}`,
              type: 'button',
              title: fav ? '取消收藏' : '收藏',
              onclick: () => onToggleFavorite?.(item),
            }, icon(fav ? 'heartFilled' : 'heart', 15)),
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '加入歌单',
              onclick: () => onAddToPlaylist?.(item),
            }, icon('listPlus', 15)),
            item.web_url && item.source_id !== 'local' && el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '下载到本地',
              onclick: () => onDownloadItem?.(item),
            }, icon('download', 15)),
            ...extras,
          ),
        )
      }),
    )
  }

  const renderDiscover = () => {
    const musicSources = (getSources?.() || []).filter(
      (s) => s.enabled && ((s.capabilities || []).includes('music_search') || (s.capabilities || []).includes('music_feed')),
    )

    if (query) {
      const nodes = []
      if (searchErrors.length) {
        nodes.push(
          el('div', {
            className: 'vdl-warn-banner',
            textContent: `部分音乐源搜索失败：${searchErrors.map((e) => `${e.source_name}（${e.error}）`).join('；')}`,
          }),
        )
      }
      if (searchLoading) {
        nodes.push(el('div', { className: 'vdl-empty', textContent: `正在跨源搜索歌曲与歌手「${query}」…` }))
        body.replaceChildren(...nodes)
        return
      }

      // Unified Artist Radio Strip: matched artists + direct keyword artist radio shortcut
      const artistCards = artistResults.slice(0, 4).map((a) =>
        el(
          'div',
          { className: 'vdl-artist-card' },
          a.cover
            ? el('img', { className: 'vdl-cover-xs', style: { borderRadius: '999px' }, src: thumbUrl(a.cover), alt: '', loading: 'lazy' })
            : el('div', { className: 'vdl-cover-xs vdl-cover-placeholder', style: { borderRadius: '999px' } }, icon('user', 16)),
          el(
            'div',
            { className: 'vdl-task-body' },
            el('div', { className: 'vdl-task-title', textContent: a.title }),
            el('div', { className: 'vdl-meta-line', textContent: a.source_name }),
          ),
          el(
            'div',
            { className: 'vdl-actions' },
            el('button', {
              className: 'db-btn db-btn-primary vdl-btn-sm',
              type: 'button',
              onclick: () => void audioEngine.playArtist(a.title, { shuffle: false, source: a.source_id, artistId: a.artist_id }),
            }, icon('play', 13), '连播'),
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '随机电台',
              onclick: () => void audioEngine.playArtist(a.title, { shuffle: true, source: a.source_id, artistId: a.artist_id }),
            }, icon('shuffle', 15)),
          ),
        ),
      )

      // Always provide a direct artist-radio shortcut for the typed query if not already matched identically
      const exactMatched = artistResults.some((a) => (a.title || '').toLowerCase() === query.toLowerCase())
      if (!exactMatched) {
        artistCards.push(
          el(
            'div',
            { className: 'vdl-artist-card' },
            el('div', { className: 'vdl-cover-xs vdl-cover-placeholder', style: { borderRadius: '999px' } }, icon('radio', 16)),
            el(
              'div',
              { className: 'vdl-task-body' },
              el('div', { className: 'vdl-task-title', textContent: `「${query}」歌手电台` }),
              el('div', { className: 'vdl-meta-line', textContent: '跨源聚合该歌手热门曲目' }),
            ),
            el(
              'div',
              { className: 'vdl-actions' },
              el('button', {
                className: 'db-btn db-btn-primary vdl-btn-sm',
                type: 'button',
                onclick: () => void audioEngine.playArtist(query, { shuffle: false, source: sourceFilter }),
              }, icon('play', 13), '连播'),
              el('button', {
                className: 'vdl-icon-btn',
                type: 'button',
                title: '随机电台',
                onclick: () => void audioEngine.playArtist(query, { shuffle: true, source: sourceFilter }),
              }, icon('shuffle', 15)),
            ),
          ),
        )
      }

      nodes.push(el('div', { className: 'vdl-artist-strip' }, ...artistCards))

      if (trackResults.length) {
        nodes.push(
          el(
            'div',
            { className: 'vdl-toolbar' },
            el('span', { className: 'vdl-meta-line', textContent: `匹配到 ${trackResults.length} 首曲目` }),
            el(
              'button',
              {
                className: 'db-btn vdl-btn-sm',
                type: 'button',
                onclick: () => audioEngine.playTrack(trackResults[0], trackResults),
              },
              icon('play', 13),
              '播放全部结果',
            ),
          ),
          renderTrackSurface(trackResults),
        )
      } else {
        nodes.push(el('div', { className: 'vdl-empty', textContent: `未找到与「${query}」匹配的歌曲，可尝试点击上方歌手电台或切换音乐源` }))
      }
      body.replaceChildren(...nodes)
      return
    }

    // Default idle state (no active search): clean Radio stage
    const radioSrcSel = el(
      'select',
      { className: 'vdl-select' },
      el('option', { value: 'all', textContent: '全部已启用音乐源' }),
      el('option', { value: 'local', textContent: '仅本地媒体库' }),
      ...musicSources.filter((s) => s.id !== 'local').map((s) => el('option', { value: s.id, textContent: s.name })),
    )
    const radioCard = el(
      'section',
      { className: 'vdl-hero-panel' },
      el(
        'div',
        { className: 'vdl-list', style: { gap: '6px' } },
        el('h3', { textContent: '随心听电台' }),
        el('p', {
          className: 'vdl-hero-desc',
          textContent: '自动随机抽取并续播曲目，遇到版权受限或 VIP 音源时自动跨源切换；也可直接在上方搜索框输入任意歌名或歌手点播。',
        }),
      ),
      el(
        'div',
        { className: 'vdl-actions' },
        radioSrcSel,
        el(
          'button',
          {
            className: 'db-btn db-btn-primary vdl-btn-sm',
            type: 'button',
            onclick: () => {
              const v = radioSrcSel.value
              if (v === 'all') void audioEngine.startRadio({ mode: 'all' })
              else if (v === 'local') void audioEngine.startRadio({ mode: 'local' })
              else void audioEngine.startRadio({ mode: 'source', source: v })
            },
          },
          icon('radio', 14),
          '开启随心听',
        ),
      ),
    )

    body.replaceChildren(radioCard)
  }

  const render = () => {
    syncSourceSelector()
    const lib = getMusicLibrary?.() || { favorites: [], playlists: [], history: [] }
    const tabs = [
      { id: 'discover', label: query ? `搜索「${query}」` : '随心听', count: null },
      { id: 'favorites', label: '我的收藏', count: (lib.favorites || []).length },
      { id: 'playlists', label: '自建歌单', count: (lib.playlists || []).length },
      { id: 'history', label: '播放历史', count: (lib.history || []).length },
    ]
    tabsBar.replaceChildren(
      ...tabs.map((t) =>
        el(
          'button',
          {
            className: `vdl-tab ${subTab === t.id ? 'active' : ''}`,
            type: 'button',
            onclick: () => { subTab = t.id; render() },
          },
          t.label,
          t.count !== null && el('span', { className: 'vdl-tab-count', textContent: String(t.count) }),
        ),
      ),
    )

    if (subTab === 'discover') {
      renderDiscover()
      return
    }

    if (subTab === 'favorites') {
      const favs = lib.favorites || []
      body.replaceChildren(
        el(
          'div',
          { className: 'vdl-toolbar' },
          el('span', { className: 'vdl-meta-line', textContent: `共收藏 ${favs.length} 首曲目` }),
          favs.length > 0 && el(
            'button',
            {
              className: 'db-btn db-btn-primary vdl-btn-sm',
              type: 'button',
              onclick: () => audioEngine.playTrack(favs[0], favs),
            },
            icon('play', 13),
            '播放全部',
          ),
        ),
        favs.length
          ? renderTrackSurface(favs)
          : el('div', { className: 'vdl-empty', textContent: '还没有收藏曲目，点击歌曲旁的红心图标即可收藏' }),
      )
      return
    }

    if (subTab === 'playlists') {
      const playlists = lib.playlists || []
      if (!selectedPlaylistId && playlists.length) selectedPlaylistId = playlists[0].id
      const activePl = playlists.find((p) => p.id === selectedPlaylistId) || null

      const newName = el('input', { className: 'db-input', placeholder: '输入新歌单名称…', style: { maxWidth: '220px', height: '30px' } })
      const createBtn = el(
        'button',
        {
          className: 'db-btn db-btn-primary vdl-btn-sm',
          type: 'button',
          onclick: async () => {
            const n = newName.value.trim()
            if (!n) return newName.focus()
            createBtn.disabled = true
            try {
              const pl = await api('music/playlists', { method: 'POST', body: JSON.stringify({ name: n }) })
              selectedPlaylistId = pl.id
              newName.value = ''
              await onReloadLibrary?.()
            } catch (e) {
              alert(e.message)
            } finally {
              createBtn.disabled = false
            }
          },
        },
        icon('plus', 14),
        '新建歌单',
      )

      const plChips = playlists.length
        ? el(
            'div',
            { className: 'vdl-seg-group' },
            ...playlists.map((p) =>
              el('button', {
                className: `vdl-seg-btn ${p.id === selectedPlaylistId ? 'active' : ''}`,
                type: 'button',
                textContent: `${p.name} (${(p.items || []).length})`,
                onclick: () => { selectedPlaylistId = p.id; render() },
              }),
            ),
          )
        : el('span', { className: 'vdl-meta-line', textContent: '支持在线曲目与本地音频混排' })

      const nodes = [
        el('div', { className: 'vdl-toolbar' }, plChips, el('div', { className: 'vdl-actions' }, newName, createBtn)),
      ]

      if (activePl) {
        const items = activePl.items || []
        nodes.push(
          el(
            'div',
            { className: 'vdl-toolbar' },
            el('strong', { textContent: `${activePl.name} · ${items.length} 首` }),
            el(
              'div',
              { className: 'vdl-actions' },
              items.length > 0 && el(
                'button',
                {
                  className: 'db-btn db-btn-primary vdl-btn-sm',
                  type: 'button',
                  onclick: () => audioEngine.playTrack(items[0], items),
                },
                icon('play', 13),
                '播放歌单',
              ),
              el('button', {
                className: 'vdl-icon-btn',
                type: 'button',
                title: '删除歌单',
                onclick: async () => {
                  if (!confirm(`确定删除歌单「${activePl.name}」？`)) return
                  await api(`music/playlists/${activePl.id}`, { method: 'DELETE' })
                  selectedPlaylistId = ''
                  await onReloadLibrary?.()
                },
              }, icon('trash', 15)),
            ),
          ),
          items.length
            ? renderTrackSurface(items, (it) => [
                el('button', {
                  className: 'vdl-icon-btn',
                  type: 'button',
                  title: '从歌单移出',
                  onclick: async () => {
                    await api(`music/playlists/${activePl.id}/items/${encodeURIComponent(it.id)}`, { method: 'DELETE' })
                    await onReloadLibrary?.()
                  },
                }, icon('x', 14)),
              ])
            : el('div', { className: 'vdl-empty', textContent: '歌单还是空的，可在搜索结果或本地媒体库中添加曲目' }),
        )
      } else {
        nodes.push(el('div', { className: 'vdl-empty', textContent: '还没有自定义歌单，在右上角创建一个吧' }))
      }
      body.replaceChildren(...nodes)
      return
    }

    if (subTab === 'history') {
      const hist = (lib.history || []).map((h) => h.item)
      body.replaceChildren(
        el(
          'div',
          { className: 'vdl-toolbar' },
          el('span', { className: 'vdl-meta-line', textContent: `最近播放 ${hist.length} 首` }),
          el(
            'div',
            { className: 'vdl-actions' },
            hist.length > 0 && el(
              'button',
              {
                className: 'db-btn db-btn-primary vdl-btn-sm',
                type: 'button',
                onclick: () => audioEngine.playTrack(hist[0], hist),
              },
              icon('play', 13),
              '重播历史',
            ),
            hist.length > 0 && el('button', {
              className: 'db-btn vdl-btn-sm',
              type: 'button',
              textContent: '清空历史',
              onclick: async () => {
                if (!confirm('确认清空播放历史？')) return
                await api('music/history', { method: 'DELETE' })
                await onReloadLibrary?.()
              },
            }),
          ),
        ),
        hist.length
          ? renderTrackSurface(hist)
          : el('div', { className: 'vdl-empty', textContent: '暂无播放历史' }),
      )
    }
  }

  render()
  return { node: root, refresh: render }
}
