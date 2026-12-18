// Unified Favorites & Collections view supporting both Videos and Music.

import { el, fmtDur, fmtViews } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

const KIND_LABELS = {
  '': '综合合集',
  mixed: '综合合集',
  video: '视频合集',
  music: '歌单',
}

export function createCollectionsView({
  api,
  thumbUrl,
  audioEngine,
  getMusicLibrary,
  onReloadLibrary,
  onPlayVideo,
  onPlayCollection,
  onPlayMusic,
  onEnqueueNext,
  onToggleFavorite,
  onCollectItem,
  onDownloadItem,
  onDownloadCollection,
}) {
  const root = el('div', { className: 'vdl-list' })
  let subTab = 'collections' // collections | favorites
  let favKindFilter = 'all' // all | video | music
  let colKindFilter = 'all' // all | video | music | mixed
  let selectedColId = ''

  const tabsBar = el('div', { className: 'vdl-tabs' })
  const body = el('div', { className: 'vdl-list' })
  root.append(tabsBar, body)

  const renderMediaList = (items, { collectionName = '', onRemove = null } = {}) => {
    const lib = getMusicLibrary?.() || { favorites: [] }
    const playingMusicId = audioEngine.getState().current?.id || ''
    const videoItems = items.filter((it) => it.kind !== 'music')
    const musicItems = items.filter((it) => it.kind === 'music')

    return el(
      'div',
      { className: 'vdl-list-surface' },
      ...items.map((item) => {
        const isMusic = item.kind === 'music'
        const fav = (lib.favorites || []).some((f) => f.id === item.id)
        const isPlaying = isMusic && playingMusicId && playingMusicId === item.id

        const triggerPlay = () => {
          if (isMusic) {
            onPlayMusic?.(item, musicItems)
          } else if (videoItems.length > 1) {
            const vIdx = videoItems.findIndex((v) => v.id === item.id)
            onPlayCollection?.({
              title: collectionName || '收藏视频',
              kind: 'playlist',
              items: videoItems,
            }, Math.max(0, vIdx))
          } else {
            onPlayVideo?.(item)
          }
        }

        const actions = [
          el('button', {
            className: 'vdl-play-circle sm',
            type: 'button',
            title: isMusic ? '播放音乐' : '播放视频',
            onclick: triggerPlay,
          }, icon('play', 14)),
        ]

        if (isMusic) {
          actions.push(
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '插播到下一首',
              onclick: () => onEnqueueNext?.(item),
            }, icon('plus', 15)),
          )
        }

        actions.push(
          el('button', {
            className: `vdl-icon-btn ${fav ? 'is-fav' : ''}`,
            type: 'button',
            title: fav ? '取消红心收藏' : '红心收藏',
            onclick: () => onToggleFavorite?.(item),
          }, icon(fav ? 'heartFilled' : 'heart', 15)),
          el('button', {
            className: 'vdl-icon-btn',
            type: 'button',
            title: '收藏到合集',
            onclick: () => onCollectItem?.(item),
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

        if (onRemove) {
          actions.push(
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '从合集移出',
              onclick: () => onRemove(item),
            }, icon('x', 14)),
          )
        }

        const metaParts = [
          isMusic ? '音乐' : '视频',
          item.source_name,
          item.artist,
          item.album ? `《${item.album}》` : '',
          fmtDur(item.duration),
          fmtViews(item.view_count),
        ].filter(Boolean)

        return el(
          'div',
          { className: `vdl-list-row ${isPlaying ? 'is-playing' : ''}` },
          el(
            'div',
            { className: 'vdl-track-main', onclick: triggerPlay },
            item.cover
              ? el('img', {
                  className: isMusic ? 'vdl-cover-xs' : 'vdl-thumb-sm',
                  src: thumbUrl(item.cover),
                  alt: '',
                  loading: 'lazy',
                })
              : el('div', {
                  className: `${isMusic ? 'vdl-cover-xs' : 'vdl-thumb-sm'} vdl-cover-placeholder`,
                }, icon(isMusic ? 'music' : 'video', 18)),
            el(
              'div',
              { className: 'vdl-task-body' },
              el('div', { className: 'vdl-task-title', textContent: item.title }),
              el('div', { className: 'vdl-meta-line', textContent: metaParts.join(' · ') }),
            ),
          ),
          el('div', { className: 'vdl-actions' }, ...actions),
        )
      }),
    )
  }

  const renderCollectionsTab = (lib) => {
    const allCols = lib.playlists || []
    const cols = colKindFilter === 'all'
      ? allCols
      : allCols.filter((c) => {
          const k = c.kind || 'mixed'
          return k === colKindFilter
        })

    if (!cols.some((c) => c.id === selectedColId)) {
      selectedColId = cols[0]?.id || ''
    }
    const activeCol = cols.find((c) => c.id === selectedColId) || null

    const filterGroup = el(
      'div',
      { className: 'vdl-seg-group' },
      ...[
        { id: 'all', label: '全部合集' },
        { id: 'video', label: '视频合集' },
        { id: 'music', label: '歌单' },
        { id: 'mixed', label: '综合' },
      ].map((f) =>
        el('button', {
          className: `vdl-seg-btn ${colKindFilter === f.id ? 'active' : ''}`,
          type: 'button',
          textContent: f.label,
          onclick: () => {
            colKindFilter = f.id
            render()
          },
        }),
      ),
    )

    const newNameInput = el('input', {
      className: 'db-input',
      placeholder: '新建合集名称…',
      style: { width: '176px', height: '30px' },
    })
    const newKindSel = el(
      'select',
      { className: 'vdl-select', style: { height: '30px' } },
      el('option', { value: 'mixed', textContent: '综合' }),
      el('option', { value: 'video', textContent: '视频合集' }),
      el('option', { value: 'music', textContent: '歌单' }),
    )
    const createBtn = el(
      'button',
      {
        className: 'db-btn db-btn-primary vdl-btn-sm',
        type: 'button',
        onclick: async () => {
          const name = newNameInput.value.trim()
          if (!name) return newNameInput.focus()
          createBtn.disabled = true
          try {
            const pl = await api('music/playlists', {
              method: 'POST',
              body: JSON.stringify({ name, kind: newKindSel.value }),
            })
            colKindFilter = 'all'
            selectedColId = pl.id
            newNameInput.value = ''
            await onReloadLibrary?.()
          } catch (e) {
            alert(e.message)
          } finally {
            createBtn.disabled = false
          }
        },
      },
      icon('folderPlus', 14),
      '新建合集',
    )

    const nodes = [
      el(
        'div',
        { className: 'vdl-toolbar' },
        filterGroup,
        el('div', { className: 'vdl-actions' }, newNameInput, newKindSel, createBtn),
      ),
    ]

    if (cols.length) {
      nodes.push(
        el(
          'div',
          { className: 'vdl-chip-row' },
          ...cols.map((c) =>
            el('button', {
              className: `vdl-cat-pill ${c.id === selectedColId ? 'active' : ''}`,
              type: 'button',
              textContent: `${c.name} (${(c.items || []).length})`,
              onclick: () => {
                selectedColId = c.id
                render()
              },
            }),
          ),
        ),
      )
    }

    if (!activeCol) {
      nodes.push(
        el('div', {
          className: 'vdl-empty',
          textContent: allCols.length
            ? '当前分类下还没有合集，可切换分类或新建一个'
            : '还没有自定义合集，点击视频或音乐旁的「收藏到合集」按钮，或在右上角新建一个吧',
        }),
      )
      body.replaceChildren(...nodes)
      return
    }

    const items = activeCol.items || []
    const videoItems = items.filter((it) => it.kind !== 'music')
    const musicItems = items.filter((it) => it.kind === 'music')
    const downloadable = items.filter((it) => it.web_url && it.source_id !== 'local')

    const headerActions = []
    if (videoItems.length > 0) {
      headerActions.push(
        el(
          'button',
          {
            className: 'db-btn db-btn-primary vdl-btn-sm',
            type: 'button',
            onclick: () =>
              onPlayCollection?.({
                title: activeCol.name,
                kind: 'playlist',
                items: videoItems,
              }, 0),
          },
          icon('play', 13),
          `连播视频 (${videoItems.length})`,
        ),
      )
    }
    if (musicItems.length > 0) {
      headerActions.push(
        el(
          'button',
          {
            className: videoItems.length ? 'db-btn vdl-btn-sm' : 'db-btn db-btn-primary vdl-btn-sm',
            type: 'button',
            onclick: () => onPlayMusic?.(musicItems[0], musicItems),
          },
          icon('music', 13),
          `播放音乐 (${musicItems.length})`,
        ),
      )
    }
    if (downloadable.length > 0) {
      headerActions.push(
        el(
          'button',
          {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            onclick: () => void onDownloadCollection?.(downloadable, activeCol.name),
          },
          icon('download', 13),
          `批量下载 (${downloadable.length})`,
        ),
      )
    }
    headerActions.push(
      el('button', {
        className: 'vdl-icon-btn',
        type: 'button',
        title: '重命名合集',
        onclick: async () => {
          const next = prompt('请输入新的合集名称：', activeCol.name)
          if (!next || !next.trim() || next.trim() === activeCol.name) return
          try {
            await api(`music/playlists/${activeCol.id}`, {
              method: 'PUT',
              body: JSON.stringify({ name: next.trim() }),
            })
            await onReloadLibrary?.()
          } catch (e) {
            alert(e.message)
          }
        },
      }, icon('edit', 15)),
      el('button', {
        className: 'vdl-icon-btn',
        type: 'button',
        title: '删除合集',
        onclick: async () => {
          if (!confirm(`确定删除合集「${activeCol.name}」？不会删除已下载的本地文件。`)) return
          try {
            await api(`music/playlists/${activeCol.id}`, { method: 'DELETE' })
            selectedColId = ''
            await onReloadLibrary?.()
          } catch (e) {
            alert(e.message)
          }
        },
      }, icon('trash', 15)),
    )

    nodes.push(
      el(
        'div',
        { className: 'vdl-toolbar' },
        el(
          'div',
          { className: 'vdl-collection-meta' },
          el('span', { className: 'db-chip', textContent: KIND_LABELS[activeCol.kind || ''] || '综合合集' }),
          el('strong', { textContent: activeCol.name }),
          el('span', { className: 'vdl-meta-line', textContent: `共 ${items.length} 项` }),
        ),
        el('div', { className: 'vdl-actions' }, ...headerActions),
      ),
      items.length
        ? renderMediaList(items, {
            collectionName: activeCol.name,
            onRemove: async (it) => {
              try {
                await api(`music/playlists/${activeCol.id}/items/${encodeURIComponent(it.id)}`, { method: 'DELETE' })
                await onReloadLibrary?.()
              } catch (e) {
                alert(e.message)
              }
            },
          })
        : el('div', { className: 'vdl-empty', textContent: '合集还是空的，可在发现页、聚合搜索、音乐厅或视频播放器中点击「收藏到合集」添加内容' }),
    )

    body.replaceChildren(...nodes)
  }

  const renderFavoritesTab = (lib) => {
    const allFavs = lib.favorites || []
    const shown = favKindFilter === 'all'
      ? allFavs
      : allFavs.filter((it) => (favKindFilter === 'music' ? it.kind === 'music' : it.kind !== 'music'))

    const videoItems = shown.filter((it) => it.kind !== 'music')
    const musicItems = shown.filter((it) => it.kind === 'music')

    const filterGroup = el(
      'div',
      { className: 'vdl-seg-group' },
      ...[
        { id: 'all', label: `全部 (${allFavs.length})` },
        { id: 'video', label: `视频 (${allFavs.filter((it) => it.kind !== 'music').length})` },
        { id: 'music', label: `音乐 (${allFavs.filter((it) => it.kind === 'music').length})` },
      ].map((f) =>
        el('button', {
          className: `vdl-seg-btn ${favKindFilter === f.id ? 'active' : ''}`,
          type: 'button',
          textContent: f.label,
          onclick: () => {
            favKindFilter = f.id
            render()
          },
        }),
      ),
    )

    const actions = []
    if (videoItems.length > 0) {
      actions.push(
        el(
          'button',
          {
            className: 'db-btn db-btn-primary vdl-btn-sm',
            type: 'button',
            onclick: () =>
              onPlayCollection?.({
                title: '我收藏的视频',
                kind: 'playlist',
                items: videoItems,
              }, 0),
          },
          icon('play', 13),
          `连播视频 (${videoItems.length})`,
        ),
      )
    }
    if (musicItems.length > 0) {
      actions.push(
        el(
          'button',
          {
            className: videoItems.length ? 'db-btn vdl-btn-sm' : 'db-btn db-btn-primary vdl-btn-sm',
            type: 'button',
            onclick: () => onPlayMusic?.(musicItems[0], musicItems),
          },
          icon('music', 13),
          `播放音乐 (${musicItems.length})`,
        ),
      )
    }

    body.replaceChildren(
      el('div', { className: 'vdl-toolbar' }, filterGroup, el('div', { className: 'vdl-actions' }, ...actions)),
      shown.length
        ? renderMediaList(shown, { collectionName: '我的收藏' })
        : el('div', { className: 'vdl-empty', textContent: '还没有收藏内容，点击任意视频或音乐旁的红心图标即可收藏' }),
    )
  }

  const render = () => {
    const lib = getMusicLibrary?.() || { favorites: [], playlists: [] }
    const tabs = [
      { id: 'collections', label: '我的合集', count: (lib.playlists || []).length },
      { id: 'favorites', label: '红心收藏', count: (lib.favorites || []).length },
    ]
    tabsBar.replaceChildren(
      ...tabs.map((t) =>
        el(
          'button',
          {
            className: `vdl-tab ${subTab === t.id ? 'active' : ''}`,
            type: 'button',
            onclick: () => {
              subTab = t.id
              render()
            },
          },
          t.label,
          el('span', { className: 'vdl-tab-count', textContent: String(t.count) }),
        ),
      ),
    )

    if (subTab === 'collections') renderCollectionsTab(lib)
    else renderFavoritesTab(lib)
  }

  render()
  return { node: root, refresh: render }
}
