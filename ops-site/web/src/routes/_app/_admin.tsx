import { createFileRoute, Outlet } from '@tanstack/react-router'

export const Route = createFileRoute('/_app/_admin')({
  component: () => (
    <div className="space-y-4">
      <div className="border-b border-slate-200 pb-2">
        <span className="text-xs font-semibold text-slate-500 uppercase tracking-wider">运维子页</span>
      </div>
      <Outlet />
    </div>
  ),
})
