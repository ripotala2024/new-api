import React, { useEffect, useRef, useState } from 'react'
import { formatBytes } from './ResourceDiagnostics'

const path = '/admin/backup/task'

export const backupTaskErrors: Record<string, string> = {
  BACKUP_BUSY: '备份入口被占用，请查看「备份任务」中的占用操作。',
  BACKUP_TASK_NOT_ACTIVE: '该备份任务已结束或已切换，请刷新状态。',
  BACKUP_TASK_NOT_RETRYABLE: '该备份任务已更新或不再可重试。',
  BACKUP_TASK_PUBLISHING: '已开始发布备份，不能再取消。',
  BACKUP_SNAPSHOT_CHANGED: '原快照不再是当前快照，请重新发起最新快照的备份。',
  BACKUP_SNAPSHOT_INCOMPLETE: '当前快照含历史导入断点，请等待完整快照发布后再做对象备份。',
  BACKUP_TIMEOUT: '备份超过执行时限，请核查存储与网络状态后重试。',
  BACKUP_OBJECT_LOOKUP_FAILED: '无法检查 OSS 对象，请核查地址、网络及读取权限。',
  BACKUP_OBJECT_UPLOAD_FAILED: '对象上传失败，请核查存储写入权限、配额及网络。',
  BACKUP_VERIFY_FAILED: '归档、快照清单或对象校验失败，请检查任务停止阶段。',
  BACKUP_PUBLISH_FAILED: '备份发布或记录写入未确认。请先检查目标存储是否已有本轮备份，再决定是否重试。',
  BACKUP_DISK_BUDGET: '备份暂存预算或磁盘保留空间不足。',
  BACKUP_ARCHIVE_LIMIT: '备份超出文件、清单或大小限制。',
  BACKUP_CANCELED: '备份已取消。',
  BACKUP_FAILED: '备份失败，请核查快照、存储配置和服务日志。',
}

const operations: Record<string, string> = {
  backup_task: '后台备份', backup: '同步接口备份', backup_verify: '归档校验',
  backup_restore: '恢复操作', backup_delete: '删除备份', pg_maintenance: 'PG 维护',
}
const phases: Record<string, string> = {
  preparing: '扫描快照文件', hashing: '计算本地文件摘要', checking_objects: '检查 OSS 对象',
  uploading_object: '上传新对象', verifying_upload: '读回校验新对象', verifying_object: '校验可复用对象',
  packing: '打包归档', verifying_archive: '校验归档', publishing: '发布备份并写入记录', done: '备份完成',
}
const states = { running: '运行中', canceling: '取消中', success: '成功', failed: '失败', canceled: '已取消' }
const stamp = (value: number) => new Date(value * 1000).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })
const count = (value: number) => value.toLocaleString('zh-CN')

type BackupTask = {
  id: string
  snapshot_id: string
  format: 'archive' | 'objects'
  state: keyof typeof states
  phase: string
  started: number
  updated: number
  finished?: number
  error?: string
  backup_id?: string
  total_files: number
  hashed_files: number
  processed_files: number
  uploaded_files: number
  reused_files: number
  remaining_files: number
  unclassified_files: number
  pending_upload_files: number
  uploaded_bytes: number
  reused_bytes: number
}
type TaskStatus = {
  active: { kind: string; started: number; task_id?: string } | null
  task: BackupTask | null
}

export function useBackupTask(
  api: (path: string, options?: RequestInit) => Promise<TaskStatus>,
  post: (path: string, body: Record<string, string>) => Promise<BackupTask>,
  reportError: (message: string) => void,
) {
  const [status, setStatus] = useState<TaskStatus | null>(null)
  const [statusError, setStatusError] = useState('')
  const [busy, setBusy] = useState(false)
  const alive = useRef(false)
  const changing = useRef(false)
  const request = useRef<AbortController | null>(null)

  async function refresh() {
    if (request.current || changing.current) return
    const controller = new AbortController()
    request.current = controller
    try {
      const view = await api(path, { signal: controller.signal })
      if (!controller.signal.aborted) {
        setStatus(view)
        setStatusError('')
      }
    } catch (err) {
      if (!controller.signal.aborted) {
        setStatusError(err instanceof Error ? err.message : '请求失败')
      }
    } finally {
      if (request.current === controller) request.current = null
    }
  }

  useEffect(() => {
    alive.current = true
    void refresh()
    const timer = window.setInterval(refresh, 1500)
    return () => {
      alive.current = false
      window.clearInterval(timer)
      request.current?.abort()
      request.current = null
    }
  }, [])

  async function change(suffix: string, body: Record<string, string>) {
    if (changing.current) return
    changing.current = true
    setBusy(true)
    // 不让先发出的查询用旧状态覆盖提交或取消结果。
    request.current?.abort()
    request.current = null
    try {
      const task = await post(path + suffix, body)
      if (alive.current) {
        setStatus({ task, active: { kind: 'backup_task', started: task.started, task_id: task.id } })
        setStatusError('')
      }
    } catch (err) {
      if (alive.current) reportError(err instanceof Error ? err.message : '操作失败')
    } finally {
      changing.current = false
      if (alive.current) {
        setBusy(false)
        void refresh()
      }
    }
  }

  return {
    status, statusError, busy, refresh,
    start: (format: string) => change('', { snapshot_id: 'latest', format }),
    cancel: (id: string) => change(`/${encodeURIComponent(id)}/cancel`, {}),
    retry: (id: string) => change(`/${encodeURIComponent(id)}/retry`, {}),
  }
}

type PanelProps = {
  controller: ReturnType<typeof useBackupTask>
  currentSnapshot?: string
  disabled: boolean
  Panel: React.ComponentType<any>
  Btn: React.ComponentType<any>
  Badge: React.ComponentType<any>
}

export default function BackupTaskPanel({ controller, currentSnapshot, disabled, Panel, Btn, Badge }: PanelProps) {
  const { status, statusError, busy, refresh, cancel, retry } = controller
  const activity = status?.active
  const task = status?.task
  const taskActive = task?.state === 'running' || task?.state === 'canceling'
  const title = taskActive ? '当前备份' : '最近一次后台备份'
  const blocked = disabled || busy || !!statusError
  const retryable = task?.state === 'failed' || task?.state === 'canceled'
  const snapshotChanged = !!currentSnapshot && currentSnapshot !== task?.snapshot_id
  const hashing = task?.phase === 'hashing'
  const measured = hashing ? task.hashed_files : (task?.processed_files ?? 0)
  const total = task?.total_files ?? 0
  const percent = total ? Math.floor(100 * measured / total) : 0
  const progressLabel = hashing ? '本地摘要进度' : '文件处理进度'

  return <Panel title="备份任务" extra={<Btn icon="refresh" onClick={refresh} disabled={busy}>刷新任务状态</Btn>}>
    <div className="space-y-3 p-5 text-sm">
      {statusError && <p role="alert" className="text-rose-700">无法读取最新任务状态：{statusError}。下方可能是旧状态。</p>}
      {!status && !statusError && <p role="status" className="text-muted">正在读取备份状态…</p>}
      {activity && !activity.task_id && <p role="status" className="rounded-lg border border-amber-200 bg-amber-50 p-3 text-amber-900">
        当前占用：{operations[activity.kind] || '其他维护操作'} · 开始于 {stamp(activity.started)}。
      </p>}
      {status && !activity && <p className="text-muted">当前没有占用备份入口的操作。</p>}
      {task && <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <strong>{title} · {task.format === 'objects' ? '对象增量' : 'tar.gz 归档'}</strong>
          <span role="status"><Badge tone={task.state === 'success' ? 'good' : task.state === 'failed' ? 'bad' : taskActive ? 'warn' : 'neutral'}>{states[task.state]}</Badge></span>
          {taskActive && task.phase !== 'publishing' && <Btn danger disabled={blocked || task.state === 'canceling'} onClick={() => cancel(task.id)}>取消备份</Btn>}
          {retryable && <Btn disabled={blocked || !!activity || snapshotChanged} onClick={() => retry(task.id)}>重试原快照</Btn>}
        </div>
        <p className="break-all text-xs text-muted">快照 {task.snapshot_id} · 任务 {task.id}</p>
        <p className="text-xs leading-6 text-muted">开始：{stamp(task.started)} · 最近更新：{stamp(task.updated)}{task.finished ? ` · 结束：${stamp(task.finished)}` : ''}</p>
        <p>{task.state === 'failed' || task.state === 'canceled' ? '停止阶段：' : '当前阶段：'}{phases[task.phase] || task.phase}</p>
        {total > 0 ? <div className="space-y-1">
          <label className="block text-xs text-muted">
            {progressLabel}：{count(measured)} / {count(total)}（{percent}%）
            <progress className="block h-2 w-full accent-accent" max={total} value={measured} />
          </label>
          <p>文件总数 {count(total)} · 已处理 {count(task.processed_files)} · 剩余 {count(task.remaining_files)}</p>
          {task.format === 'objects' && <>
            <p>新上传并校验 {count(task.uploaded_files)}（{formatBytes(task.uploaded_bytes)}） · 复用 {count(task.reused_files)}（{formatBytes(task.reused_bytes)}）</p>
            <p className="text-xs text-muted">确认待上传 {count(task.pending_upload_files)} · 尚未判断是否需上传 {count(task.unclassified_files)}</p>
          </>}
        </div> : <p className="text-xs text-muted">扫描完成后显示文件总数和进度。</p>}
        {taskActive && task.phase === 'publishing' && <p className="text-xs text-muted">文件已处理完，仍在发布备份。此阶段不再接受取消。</p>}
        {task.error && <p role={task.state === 'failed' ? 'alert' : undefined} className={task.state === 'failed' ? 'text-rose-700' : 'text-muted'}>{backupTaskErrors[task.error] || '备份未完成，请检查服务日志。'}</p>}
        {retryable && snapshotChanged && <p className="text-xs text-muted">当前快照已更新。可点击「立即备份」备份最新快照；对象模式仍可复用未变化的对象。</p>}
        {retryable && task.format === 'objects' && !snapshotChanged && <p className="text-xs text-muted">重试会按完整对象校验和复用，不会续传未完成对象的字节。</p>}
      </div>}
    </div>
  </Panel>
}
