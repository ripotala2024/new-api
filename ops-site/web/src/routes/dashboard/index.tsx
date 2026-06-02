import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/dashboard/')({
  component: DashboardPage,
})

function DashboardPage() {
  return <h1 className="text-2xl font-bold">数据看板 (placeholder)</h1>
}
