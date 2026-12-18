// Multi-platform video recommendation feed view with modern media cards and segmented source bar.

import { el, fmtDur, fmtViews } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

export function createFeedView({
  api,
  thumbUrl,
  getSources,
  isFavorited,
  onPlayVideo,
  onPlayMusic,
  onToggleFavorite,
  onCollectItem,
  onDownloadItem,
}) {
  const root = el('div', { className: 'vdl-list' })
  let selectedSource = 'all'
  let selectedCategory = ''
  let page = 1
  let items = []
  let categories = []
  let sourceErrors = []
  let hasMore = false
  let loading = false
  let abortCtl = null
  let loadedOnce = false

  const sourceBar = el('div', { className: 'vdl-seg-group' })
  const catBar = el('div', { className: 'vdl-chip-row' })
  const errBar = el('div')
  const grid = el('div', { className: 'vdl-media-grid' })
  const footer = el('div', { className: 'vdl-feed-footer' })

  const refreshBtn = el(
    'button',
    {
      className: 'db-btn vdl-btn-sm',
      type: 'button',
      onclick: () => void fetchFeed({ reset: true, refresh: true }),
    },
    icon('refresh', 14),
    '换一批',
  )

  root.append(
    el('div', { className: 'vdl-toolbar' }, sourceBar, refreshBtn),
    catBar,
    errBar,
    grid,
    footer,
  )

  const renderSourceTabs = () => {
    const feedSources = (getSources?.() || []).filter(
      (s) => s.enabled && (s.capabilities || []).includes('video_feed'),
    )
    const tabs = [{ id: 'all', name: '全平台聚合' }, ...feedSources]
    sourceBar.replaceChildren(
      ...tabs.map((s) =>
        el('button', {
          className: `vdl-seg-btn ${selectedSource === s.id ? 'active' : ''}`,
          type: 'button',
          textContent: s.name,
          onclick: () => {
            selectedSource = s.id
            selectedCategory = ''
            void fetchFeed({ reset: true, refresh: false })
          },
        }),
      ),
    )
  }

  const renderCategories = () => {
    if (!categories.length) {
      catBar.style.display = 'none'
      return
    }
    catBar.style.display = 'flex'
    catBar.replaceChildren(
      ...categories.map((c) =>
        el('button', {
          className: `vdl-cat-pill ${selectedCategory === c.id ? 'active' : ''}`,
          type: 'button',
          textContent: c.name,
          onclick: () => {
            selectedCategory = c.id
            void fetchFeed({ reset: true, refresh: false })
          },
        }),
      ),
    )
  }

  const renderErrors = () => {
    if (!sourceErrors.length) {
      errBar.replaceChildren()
      return
    }
    errBar.replaceChildren(
      el('div', {
        className: 'vdl-warn-banner',
        textContent: `部分数据源加载失败：${sourceErrors.map((e) => `${e.source_name}（${e.error}）`).join('；')}`,
      }),
    )
  }

  const renderGrid = () => {
    if (loading && !items.length) {
      grid.replaceChildren(el('div', { className: 'vdl-empty', style: { gridColumn: '1 / -1' }, textContent: '正在聚合推荐内容…' }))
      footer.replaceChildren()
      return
    }
    if (!items.length) {
      grid.replaceChildren(el('div', { className: 'vdl-empty', style: { gridColumn: '1 / -1' }, textContent: '暂无推荐内容，可尝试刷新或在「数据源与设置」中检查视频源' }))
      footer.replaceChildren()
      return
    }
    grid.replaceChildren(
      ...items.map((item) => {
        const triggerPlay = () => (item.kind === 'music' ? onPlayMusic?.(item) : onPlayVideo?.(item))
        return el(
          'article',
          { className: 'vdl-media-card' },
          el(
            'div',
            { className: 'vdl-card-cover-wrap', onclick: triggerPlay },
            item.cover
              ? el('img', { className: 'vdl-card-cover', src: thumbUrl(item.cover), alt: '', loading: 'lazy' })
              : el('div', { className: 'vdl-card-cover vdl-cover-placeholder' }, icon(item.kind === 'music' ? 'music' : 'video', 24)),
            el('div', { className: 'vdl-cover-overlay' }, el('span', { className: 'vdl-cover-play-btn' }, icon('play', 18))),
            item.duration > 0 && el('span', { className: 'vdl-dur-badge', textContent: fmtDur(item.duration) }),
          ),
          el(
            'div',
            { className: 'vdl-card-body' },
            el('div', {
              className: 'vdl-card-title',
              title: item.title,
              textContent: item.title,
              onclick: triggerPlay,
            }),
            el(
              'div',
              { className: 'vdl-card-foot' },
              el('div', {
                className: 'vdl-meta-line',
                textContent: [item.artist || item.source_name, fmtViews(item.view_count)].filter(Boolean).join(' · '),
              }),
              el(
                'div',
                { className: 'vdl-actions', style: { gap: '2px' } },
                (() => {
                  const fav = !!isFavorited?.(item.id)
                  return el('button', {
                    className: `vdl-icon-btn ${fav ? 'is-fav' : ''}`,
                    type: 'button',
                    title: fav ? '取消收藏' : '红心收藏',
                    onclick: (e) => { e.stopPropagation(); onToggleFavorite?.(item) },
                  }, icon(fav ? 'heartFilled' : 'heart', 15))
                })(),
                el('button', {
                  className: 'vdl-icon-btn',
                  type: 'button',
                  title: '收藏到合集',
                  onclick: (e) => { e.stopPropagation(); onCollectItem?.(item) },
                }, icon('listPlus', 15)),
                item.web_url && el('button', {
                  className: 'vdl-icon-btn',
                  type: 'button',
                  title: '下载到本地',
                  onclick: (e) => { e.stopPropagation(); onDownloadItem?.(item) },
                }, icon('download', 15)),
              ),
            ),
          ),
        )
      }),
    )

    footer.replaceChildren(
      hasMore
        ? el('button', {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            disabled: loading,
            textContent: loading ? '加载中…' : '加载更多',
            onclick: () => {
              page++
              void fetchFeed({ reset: false, refresh: false })
            },
          })
        : null,
    )
  }

  const fetchFeed = async ({ reset = true, refresh = false } = {}) => {
    if (abortCtl) abortCtl.abort()
    abortCtl = new AbortController()
    loadedOnce = true
    if (reset) {
      page = 1
      items = []
    }
    loading = true
    renderSourceTabs()
    renderGrid()
    try {
      const qs = new URLSearchParams({
        source: selectedSource,
        category: selectedCategory,
        page: String(page),
        limit: '20',
      })
      if (refresh) qs.set('refresh', '1')
      const res = await api(`feed?${qs.toString()}`, { signal: abortCtl.signal })
      categories = res.categories || []
      sourceErrors = res.source_errors || []
      hasMore = !!res.has_more
      if (reset) {
        items = res.items || []
      } else {
        const seen = new Set(items.map((x) => x.id))
        items.push(...(res.items || []).filter((x) => !seen.has(x.id)))
      }
    } catch (err) {
      if (err?.name === 'AbortError') return
      sourceErrors = [{ source_id: selectedSource, source_name: '推荐流', error: err.message }]
    } finally {
      loading = false
      renderSourceTabs()
      renderCategories()
      renderErrors()
      renderGrid()
    }
  }

  return {
    node: root,
    ensureLoaded: () => {
      renderSourceTabs()
      if (!loadedOnce) void fetchFeed({ reset: true, refresh: false })
    },
    refreshSources: () => renderSourceTabs(),
    refresh: () => renderGrid(),
  }
}
