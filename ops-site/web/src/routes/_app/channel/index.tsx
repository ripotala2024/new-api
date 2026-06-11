import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { ChannelListTable } from '@/features/channel/components/ChannelListTable'
import { PageHeader } from '@/components/composite/PageHeader'

export const Route = createFileRoute('/_app/channel/')({
  component: ChannelPage,
})

function ChannelPage() {
  const navigate = useNavigate()
  return (
    <div className="p-6">
      <PageHeader
        title="渠道列表"
        subtitle="查看所有渠道的探活状态，支持手动探活和恢复操作"
      />
      <ChannelListTable
        onOpenDetail={(id) => navigate({ to: '/channel/$id', params: { id: String(id) } })}
      />
    </div>
  )
}
