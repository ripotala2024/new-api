import { createFileRoute } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { useForm } from 'react-hook-form'
import { type ColumnDef } from '@tanstack/react-table'
import { JsonView, allExpanded, defaultStyles } from 'react-json-view-lite'
import 'react-json-view-lite/dist/index.css'
import { useAuditLogs, type AuditLogItem, type ListAuditLogsRequest } from '@/api/audit'
import { DataTable } from '@/components/composite/DataTable'
import { Pagination } from '@/components/composite/Pagination'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

export const Route = createFileRoute('/_app/audit/')({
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
  const { register, handleSubmit, reset } = useForm<ListAuditLogsRequest>()
  const [filter, setFilter] = useState<ListAuditLogsRequest>({ limit: PAGE_SIZE, offset: 0 })
  const [offset, setOffset] = useState(0)
  const [expandedId, setExpandedId] = useState<number | null>(null)

  const { data, isLoading, error } = useAuditLogs({ ...filter, offset, limit: PAGE_SIZE })

  const onSubmit = (values: ListAuditLogsRequest) => {
    setOffset(0)
    setFilter({ ...values, limit: PAGE_SIZE, offset: 0 })
  }

  const doReset = () => { reset(); setFilter({ limit: PAGE_SIZE, offset: 0 }); setOffset(0) }

  const total = data?.total ?? 0
  const currentPage = Math.floor(offset / PAGE_SIZE) + 1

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
          onChange={(p) => setOffset((p - 1) * PAGE_SIZE)}
        />
      )}
    </div>
  )
}
