import { Link } from '@tanstack/react-router';
import {
  LayoutDashboard, Radio, LineChart, Wallet, Key, FlaskConical,
  ScrollText, Activity, Link2, BellRing, Database,
} from 'lucide-react';

const businessNavItems = [
  { to: '/portal', label: '管理门户', icon: LayoutDashboard },
  { to: '/channel', label: '渠道管理', icon: Radio },
  { to: '/dashboard', label: '数据看板', icon: LineChart },
  { to: '/balance', label: '余额管理', icon: Wallet },
  { to: '/token', label: '令牌管理', icon: Key },
  { to: '/modeltest', label: '模型测试', icon: FlaskConical },
] as const;

const opsNavItems = [
  { to: '/cron-status', label: 'Cron 状态', icon: Activity },
  { to: '/audit', label: '审计日志', icon: ScrollText },
  { to: '/portal-links', label: 'Portal 管理', icon: Link2 },
  { to: '/alert-config', label: '告警配置', icon: BellRing },
  { to: '/sql-templates', label: 'SQL 模板', icon: Database },
] as const;

const navCls =
  'flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium text-slate-600 transition-colors hover:bg-blue-50 hover:text-slate-900 [&.active]:bg-blue-50 [&.active]:text-blue-600 [&.active]:border-l-2 [&.active]:border-blue-600';

export function Sidebar() {
  return (
    <aside className="flex w-60 flex-col border-r border-slate-200 bg-white">
      <div className="flex items-center gap-3 border-b border-slate-200 p-5">
        <div className="h-9 w-9 rounded-lg bg-gradient-to-br from-blue-600 to-blue-700" />
        <div>
          <div className="text-sm font-semibold text-slate-900">运管平台</div>
          <div className="text-[11px] text-slate-500">Operations Center</div>
        </div>
      </div>
      <nav className="flex-1 space-y-6 p-4">
        <div className="space-y-1">
          {businessNavItems.map(({ to, label, icon: Icon }) => (
            <Link key={to} to={to} className={navCls}><Icon className="h-5 w-5" /><span>{label}</span></Link>
          ))}
        </div>
        <div className="space-y-1">
          <div className="px-3 py-1 text-xs font-semibold uppercase tracking-wider text-slate-500">运维</div>
          {opsNavItems.map(({ to, label, icon: Icon }) => (
            <Link key={to} to={to} className={navCls}><Icon className="h-5 w-5" /><span>{label}</span></Link>
          ))}
        </div>
      </nav>
    </aside>
  );
}
