// Modal picker for bookmarking single or multiple video/music items into custom collections.

import { el } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

const KIND_LABELS = {
  mixed: '综合合集',
  video: '视频合集',
  music: '歌单',
  '': '综合合集',
}

export function createCollectModal({ api, getMusicLibrary, onReloadLibrary }) {
  const backdrop = el('div', { className: 'vdl-modal-backdrop', style: { display: 'none' } })
  const dialog = el('div', { className: 'vdl-modal', role: 'dialog', ariaModal: 'true' })
  backdrop.append(dialog)

  let pendingItems = []
  let suggestedName = ''
  let defaultKind = 'mixed'
  let busy = false

  const close = () => {
    backdrop.style.display = 'none'
    pendingItems = []
    suggestedName = ''
  }

  backdrop.addEventListener('click', (e) => {
    if (e.target === backdrop) close()
  })

  const onKeyDown = (e) => {
    if (e.key === 'Escape' && backdrop.style.display !== 'none') close()
  }
  window.addEventListener('keydown', onKeyDown)

  const addItemsToCollection = async (colId) => {
    if (busy || !pendingItems.length) return
    busy = true
    try {
      if (pendingItems.length === 1) {
        await api(`music/playlists/${encodeURIComponent(colId)}/items`, {
          method: 'POST',
          body: JSON.stringify(pendingItems[0]),
        })
      } else {
        await api(`music/playlists/${encodeURIComponent(colId)}/items/batch`, {
          method: 'POST',
          body: JSON.stringify({ items: pendingItems }),
        })
      }
      await onReloadLibrary?.()
      render()
    } catch (e) {
      alert(`收藏失败：${e.message}`)
    } finally {
      busy = false
    }
  }

  const removeSingleFromCollection = async (colId, itemId) => {
    if (busy) return
    busy = true
    try {
      await api(`music/playlists/${encodeURIComponent(colId)}/items/${encodeURIComponent(itemId)}`, {
        method: 'DELETE',
      })
      await onReloadLibrary?.()
      render()
    } catch (e) {
      alert(`移出失败：${e.message}`)
    } finally {
      busy = false
    }
  }

  const render = () => {
    const lib = getMusicLibrary?.() || { playlists: [] }
    const cols = lib.playlists || []
    const isSingle = pendingItems.length === 1
    const singleItem = isSingle ? pendingItems[0] : null

    const subtitleText = isSingle
      ? `${singleItem.kind === 'music' ? '音乐' : '视频'} · ${singleItem.title}`
      : `已选 ${pendingItems.length} 项内容${suggestedName ? `（${suggestedName}）` : ''}`

    const nameInput = el('input', {
      className: 'db-input',
      style: { flex: '1 1 160px', minWidth: '0', height: '32px' },
      placeholder: '输入新合集名称…',
      value: suggestedName || '',
    })
    const kindSel = el(
      'select',
      { className: 'vdl-select', title: '合集类型' },
      el('option', { value: 'mixed', textContent: '综合' }),
      el('option', { value: 'video', textContent: '视频合集' }),
      el('option', { value: 'music', textContent: '歌单' }),
    )
    kindSel.value = defaultKind

    const createBtn = el(
      'button',
      {
        className: 'db-btn db-btn-primary vdl-btn-sm',
        type: 'submit',
      },
      icon('folderPlus', 14),
      '新建并收藏',
    )

    const createForm = el(
      'form',
      { className: 'vdl-modal-create' },
      nameInput,
      kindSel,
      createBtn,
    )
    createForm.onsubmit = async (e) => {
      e.preventDefault()
      const name = nameInput.value.trim()
      if (!name) return nameInput.focus()
      createBtn.disabled = true
      try {
        const pl = await api('music/playlists', {
          method: 'POST',
          body: JSON.stringify({
            name,
            kind: kindSel.value,
            cover: pendingItems[0]?.cover || '',
          }),
        })
        await addItemsToCollection(pl.id)
        suggestedName = ''
      } catch (err) {
        alert(`创建合集失败：${err.message}`)
      } finally {
        createBtn.disabled = false
      }
    }

    const listEl = el(
      'div',
      { className: 'vdl-modal-list' },
      ...(cols.length
        ? cols.map((col) => {
            const colItems = col.items || []
            const alreadyIn = isSingle
              ? colItems.some((it) => it.id === singleItem.id)
              : pendingItems.every((p) => colItems.some((it) => it.id === p.id))
            const partialIn = !isSingle && !alreadyIn && pendingItems.some((p) => colItems.some((it) => it.id === p.id))
            const videoCount = colItems.filter((it) => it.kind !== 'music').length
            const musicCount = colItems.filter((it) => it.kind === 'music').length
            const countParts = []
            if (videoCount) countParts.push(`${videoCount} 视频`)
            if (musicCount) countParts.push(`${musicCount} 音乐`)
            const metaText = [
              KIND_LABELS[col.kind || ''] || '综合合集',
              countParts.length ? countParts.join(' · ') : '空合集',
            ].join(' · ')

            return el(
              'button',
              {
                className: `vdl-modal-col-row ${alreadyIn ? 'is-selected' : ''}`,
                type: 'button',
                onclick: () => {
                  if (isSingle && alreadyIn) {
                    void removeSingleFromCollection(col.id, singleItem.id)
                  } else {
                    void addItemsToCollection(col.id)
                  }
                },
              },
              el(
                'span',
                { className: `vdl-modal-check ${alreadyIn ? 'checked' : ''}` },
                alreadyIn ? icon('check', 13) : null,
              ),
              el(
                'div',
                { className: 'vdl-task-body', style: { textAlign: 'left' } },
                el('div', { className: 'vdl-task-title', textContent: col.name }),
                el('div', { className: 'vdl-meta-line', textContent: metaText }),
              ),
              el('span', {
                className: 'vdl-meta-line',
                textContent: alreadyIn
                  ? (isSingle ? '已收藏（点击移出）' : '已全部在内')
                  : partialIn
                    ? '补充未收藏项'
                    : '点击加入',
              }),
            )
          })
        : [el('div', { className: 'vdl-empty', style: { padding: '20px 12px' }, textContent: '还没有自定义合集，请在下方直接新建一个' })]),
    )

    dialog.replaceChildren(
      el(
        'div',
        { className: 'vdl-modal-head' },
        el(
          'div',
          { className: 'vdl-task-body' },
          el('div', { className: 'vdl-probe-title', textContent: '收藏到合集' }),
          el('div', { className: 'vdl-meta-line', textContent: subtitleText }),
        ),
        el('button', { className: 'vdl-icon-btn', type: 'button', title: '关闭', onclick: close }, icon('x', 16)),
      ),
      listEl,
      createForm,
    )
  }

  const open = (itemsOrItem, opts = {}) => {
    const arr = Array.isArray(itemsOrItem) ? itemsOrItem.filter((x) => x?.id) : (itemsOrItem?.id ? [itemsOrItem] : [])
    if (!arr.length) return
    pendingItems = arr
    suggestedName = opts.suggestedName || ''
    const hasVideo = arr.some((x) => x.kind !== 'music')
    const hasMusic = arr.some((x) => x.kind === 'music')
    defaultKind = opts.kind || (hasVideo && !hasMusic ? 'video' : hasMusic && !hasVideo ? 'music' : 'mixed')
    render()
    backdrop.style.display = 'flex'
  }

  return {
    node: backdrop,
    open,
    close,
    refresh: () => {
      if (backdrop.style.display !== 'none') render()
    },
    destroy: () => {
      window.removeEventListener('keydown', onKeyDown)
      backdrop.remove()
    },
  }
}
