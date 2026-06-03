import { createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { JsonView, allExpanded, defaultStyles } from 'react-json-view-lite'
import 'react-json-view-lite/dist/index.css'
import { useAuditLogs, type AuditLogItem, type ListAuditLogsRequest } from '../../api/audit'

export const Route = createFileRoute('/audit/')({
  component: AuditPage,
})

const PAGE_SIZE = 50

const KIND_COLORS: Record<string, string> = {
  user: 'bg-blue-100 text-blue-800',
  auto: 'bg-yellow-100 text-yellow-800',
  system: 'bg-gray-100 text-gray-700',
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

  const totalPages = data ? Math.ceil(data.total / PAGE_SIZE) : 0
  const currentPage = Math.floor(offset / PAGE_SIZE) + 1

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
        <button type="submit" className="px-4 py-1.5 bg-blue-600 text-white rounded text-sm hover:bg-blue-700">查询</button>
        <button type="button" onClick={doReset} className="px-4 py-1.5 bg-slate-100 text-slate-700 rounded text-sm hover:bg-slate-200">重置</button>
      </form>

      <div className="bg-white rounded-lg border border-slate-200 overflow-hidden">
        {isLoading && <div className="p-8 text-center text-slate-500">加载中...</div>}
        {error && <div className="p-8 text-center text-red-500">加载失败</div>}
        {!isLoading && data?.items.length === 0 && (
          <div className="p-12 text-center text-slate-500">
            <p className="mb-3">暂无审计记录，调整筛选条件试试</p>
            <button onClick={doReset} className="px-4 py-1.5 bg-slate-100 rounded text-sm">重置</button>
          </div>
        )}
        {data && data.items.length > 0 && (
          <table className="w-full">
            <thead className="bg-slate-50 text-left text-xs text-slate-500 uppercase">
              <tr>
                <th className="px-4 py-3">时间</th>
                <th className="px-4 py-3">Actor</th>
                <th className="px-4 py-3">对象</th>
                <th className="px-4 py-3">动作</th>
                <th className="px-4 py-3 w-20">详情</th>
              </tr>
            </thead>
            <tbody>
              {data.items.map((item: AuditLogItem) => [
                <tr key={item.id} className="border-t border-slate-100 hover:bg-slate-50 text-sm">
                  <td className="px-4 py-3 font-mono text-xs text-slate-500">{new Date(item.ts).toLocaleString()}</td>
                  <td className="px-4 py-3">
                    <span className={`inline-block px-2 py-0.5 rounded text-xs font-medium mr-1 ${KIND_COLORS[item.actor_kind] ?? 'bg-gray-100'}`}>
                      {item.actor_kind}
                    </span>
                    <span className="font-mono text-xs">{item.actor}</span>
                  </td>
                  <td className="px-4 py-3 font-mono text-xs">{item.object_type}:{item.object_id}</td>
                  <td className="px-4 py-3 font-mono text-xs">{item.action}</td>
                  <td className="px-4 py-3">
                    {(item.before_json || item.after_json) && (
                      <button onClick={() => setExpandedId(expandedId === item.id ? null : item.id)}
                        className="text-blue-600 hover:underline text-xs">
                        {expandedId === item.id ? '收起' : '展开'}
                      </button>
                    )}
                  </td>
                </tr>,
                expandedId === item.id && (
                  <tr key={`${item.id}-detail`} className="bg-slate-50">
                    <td colSpan={5} className="px-4 py-4">
                      <div className="grid grid-cols-2 gap-4">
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
                    </td>
                  </tr>
                )
              ])}
            </tbody>
          </table>
        )}
      </div>

      {data && data.total > 0 && (
        <div className="flex items-center justify-between mt-4 text-sm text-slate-600">
          <span>共 {data.total} 条 / 第 {currentPage} / {totalPages} 页</span>
          <div className="flex gap-2">
            <button disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
              className="px-3 py-1 border rounded disabled:opacity-40 hover:bg-slate-50">上一页</button>
            <button disabled={currentPage >= totalPages} onClick={() => setOffset(offset + PAGE_SIZE)}
              className="px-3 py-1 border rounded disabled:opacity-40 hover:bg-slate-50">下一页</button>
          </div>
        </div>
      )}
    </div>
  )
}
