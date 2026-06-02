import { createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute('/channel/')({
  component: ChannelPage,
})

function ChannelPage() {
  return <h1 className="text-2xl font-bold">渠道管理 (placeholder)</h1>
}
