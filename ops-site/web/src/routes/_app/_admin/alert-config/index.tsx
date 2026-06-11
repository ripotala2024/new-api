import { createFileRoute } from '@tanstack/react-router'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { type ColumnDef } from '@tanstack/react-table'
import { alertApi, type AlertRule, type AlertRuleInput } from '@/features/alert/api'
import { notify } from '@/lib/notify'
import { confirm } from '@/lib/confirm'
import { DataTable } from '@/components/composite/DataTable'
import { Drawer } from '@/components/composite/Drawer'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

export const Route = createFileRoute('/_app/_admin/alert-config/')({
  component: AlertConfigPage,
})

const CHANNELS = ['dingtalk', 'email', 'webhook', 'fallback_email'] as const

function AlertConfigPage() {
  const qc = useQueryClient()
  const { data, isLoading, error } = useQuery({ queryKey: ['alert-rules'], queryFn: alertApi.list })
  const [editing, setEditing] = useState<AlertRule | null | 'new'>(null)

  const createMut = useMutation({
    mutationFn: alertApi.create,
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['alert-rules'] }); setEditing(null) },
    onError: (e: Error) => notify.error(e.message),
  })
  const updateMut = useMutation({
    mutationFn: ({ id, d }: { id: number; d: AlertRuleInput }) => alertApi.update(id, d),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['alert-rules'] }); setEditing(null) },
    onError: (e: Error) => notify.error(e.message),
  })
  const deleteMut = useMutation({
    mutationFn: alertApi.delete,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['alert-rules'] }),
    onError: (e: Error) => notify.error(e.message),
  })

  const handleDelete = async (rule: AlertRule) => {
    const ok = await confirm({
      title: '删除规则',
      message: `确定删除告警规则 "${rule.name}"？`,
      confirmText: '删除',
    })
    if (ok) deleteMut.mutate(rule.id)
  }

  const items = data?.items ?? []

  const columns = useMemo<ColumnDef<AlertRule>[]>(
    () => [
      {
        accessorKey: 'name',
        header: '名称',
        enableSorting: false,
        cell: ({ row }) => <span className="font-mono text-xs">{row.original.name}</span>,
      },
      {
        accessorKey: 'enabled',
        header: '启用',
        enableSorting: false,
        cell: ({ row }) => (
          <Badge variant={row.original.enabled ? 'success' : 'secondary'}>
            {row.original.enabled ? '启用' : '禁用'}
          </Badge>
        ),
      },
      {
        accessorKey: 'kind',
        header: '类型',
        enableSorting: false,
        cell: ({ row }) => <span className="text-slate-600">{row.original.kind}</span>,
      },
      {
        id: 'channels',
        header: '通道',
        enableSorting: false,
        cell: ({ row }) => (
          <div className="flex flex-wrap gap-1">
            {(row.original.channels ?? []).map((ch) => (
              <Badge key={ch} variant="default">{ch}</Badge>
            ))}
          </div>
        ),
      },
      {
        accessorKey: 'dedup_window_sec',
        header: '去重窗口(s)',
        enableSorting: false,
        cell: ({ row }) => <span className="text-slate-600">{row.original.dedup_window_sec}</span>,
      },
      {
        id: 'actions',
        header: '操作',
        enableSorting: false,
        cell: ({ row }) => (
          <div className="flex gap-2">
            <Button variant="link" size="sm" onClick={() => setEditing(row.original)}>编辑</Button>
            <Button variant="link" size="sm" className="text-red-500" onClick={() => handleDelete(row.original)}>删除</Button>
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  )

  return (
    <div className="min-h-screen bg-slate-50 p-8">
      <div className="max-w-5xl mx-auto">
        <div className="flex justify-between items-center mb-6">
          <h1 className="text-2xl font-bold text-slate-900">告警配置</h1>
          <Button onClick={() => setEditing('new')}>新增规则</Button>
        </div>

        <div className="bg-white rounded-lg shadow-sm border border-slate-200 overflow-hidden">
          <DataTable
            columns={columns}
            data={items}
            rowKey={(r) => r.id}
            loading={isLoading}
            error={!!error}
            emptyMessage={error ? '加载失败' : '暂无告警规则'}
          />
        </div>

        <Drawer
          open={editing !== null}
          title={editing === 'new' ? '新增规则' : '编辑规则'}
          onClose={() => setEditing(null)}
          width={384}
        >
          {editing !== null && (
            <RuleForm
              key={editing === 'new' ? 'new' : editing.id}
              rule={editing === 'new' ? null : editing}
              onSave={d => { if (editing === 'new') createMut.mutate(d); else updateMut.mutate({ id: editing.id, d }) }}
              onClose={() => setEditing(null)}
            />
          )}
        </Drawer>
      </div>
    </div>
  )
}

// 系统内约定俗成的规则分类（后端不强约束 kind，仅作筛选标签；
// 用 datalist 给建议防拼写漂移，同时保留自定义空间）
const KIND_SUGGESTIONS = ['error_trend', 'balance', 'cron', 'probe', 'selfcheck']

// 导出供测试直接引用
export function RuleForm({ rule, onSave, onClose }: { rule: AlertRule | null; onSave: (d: AlertRuleInput) => void; onClose: () => void }) {
  const { register, handleSubmit, watch, setValue, formState: { errors } } = useForm<AlertRuleInput>({
    defaultValues: rule ?? { name: '', kind: '', params: '{}', channels: ['dingtalk'], dedup_window_sec: 900, enabled: true },
  })
  const selected = watch('channels') ?? []

  const toggle = (ch: string) => setValue('channels',
    selected.includes(ch) ? selected.filter(c => c !== ch) : [...selected, ch])

  return (
    <form onSubmit={handleSubmit(onSave)} className="space-y-4">
      <div>
        <label className="block text-sm text-slate-600 mb-1">规则名</label>
        <input {...register('name', { required: '规则名必填' })} className="w-full border rounded px-3 py-2 text-sm" />
        {errors.name && <p className="mt-1 text-xs text-red-600">{errors.name.message}</p>}
      </div>
      <div>
        <label className="block text-sm text-slate-600 mb-1">类型</label>
        <input
          {...register('kind', { required: '类型必填' })}
          list="alert-kind-suggestions"
          placeholder="如 error_trend / balance / cron"
          className="w-full border rounded px-3 py-2 text-sm"
        />
        <datalist id="alert-kind-suggestions">
          {KIND_SUGGESTIONS.map((k) => <option key={k} value={k} />)}
        </datalist>
        <p className="mt-1 text-xs text-slate-400">分类标签，用于列表筛选与识别；建议从下拉建议中选择，避免拼写漂移。</p>
        {errors.kind && <p className="mt-1 text-xs text-red-600">{errors.kind.message}</p>}
      </div>
      <div>
        <label className="block text-sm text-slate-600 mb-1">通道</label>
        <div className="flex flex-wrap gap-2">
          {CHANNELS.map(ch => (
            <label key={ch} className="flex items-center gap-1 text-sm">
              <input type="checkbox" checked={selected.includes(ch)} onChange={() => toggle(ch)} />
              {ch}
            </label>
          ))}
        </div>
      </div>
      <div>
        <label className="block text-sm text-slate-600 mb-1">去重窗口（秒）</label>
        <input type="number" {...register('dedup_window_sec', { valueAsNumber: true })} className="w-full border rounded px-3 py-2 text-sm" />
      </div>
      <div>
        <label className="block text-sm text-slate-600 mb-1">参数（JSON，不含 secret）</label>
        <textarea
          {...register('params', {
            validate: (v) => {
              if (!v || !v.trim()) return true
              try {
                JSON.parse(v)
                return true
              } catch {
                return '参数不是合法的 JSON'
              }
            },
          })}
          rows={3}
          className="w-full border rounded px-3 py-2 text-sm font-mono"
        />
        {errors.params && <p className="mt-1 text-xs text-red-600">{errors.params.message}</p>}
      </div>
      <div className="p-3 bg-amber-50 rounded text-xs text-amber-700">
        钉钉 webhook secret / SMTP 密码等凭据由运维通过 secret-store 注入（暂无管理页面）。
      </div>
      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" {...register('enabled')} />
        启用
      </label>
      <div className="flex gap-2 pt-2">
        <button type="submit" className="flex-1 bg-blue-600 text-white py-2 rounded text-sm hover:bg-blue-700">保存</button>
        <button type="button" onClick={onClose} className="flex-1 border py-2 rounded text-sm hover:bg-slate-50">取消</button>
      </div>
    </form>
  )
}
