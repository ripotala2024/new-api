import { createFileRoute } from '@tanstack/react-router'
import { EmptyState } from '@/components/composite/EmptyState'

export const Route = createFileRoute('/_app/_admin/sql-templates')({
  component: SqlTemplatesPage,
})

function SqlTemplatesPage() {
  return (
    <div>
      <h1 className="mb-4 text-2xl font-bold text-slate-900">SQL 模板</h1>
      <div className="rounded-xl border border-slate-200 bg-white">
        <EmptyState message="建设中（W1 范围）：只读 SQL 模板的浏览与执行。当前可通过后端 bootstrap-sql-templates 命令查看全部模板。" />
      </div>
    </div>
  )
}
