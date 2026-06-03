import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/_admin/audit')({
  component: () => <h1 className="text-2xl font-bold text-slate-900">审计 (placeholder)</h1>,
})
