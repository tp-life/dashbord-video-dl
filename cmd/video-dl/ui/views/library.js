// Local media library view: completed downloads with inline preview and add-to-music-queue support.

import { el, fmtBytes, fmtDur } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

export function createLibraryView({
  api,
  getTasks,
  isFavorited,
  onPreviewTask,
  onPlayAsMusic,
  onEnqueueMusic,
  onToggleFavorite,
  onCollectItem,
  onOpenTaskDir,
  onOpenDownloadDir,
  onDeleteTask,
}) {
  const root = el('div', { className: 'vdl-list' })
  let searchQuery = ''

  const searchInput = el('input', {
    className: 'db-input vdl-search',
    type: 'search',
    placeholder: '筛选本地标题、UP主、文件名…',
  })
  const countEl = el('span', { className: 'vdl-meta-line' })
  const openDirBtn = el(
    'button',
    {
      className: 'db-btn vdl-btn-sm',
      type: 'button',
      onclick: () => onOpenDownloadDir?.(),
    },
    icon('folder', 14),
    '打开目录',
  )
  const clearBtn = el('button', {
    className: 'db-btn vdl-btn-sm',
    type: 'button',
    textContent: '清空记录',
    onclick: () => confirm('仅清空已完成列表记录，本地文件不会被删除，确认吗？') && api('tasks/clear', { method: 'POST', body: JSON.stringify({ scope: 'completed' }) }),
  })
  const listBox = el('div')

  root.append(
    el('div', { className: 'vdl-toolbar' }, searchInput, el('div', { className: 'vdl-actions' }, countEl, openDirBtn, clearBtn)),
    listBox,
  )

  const taskToMediaItem = (t, forceKind = '') => ({
    id: `local:${t.id}`,
    source_id: 'local',
    source_name: '本地媒体库',
    kind: forceKind || (t.media_kind === 'audio' ? 'music' : 'video'),
    title: t.title || t.file_name || t.url,
    artist: t.uploader || '',
    cover: t.thumbnail || '',
    duration: t.duration || 0,
    web_url: t.url || '',
    playable: true,
    local_task_id: t.id,
  })

  const render = () => {
    const done = (getTasks?.() || []).filter((t) => t.status === 'completed')
    const q = searchQuery.trim().toLowerCase()
    const shown = q
      ? done.filter((t) => `${t.title} ${t.uploader || ''} ${t.file_name || ''} ${t.extractor || ''}`.toLowerCase().includes(q))
      : done

    countEl.textContent = `共 ${shown.length} 个文件`
    clearBtn.style.display = done.length > 0 ? 'inline-flex' : 'none'

    if (!shown.length) {
      listBox.replaceChildren(
        el('div', { className: 'vdl-empty', textContent: done.length ? '没有匹配的本地媒体记录' : '还没有已完成的下载' }),
      )
      return
    }

    listBox.replaceChildren(
      el(
        'div',
        { className: 'vdl-list-surface' },
        ...shown.map((t) => {
          const mediaItem = taskToMediaItem(t)
          const fav = !!isFavorited?.(mediaItem.id)
          const triggerPlay = () => {
            if (!t.file_exists) return
            if (t.media_kind === 'audio') onPlayAsMusic?.(taskToMediaItem(t, 'music'))
            else onPreviewTask?.(t)
          }
          const actions = []
          if (t.file_exists && (t.media_kind === 'video' || t.media_kind === 'audio')) {
            actions.push(
              el('button', {
                className: 'vdl-play-circle sm',
                type: 'button',
                title: t.media_kind === 'audio' ? '播放音频' : '在线预览',
                onclick: triggerPlay,
              }, icon('play', 14)),
              el('button', {
                className: 'vdl-icon-btn',
                type: 'button',
                title: '加入音乐播放队列',
                onclick: () => onEnqueueMusic?.(taskToMediaItem(t, 'music')),
              }, icon('plus', 15)),
            )
          }
          actions.push(
            el('button', {
              className: `vdl-icon-btn ${fav ? 'is-fav' : ''}`,
              type: 'button',
              title: fav ? '取消收藏' : '红心收藏',
              onclick: () => onToggleFavorite?.(mediaItem),
            }, icon(fav ? 'heartFilled' : 'heart', 15)),
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '收藏到合集',
              onclick: () => onCollectItem?.(mediaItem),
            }, icon('listPlus', 15)),
            el('button', { className: 'vdl-icon-btn', type: 'button', title: '在访达中打开', onclick: () => onOpenTaskDir?.(t.id) }, icon('folder', 15)),
          )
          if (t.file_exists) {
            actions.push(
              el('button', {
                className: 'vdl-icon-btn',
                type: 'button',
                title: '删除记录与本地文件',
                onclick: () => confirm(`确定删除记录并移除本地文件「${t.file_name || t.title}」？`) && onDeleteTask?.(t.id, true),
              }, icon('trash', 15)),
            )
          }
          actions.push(
            el('button', {
              className: 'vdl-icon-btn',
              type: 'button',
              title: '仅删除记录',
              onclick: () => onDeleteTask?.(t.id, false),
            }, icon('x', 15)),
          )

          const metaParts = [
            t.media_kind === 'audio' ? '音频' : '视频',
            t.extractor,
            t.uploader,
            fmtDur(t.duration),
            fmtBytes(t.file_size),
          ].filter(Boolean)

          return el(
            'div',
            { className: 'vdl-list-row' },
            el(
              'div',
              { className: 'vdl-track-main', onclick: triggerPlay },
              t.thumbnail
                ? el('img', { className: 'vdl-thumb-sm', src: t.thumbnail, alt: '', referrerPolicy: 'no-referrer' })
                : el('div', { className: 'vdl-thumb-sm vdl-cover-placeholder' }, icon(t.media_kind === 'audio' ? 'music' : 'video', 18)),
              el(
                'div',
                { className: 'vdl-task-body' },
                el('div', { className: 'vdl-task-title', textContent: t.title || t.url }),
                el(
                  'div',
                  { className: 'vdl-meta-line' },
                  el('span', { textContent: metaParts.join(' · ') }),
                  !t.file_exists && el('span', { className: 'vdl-status-text warn', textContent: '本地文件已移走' }),
                ),
              ),
            ),
            el('div', { className: 'vdl-actions' }, ...actions),
          )
        }),
      ),
    )
  }

  searchInput.oninput = () => {
    searchQuery = searchInput.value
    render()
  }

  render()
  return { node: root, refresh: render }
}
