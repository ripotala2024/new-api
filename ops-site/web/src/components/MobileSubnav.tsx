import { useApp } from '../app/context'
import { useNarrow } from '../lib/useMediaQuery'
import { Segmented } from './ui'

// 窄屏二级分段：把同一底部入口下的两个页面并排切换（旧外壳的 OpsSubview 分段条），
// 例如「渠道余额 | 用户余额」「报错监控 | 延迟预警」。宽屏不显示；当前账号可访问的项
// 少于 2 个时也不显示。点击切换为外壳内导航。
export type SubnavItem = { navId: string; path: string; label: string }

export function MobileSubnav({ items, current }: { items: SubnavItem[]; current: string }) {
  const narrow = useNarrow()
  const { levelOf, navigate } = useApp()
  const visible = items.filter((item) => levelOf(item.navId) !== '')
  if (!narrow || visible.length < 2) return null
  return (
    <Segmented
      ariaLabel="切换页面"
      className="w-full [&>button]:flex-1"
      value={current}
      options={visible.map((item) => [item.navId, item.label] as const)}
      onChange={(navId) => {
        const target = visible.find((item) => item.navId === navId)
        if (target && navId !== current) navigate(target.path)
      }}
    />
  )
}

export const balanceSubnav: SubnavItem[] = [
  { navId: 'datasource-monitor', path: '/f/datasource/monitor', label: '渠道余额' },
  { navId: 'userbalance', path: '/f/userbalance/', label: '用户余额' },
]

export const errorSubnav: SubnavItem[] = [
  { navId: 'errmon', path: '/f/errmon/', label: '报错监控' },
  { navId: 'latmon', path: '/f/latmon/', label: '延迟预警' },
]
