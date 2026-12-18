// Download queue view with live SSE progress patching.

import { el, fmtBytes, fmtDur, isActiveTask, taskStatusLabel } from '../lib/dom.js'
import { icon } from '../lib/icons.js'

export function createQueueView({
  api,
  getTasks,
  getLastError,
  onCancel,
  onRetry,
  onDelete,
}) {
  const root = el('div', { className: 'vdl-list' })
  const expandedLogs = new Set()

  const statusTone = (st) => {
    if (st === 'failed') return 'err'
    if (st === 'merging' || st === 'cancelled') return 'warn'
    if (st === 'completed') return 'ok'
    return ''
  }

  const renderTaskCard = (t) => {
    const actions = []
    if (isActiveTask(t)) {
      actions.push(el('button', { className: 'db-btn vdl-btn-sm', type: 'button', textContent: '取消', onclick: () => onCancel(t.id) }))
    }
    if (t.status === 'failed' || t.status === 'cancelled') {
      actions.push(
        el('button', {
          className: 'db-btn db-btn-primary vdl-btn-sm',
          type: 'button',
          onclick: () => onRetry(t.id),
        }, icon('refresh', 13), '重试'),
      )
    }
    if (t.log_tail?.length) {
      const open = expandedLogs.has(t.id)
      actions.push(
        el('button', {
          className: 'db-btn vdl-btn-sm',
          type: 'button',
          textContent: open ? '隐藏日志' : '日志',
          onclick: () => {
            if (expandedLogs.has(t.id)) expandedLogs.delete(t.id)
            else expandedLogs.add(t.id)
            render()
          },
        }),
      )
    }
    actions.push(
      el('button', {
        className: 'vdl-icon-btn',
        type: 'button',
        title: '删除记录',
        onclick: () => onDelete(t.id, false),
      }, icon('x', 15)),
    )

    const bytes = t.total_bytes
      ? `${fmtBytes(t.downloaded_bytes)} / ${fmtBytes(t.total_bytes)}`
      : fmtBytes(t.downloaded_bytes)

    const progBlock = isActiveTask(t)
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
            el('span', { dataset: { role: 'prog-left' }, textContent: `${taskStatusLabel(t)} · ${(t.progress || 0).toFixed(1)}%${bytes ? ` (${bytes})` : ''}` }),
            el('span', { dataset: { role: 'prog-right' }, textContent: [t.speed, t.eta ? `剩余 ${t.eta}` : ''].filter(Boolean).join(' · ') }),
          ),
        )
      : null

    const metaParts = [
      t.extractor,
      t.uploader,
      fmtDur(t.duration),
      t.audio_only ? `音频 · ${(t.audio_format || 'm4a').toUpperCase()}` : t.quality,
    ].filter(Boolean)

    return el(
      'div',
      { className: 'vdl-task', dataset: { taskId: t.id } },
      el(
        'div',
        { className: 'vdl-task-top' },
        t.thumbnail ? el('img', { className: 'vdl-thumb-sm', src: t.thumbnail, alt: '', referrerPolicy: 'no-referrer' }) : null,
        el(
          'div',
          { className: 'vdl-task-body' },
          el('div', { className: 'vdl-task-title', textContent: t.title || t.url }),
          el(
            'div',
            { className: 'vdl-meta-line' },
            el('span', { className: `vdl-status-text ${statusTone(t.status)}`, dataset: { role: 'status-chip' }, textContent: taskStatusLabel(t) }),
            metaParts.length > 0 && el('span', { textContent: `· ${metaParts.join(' · ')}` }),
          ),
        ),
        el('div', { className: 'vdl-actions' }, ...actions),
      ),
      progBlock,
      t.error ? el('div', { className: 'vdl-err-box', textContent: t.error }) : null,
      expandedLogs.has(t.id) && t.log_tail?.length ? el('pre', { className: 'vdl-log', textContent: t.log_tail.join('\n') }) : null,
    )
  }

  const render = () => {
    const tasks = (getTasks?.() || []).filter((t) => t.status !== 'completed')
    const hasFailed = tasks.some((t) => t.status === 'failed' || t.status === 'cancelled')
    const lastError = getLastError?.() || ''
    const bar = el(
      'div',
      { className: 'vdl-toolbar' },
      el('span', {
        className: 'vdl-meta-line',
        textContent: lastError
          ? `连接异常：${lastError}`
          : `进行中 ${tasks.filter(isActiveTask).length} 项 · 失败或已取消 ${tasks.filter((t) => !isActiveTask(t)).length} 项`,
      }),
      hasFailed
        ? el('button', {
            className: 'db-btn vdl-btn-sm',
            type: 'button',
            textContent: '清理失败记录',
            onclick: () => api('tasks/clear', { method: 'POST', body: JSON.stringify({ scope: 'failed' }) }).catch((e) => alert(e.message)),
          })
        : null,
    )
    root.replaceChildren(
      bar,
      ...(tasks.length ? tasks.map(renderTaskCard) : [el('div', { className: 'vdl-empty', textContent: '下载队列为空，在上方粘贴链接或在推荐流中点击下载' })]),
    )
  }

  const patchProgress = (task) => {
    const card = root.querySelector(`[data-task-id="${task.id}"]`)
    if (!card) return
    const chip = card.querySelector('[data-role="status-chip"]')
    if (chip) chip.textContent = taskStatusLabel(task)
    const fill = card.querySelector('[data-role="bar-fill"]')
    if (fill) {
      fill.style.width = `${Math.min(100, Math.max(0, task.progress || 0))}%`
      fill.className = `vdl-bar-fill ${task.status === 'merging' ? 'merging' : ''}`
    }
    const left = card.querySelector('[data-role="prog-left"]')
    if (left) {
      const bytes = task.total_bytes
        ? `${fmtBytes(task.downloaded_bytes)} / ${fmtBytes(task.total_bytes)}`
        : fmtBytes(task.downloaded_bytes)
      left.textContent = `${taskStatusLabel(task)} · ${(task.progress || 0).toFixed(1)}%${bytes ? ` (${bytes})` : ''}`
    }
    const right = card.querySelector('[data-role="prog-right"]')
    if (right) {
      right.textContent = [task.speed, task.eta ? `剩余 ${task.eta}` : ''].filter(Boolean).join(' · ')
    }
  }

  render()
  return { node: root, refresh: render, patchProgress }
}
