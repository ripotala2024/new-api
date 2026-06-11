import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEffect, useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { type ColumnDef } from '@tanstack/react-table'
import { JsonView, allExpanded, defaultStyles } from 'react-json-view-lite'
import 'react-json-view-lite/dist/index.css'
import { useAuditLogs, type AuditLogItem, type ListAuditLogsRequest } from '@/api/audit'
import { DataTable } from '@/components/composite/DataTable'
import { Pagination } from '@/components/composite/Pagination'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

// 筛选与分页全部进 URL：审计场景「把这条查询发给同事」是高频动作，
// 链接即查询；刷新/前进后退均不丢状态。
type AuditSearch = {
  actor?: string
  actor_kind?: string
  object_type?: string
  action?: string
  from?: string
  to?: string
  page?: number
}

const str = (v: unknown): string | undefined =>
  typeof v === 'string' && v ? v : undefined

export const Route = createFileRoute('/_app/audit/')({
  validateSearch: (s: Record<string, unknown>): AuditSearch => ({
    actor: str(s.actor),
    actor_kind: str(s.actor_kind),
    object_type: str(s.object_type),
    action: str(s.action),
    from: str(s.from),
    to: str(s.to),
    page: s.page ? Number(s.page) : undefined,
  }),
  component: AuditPage,
})

const PAGE_SIZE = 50

const KIND_VARIANT: Record<string, 'default' | 'warning' | 'secondary'> = {
  user: 'default',
  auto: 'warning',
  system: 'secondary',
}

function parseJSON(s: string): object | null {
  if (!s) return null
  try { return JSON.parse(s) } catch { return null }
}

export default function AuditPage() {
  const search = Route.useSearch()
  const navigate = useNavigate({ from: Route.fullPath })
  const { register, handleSubmit, reset } = useForm<ListAuditLogsRequest>({
    defaultValues: {
      actor: search.actor ?? '',
      actor_kind: search.actor_kind ?? '',
      object_type: search.object_type ?? '',
      action: search.action ?? '',
      from: search.from ?? '',
      to: search.to ?? '',
    },
  })
  const [expandedId, setExpandedId] = useState<number | null>(null)

  // 前进/后退切换 URL 时同步表单输入
  useEffect(() => {
    reset({
      actor: search.actor ?? '',
      actor_kind: search.actor_kind ?? '',
      object_type: search.object_type ?? '',
      action: search.action ?? '',
      from: search.from ?? '',
      to: search.to ?? '',
    })
  }, [search.actor, search.actor_kind, search.object_type, search.action, search.from, search.to, reset])

  const currentPage = search.page ?? 1
  const offset = (currentPage - 1) * PAGE_SIZE

  const { data, isLoading, error } = useAuditLogs({
    actor: search.actor,
    actor_kind: search.actor_kind,
    object_type: search.object_type,
    action: search.action,
    from: search.from,
    to: search.to,
    offset,
    limit: PAGE_SIZE,
  })

  const onSubmit = (values: ListAuditLogsRequest) => {
    navigate({
      search: {
        actor: values.actor || undefined,
        actor_kind: values.actor_kind || undefined,
        object_type: values.object_type || undefined,
        action: values.action || undefined,
        from: values.from || undefined,
        to: values.to || undefined,
        page: undefined,
      },
    })
  }

  const doReset = () => { reset({ actor: '', actor_kind: '', object_type: '', action: '', from: '', to: '' }); navigate({ search: {} }) }

  const total = data?.total ?? 0

  const columns = useMemo<ColumnDef<AuditLogItem>[]>(
    () => [
      {
        accessorKey: 'ts',
        header: '时间',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="font-mono text-xs text-slate-500">{new Date(row.original.ts).toLocaleString()}</span>
        ),
      },
      {
        accessorKey: 'actor',
        header: 'Actor',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="flex items-center gap-1">
            <Badge variant={KIND_VARIANT[row.original.actor_kind] ?? 'secondary'}>
              {row.original.actor_kind}
            </Badge>
            <span className="font-mono text-xs">{row.original.actor}</span>
          </span>
        ),
      },
      {
        id: 'object',
        header: '对象',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="font-mono text-xs">{row.original.object_type}:{row.original.object_id}</span>
        ),
      },
      {
        accessorKey: 'action',
        header: '动作',
        enableSorting: false,
        cell: ({ row }) => <span className="font-mono text-xs">{row.original.action}</span>,
      },
      {
        id: 'detail',
        header: '详情',
        enableSorting: false,
        cell: ({ row }) =>
          (row.original.before_json || row.original.after_json) ? (
            <Button
              variant="link"
              size="sm"
              onClick={() => setExpandedId((cur) => (cur === row.original.id ? null : row.original.id))}
            >
              {expandedId === row.original.id ? '收起' : '展开'}
            </Button>
          ) : null,
      },
    ],
    [expandedId],
  )

  return (
    <div className="p-8 max-w-7xl mx-auto">
      <h1 className="text-2xl font-bold text-slate-900 mb-6">审计日志</h1>

      <form onSubmit={handleSubmit(onSubmit)} className="flex flex-wrap gap-3 mb-6 bg-white p-4 rounded-lg border border-slate-200">
        <input {...register('actor')} placeholder="Actor" className="border rounded px-3 py-1.5 text-sm w-48" />
        <select {...register('actor_kind')} className="border rounded px-3 py-1.5 text-sm">
          <option value="">全部类型</option>
          <option value="user">user</option>
          <option value="auto">auto</option>
          <option value="system">system</option>
        </select>
        <input {...register('object_type')} placeholder="Object Type" className="border rounded px-3 py-1.5 text-sm w-36" />
        <input {...register('action')} placeholder="Action" className="border rounded px-3 py-1.5 text-sm w-40" />
        <input {...register('from')} type="datetime-local" className="border rounded px-3 py-1.5 text-sm" />
        <input {...register('to')} type="datetime-local" className="border rounded px-3 py-1.5 text-sm" />
        <Button type="submit">查询</Button>
        <Button type="button" variant="secondary" onClick={doReset}>重置</Button>
      </form>

      <div className="bg-white rounded-lg border border-slate-200 overflow-hidden">
        <DataTable
          columns={columns}
          data={data?.items ?? []}
          rowKey={(r) => r.id}
          loading={isLoading}
          error={!!error}
          emptyMessage={error ? '加载失败' : '暂无审计记录，调整筛选条件试试'}
          expandedKey={expandedId}
          renderSubRow={(item) => (
            <div className="grid grid-cols-2 gap-4 px-4 py-4">
              <div>
                <p className="text-xs font-semibold text-slate-500 mb-2">Before</p>
                {parseJSON(item.before_json)
                  ? <JsonView data={parseJSON(item.before_json)!} shouldExpandNode={allExpanded} style={defaultStyles} />
                  : <span className="text-xs text-slate-400">（无）</span>}
              </div>
              <div>
                <p className="text-xs font-semibold text-slate-500 mb-2">After</p>
                {parseJSON(item.after_json)
                  ? <JsonView data={parseJSON(item.after_json)!} shouldExpandNode={allExpanded} style={defaultStyles} />
                  : <span className="text-xs text-slate-400">（无）</span>}
              </div>
            </div>
          )}
        />
      </div>

      {total > 0 && (
        <Pagination
          page={currentPage}
          pageSize={PAGE_SIZE}
          total={total}
          onChange={(p) => navigate({ search: { ...search, page: p === 1 ? undefined : p } })}
        />
      )}
    </div>
  )
}
