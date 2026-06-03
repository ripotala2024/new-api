import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/_admin/sql-templates')({
  component: () => <h1 className="text-2xl font-bold text-slate-900">SQL 模板 (placeholder)</h1>,
})
