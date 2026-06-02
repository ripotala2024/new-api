import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/balance/')({
  component: BalancePage,
})

function BalancePage() {
  return <h1 className="text-2xl font-bold">余额管理 (placeholder)</h1>
}
