import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/token/')({
  component: TokenPage,
})

function TokenPage() {
  return <h1 className="text-2xl font-bold">令牌管理 (placeholder)</h1>
}
