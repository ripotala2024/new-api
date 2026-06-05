import { createRootRoute, Link, Outlet } from '@tanstack/react-router'
import { TanStackRouterDevtools } from '@tanstack/router-devtools'
import {
  LayoutDashboard,
  Radio,
  LineChart,
  Wallet,
  Key,
  FlaskConical,
  ScrollText,
  Activity,
  Link2,
} from 'lucide-react'
import '../styles/global.css'

const businessNavItems = [
  { to: '/portal', label: '管理门户', icon: LayoutDashboard },
  { to: '/channel', label: '渠道管理', icon: Radio },
  { to: '/dashboard', label: '数据看板', icon: LineChart },
  { to: '/balance', label: '余额管理', icon: Wallet },
  { to: '/token', label: '令牌管理', icon: Key },
  { to: '/modeltest', label: '模型测试', icon: FlaskConical },
] as const

const opsNavItems = [
  { to: '/cron-status', label: 'Cron 状态', icon: Activity },
  { to: '/audit', label: '审计日志', icon: ScrollText },
  { to: '/portal-links', label: 'Portal 管理', icon: Link2 },
] as const

const navLinkCls =
  'flex items-center gap-3 px-3 py-2 rounded-lg text-slate-700 hover:bg-slate-100 transition-colors [&.active]:bg-blue-50 [&.active]:text-blue-600 [&.active]:border-l-2 [&.active]:border-blue-600'

export const Route = createRootRoute({
  component: RootLayout,
})

function RootLayout() {
  return (
    <div className="flex h-screen bg-slate-50">
      <aside className="w-64 bg-white border-r border-slate-200 flex flex-col">
        <div className="p-4 border-b border-slate-200">
          <h1 className="text-xl font-bold text-slate-900">ops-site V1</h1>
        </div>
        <nav className="flex-1 p-4 space-y-6">
          <div className="space-y-1">
            {businessNavItems.map(({ to, label, icon: Icon }) => (
              <Link key={to} to={to} className={navLinkCls}>
                <Icon className="w-5 h-5" />
                <span>{label}</span>
              </Link>
            ))}
          </div>
          <div className="space-y-1">
            <div className="px-3 py-1 text-xs font-semibold text-slate-500 uppercase tracking-wider">
              运维
            </div>
            {opsNavItems.map(({ to, label, icon: Icon }) => (
              <Link key={to} to={to} className={navLinkCls}>
                <Icon className="w-5 h-5" />
                <span>{label}</span>
              </Link>
            ))}
          </div>
        </nav>
      </aside>

      <div className="flex-1 flex flex-col overflow-hidden">
        <header className="h-14 bg-white border-b border-slate-200 flex items-center px-6">
          <span className="text-sm text-slate-600">ops-site V1 开发环境</span>
        </header>
        <main className="flex-1 overflow-auto p-6">
          <Outlet />
        </main>
      </div>

      {import.meta.env.DEV && <TanStackRouterDevtools />}
    </div>
  )
}
