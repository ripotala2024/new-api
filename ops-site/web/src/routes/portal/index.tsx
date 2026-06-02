import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/portal/')({
  component: PortalPage,
})

function PortalPage() {
  return <h1 className="text-2xl font-bold">管理门户 (placeholder)</h1>
}
