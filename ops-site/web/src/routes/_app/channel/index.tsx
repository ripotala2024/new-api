import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { ChannelListTable } from '@/features/channel/components/ChannelListTable'
import {
  DEFAULT_CHANNEL_FILTERS,
  type ChannelFilters,
  type StatusFilter,
} from '@/features/channel/filters'
import { PageHeader } from '@/components/composite/PageHeader'

// 筛选状态进 URL：刷新不丢、可分享、列表↔详情往返保留。
// 默认值（仅启用/全部类型/全部分组/无关键字）不写入 URL，保持地址干净。
type ChannelSearch = {
  kw?: string
  status?: Exclude<StatusFilter, 'enabled'>
  type?: string
  group?: string
}

export const Route = createFileRoute('/_app/channel/')({
  validateSearch: (s: Record<string, unknown>): ChannelSearch => ({
    kw: typeof s.kw === 'string' && s.kw ? s.kw : undefined,
    status: s.status === 'disabled' || s.status === 'all' ? s.status : undefined,
    type: typeof s.type === 'string' && s.type ? s.type : undefined,
    group: typeof s.group === 'string' && s.group ? s.group : undefined,
  }),
  component: ChannelPage,
})

function ChannelPage() {
  const navigate = useNavigate({ from: Route.fullPath })
  const search = Route.useSearch()

  const filters: ChannelFilters = {
    keyword: search.kw ?? DEFAULT_CHANNEL_FILTERS.keyword,
    status: search.status ?? DEFAULT_CHANNEL_FILTERS.status,
    type: search.type ?? DEFAULT_CHANNEL_FILTERS.type,
    group: search.group ?? DEFAULT_CHANNEL_FILTERS.group,
  }

  const handleFiltersChange = (next: ChannelFilters) => {
    navigate({
      search: {
        kw: next.keyword || undefined,
        status: next.status === 'enabled' ? undefined : next.status,
        type: next.type === 'all' ? undefined : next.type,
        group: next.group === 'all' ? undefined : next.group,
      },
      // 每次按键都产生历史记录会污染后退栈，统一 replace
      replace: true,
    })
  }

  return (
    <div className="p-6">
      <PageHeader
        title="渠道列表"
        subtitle="查看所有渠道的探活状态，支持手动探活和恢复操作"
      />
      <ChannelListTable
        filters={filters}
        onFiltersChange={handleFiltersChange}
        onOpenDetail={(id) => navigate({ to: '/channel/$id', params: { id: String(id) } })}
      />
    </div>
  )
}
