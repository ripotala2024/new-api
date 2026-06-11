import { createFileRoute } from '@tanstack/react-router'
import { ChannelListTable } from '@/features/channel/components/ChannelListTable'

export const Route = createFileRoute('/_app/channel/')({
  component: ChannelPage,
})

function ChannelPage() {
  return (
    <div className="p-6">
      <div className="mb-6">
        <h1 className="text-2xl font-bold text-gray-900">渠道列表</h1>
        <p className="mt-2 text-sm text-gray-600">
          查看所有渠道的探活状态，支持手动探活和恢复操作
        </p>
      </div>
      <ChannelListTable />
    </div>
  )
}
