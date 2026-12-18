// Unified search view across videos, music, artists, and local library.

import { el, fmtDur, fmtViews } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

const KINDS = [
  { id: 'all', label: '全部' },
  { id: 'video', label: '视频' },
  { id: 'music', label: '音乐' },
  { id: 'artist', label: '歌手' },
]

export function createSearchView({
  api,
  thumbUrl,
  getSources,
  isFavorited,
  onPlayVideo,
  onPlayMusic,
  onEnqueueNext,
  onPlayArtist,
  onToggleFavorite,
  onAddToPlaylist,
  onDownloadItem,
}) {
  const root = el('div', { className: 'vdl-list' })
  let query = ''
  let kind = 'all'
  let source = ''
  let items = []
  let sourceErrors = []
  let loading = false
  let abortCtl = null

  const kindBar = el('div', { className: 'vdl-seg-group' })
  const srcSel = el('select', { className: 'vdl-select', title: '按数据源筛选' })
  srcSel.onchange = () => {
    source = srcSel.value
    if (query) void runSearch(query, kind)
  }

  const errBar = el('div')
  const listBox = el('div')
  root.append(el('div', { className: 'vdl-toolbar' }, kindBar, srcSel), errBar, listBox)

  const renderFilters = () => {
    kindBar.replaceChildren(
      ...KINDS.map((k) =>
        el('button', {
          className: `vdl-seg-btn ${kind === k.id ? 'active' : ''}`,
          type: 'button',
          textContent: k.label,
          onclick: () => {
            kind = k.id
            renderFilters()
            if (query) void runSearch(query, kind)
          },
        }),
      ),
    )
    const srcs = (getSources?.() || []).filter((s) => s.enabled)
    const prev = source
    srcSel.replaceChildren(
      el('option', { value: '', textContent: '全部已启用数据源' }),
      ...srcs.map((s) => el('option', { value: s.id, textContent: s.name })),
    )
    srcSel.value = prev
  }

  const renderResults = () => {
    if (sourceErrors.length) {
      errBar.replaceChildren(
        el('div', {
          className: 'vdl-warn-banner',
          textContent: `部分数据源搜索失败：${sourceErrors.map((e) => `${e.source_name}（${e.error}）`).join('；')}`,
        }),
      )
    } else {
      errBar.replaceChildren()
    }

    if (loading) {
      listBox.replaceChildren(el('div', { className: 'vdl-empty', textContent: `正在跨源搜索「${query}」…` }))
      return
    }
    if (!query) {
      listBox.replaceChildren(el('div', { className: 'vdl-empty', textContent: '在上方智能顶栏输入歌名、歌手或视频关键词即可跨平台聚合搜索' }))
      return
    }
    if (!items.length) {
      listBox.replaceChildren(el('div', { className: 'vdl-empty', textContent: `未找到与「${query}」相关的结果` }))
      return
    }

    const musicItems = items.filter((it) => it.kind === 'music')
    const surface = el(
      'div',
      { className: 'vdl-list-surface' },
      ...items.map((item) => {
        const actions = []
        const triggerMain = () => {
          if (item.kind === 'artist') onPlayArtist?.(item.title, { shuffle: false, source: item.source_id, artistId: item.artist_id })
          else if (item.kind === 'music') onPlayMusic?.(item, musicItems)
          else onPlayVideo?.(item)
        }

        if (item.kind === 'artist') {
          actions.push(
            el('button', {
              className: 'db-btn db-btn-primary vdl-btn-sm',
              type: 'button',
              onclick: () => onPlayArtist?.(item.title, { shuffle: false, source: item.source_id, artistId: item.artist_id }),
            }, icon('play', 13), '连播热歌'),
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '随机电台',
              onclick: () => onPlayArtist?.(item.title, { shuffle: true, source: item.source_id, artistId: item.artist_id }),
            }, icon('shuffle', 15)),
          )
        } else if (item.kind === 'music') {
          const fav = !!isFavorited?.(item.id)
          actions.push(
            el('button', {
              className: 'vdl-play-circle sm',
              type: 'button',
              title: '播放',
              onclick: () => onPlayMusic?.(item, musicItems),
            }, icon('play', 14)),
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '插播到下一首',
              onclick: () => onEnqueueNext?.(item),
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
          )
          if (item.web_url && item.source_id !== 'local') {
            actions.push(
              el('button', {
                className: 'vdl-icon-btn',
                type: 'button',
                title: '下载到本地',
                onclick: () => onDownloadItem?.(item),
              }, icon('download', 15)),
            )
          }
        } else {
          const fav = !!isFavorited?.(item.id)
          actions.push(
            el('button', {
              className: 'vdl-play-circle sm',
              type: 'button',
              title: '页内播放',
              onclick: () => onPlayVideo?.(item),
            }, icon('play', 14)),
            el('button', {
              className: `vdl-icon-btn ${fav ? 'is-fav' : ''}`,
              type: 'button',
              title: fav ? '取消收藏' : '红心收藏',
              onclick: () => onToggleFavorite?.(item),
            }, icon(fav ? 'heartFilled' : 'heart', 15)),
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '收藏到合集',
              onclick: () => onAddToPlaylist?.(item),
            }, icon('listPlus', 15)),
          )
          if (item.web_url && item.source_id !== 'local') {
            actions.push(
              el('button', {
                className: 'vdl-icon-btn',
                type: 'button',
                title: '下载到本地',
                onclick: () => onDownloadItem?.(item),
              }, icon('download', 15)),
            )
          }
        }

        const kindLabel = item.kind === 'music' ? '音乐' : item.kind === 'artist' ? '歌手' : '视频'
        const metaParts = [
          kindLabel,
          item.source_name,
          item.artist,
          item.album ? `《${item.album}》` : '',
          fmtDur(item.duration),
          fmtViews(item.view_count),
        ].filter(Boolean)

        return el(
          'div',
          { className: 'vdl-list-row' },
          el(
            'div',
            { className: 'vdl-track-main', onclick: triggerMain },
            item.cover
              ? el('img', {
                  className: item.kind === 'video' ? 'vdl-thumb-sm' : 'vdl-cover-sq',
                  src: thumbUrl(item.cover),
                  alt: '',
                  loading: 'lazy',
                })
              : el('div', {
                  className: `${item.kind === 'video' ? 'vdl-thumb-sm' : 'vdl-cover-sq'} vdl-cover-placeholder`,
                }, icon(item.kind === 'music' ? 'music' : item.kind === 'artist' ? 'user' : 'video', 18)),
            el(
              'div',
              { className: 'vdl-task-body' },
              el('div', { className: 'vdl-task-title', textContent: item.title }),
              el(
                'div',
                { className: 'vdl-meta-line' },
                el('span', { textContent: metaParts.join(' · ') }),
                item.vip_only && el('span', { className: 'vdl-status-text warn', textContent: 'VIP自动回退' }),
              ),
            ),
          ),
          el('div', { className: 'vdl-actions' }, ...actions),
        )
      }),
    )
    listBox.replaceChildren(surface)
  }

  const runSearch = async (q, nextKind = kind) => {
    query = String(q || '').trim()
    kind = nextKind || 'all'
    renderFilters()
    if (!query) {
      items = []
      sourceErrors = []
      renderResults()
      return
    }
    if (abortCtl) abortCtl.abort()
    abortCtl = new AbortController()
    loading = true
    renderResults()
    try {
      const qs = new URLSearchParams({ q: query, kind, source, page: '1', limit: '24' })
      const res = await api(`search?${qs.toString()}`, { signal: abortCtl.signal })
      items = res.items || []
      sourceErrors = res.source_errors || []
    } catch (err) {
      if (err?.name === 'AbortError') return
      items = []
      sourceErrors = [{ source_id: 'search', source_name: '搜索', error: err.message }]
    } finally {
      loading = false
      renderResults()
    }
  }

  renderFilters()
  renderResults()

  return {
    node: root,
    search: (q, k) => void runSearch(q, k),
    refresh: () => { renderFilters(); renderResults() },
  }
}
