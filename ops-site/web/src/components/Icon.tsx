import type { ReactNode } from 'react'

// 线性图标，24×24 视框、1.7 描边，与分析站 Icon 一致；前半部分路径直接取自分析站。
const icons = {
  overview: (
    <>
      <rect x="3" y="3" width="7" height="7" rx="1.5" />
      <rect x="14" y="3" width="7" height="7" rx="1.5" />
      <rect x="3" y="14" width="7" height="7" rx="1.5" />
      <rect x="14" y="14" width="7" height="7" rx="1.5" />
    </>
  ),
  logs: (
    <>
      <path d="M5 3h11l4 4v14H5z" />
      <path d="M15 3v5h5M8 12h9M8 16h9" />
    </>
  ),
  rank: <path d="M4 20V10h4v10M10 20V4h4v16M16 20v-7h4v7M2 20h20" />,
  sync: <path d="M20 7a9 9 0 0 0-15-2L2 8m0-5v5h5M4 17a9 9 0 0 0 15 2l3-3m0 5v-5h-5" />,
  settings: (
    <>
      <circle cx="12" cy="12" r="3" />
      <path d="m9 3-.5 2.5-2 .9L4 5l-2 3.5 2 1.8v2.4l-2 1.8L4 18l2.5-1.4 2 .9L9 20h4l.5-2.5 2-.9L18 18l2-3.5-2-1.8v-2.4l2-1.8L18 5l-2.5 1.4-2-.9L13 3z" />
    </>
  ),
  logout: <path d="M11 4H4v16h7m4-12 4 4-4 4m-6-4h10" />,
  refresh: <path d="M20 11a8 8 0 1 0-2 6m2-12v6h-6" />,
  search: (
    <>
      <circle cx="10" cy="10" r="6" />
      <path d="m15 15 5 5" />
    </>
  ),
  menu: <path d="M4 6h16M4 12h16M4 18h16" />,
  more: <><circle cx="5" cy="12" r="1.5" /><circle cx="12" cy="12" r="1.5" /><circle cx="19" cy="12" r="1.5" /></>,
  person: <><circle cx="12" cy="8" r="4" /><path d="M4 21v-2a8 8 0 0 1 16 0v2" /></>,
  assistant: <><rect x="4" y="6" width="16" height="13" rx="3" /><path d="M12 6V3M8 12h.1M16 12h.1M9 16h6M2 10v5M22 10v5" /></>,
  close: <path d="m6 6 12 12M18 6 6 18" />,
  download: <path d="M12 3v12m-4-4 4 4 4-4M4 16v5h16v-5" />,
  arrow: <path d="M5 12h14m-6-6 6 6-6 6" />,
  back: <path d="M19 12H5m6-6-6 6 6 6" />,
  check: <path d="m5 12 4 4L19 6" />,
  clock: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5l3 2" />
    </>
  ),
  alert: <path d="m12 3 10 18H2zM12 9v4m0 4v.1" />,
  database: (
    <>
      <ellipse cx="12" cy="5" rx="8" ry="3" />
      <path d="M4 5v14c0 4 16 4 16 0V5M4 12c0 4 16 4 16 0" />
    </>
  ),
  chevron: <path d="m9 6 6 6-6 6" />,
  chevronDown: <path d="m6 9 6 6 6-6" />,
  copy: (
    <>
      <rect x="8" y="8" width="12" height="12" rx="2" />
      <path d="M16 8V4H4v12h4" />
    </>
  ),
  shield: (
    <>
      <path d="m12 3 8 3v6c0 5-4 8-8 10-4-2-8-5-8-10V6z" />
      <path d="m8 12 3 3 5-6" />
    </>
  ),
  activity: <path d="M3 12h4l3-8 4 16 3-8h4" />,
  plug: <path d="M9 3v5m6-5v5M6 8h12v3a6 6 0 0 1-12 0zm6 9v4" />,
  inbox: <path d="M3 13h5l1.5 3h5L16 13h5M5 5h14l2 8v6H3v-6z" />,
  wallet: (
    <>
      <path d="M4 6h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4z" />
      <path d="M4 6V5a1 1 0 0 1 1-1h11v2M20 11h-5a2 2 0 0 0 0 4h5" />
    </>
  ),
  card: (
    <>
      <rect x="3" y="5" width="18" height="14" rx="2" />
      <path d="M3 10h18M7 15h4" />
    </>
  ),
  flask: <path d="M9 3h6M10 3v6L4.5 18.5A1.7 1.7 0 0 0 6 21h12a1.7 1.7 0 0 0 1.5-2.5L14 9V3M7.5 15h9" />,
  bell: <path d="M18 16V11a6 6 0 0 0-12 0v5l-2 2h16zM10 21h4" />,
  zap: <path d="M13 2 4 14h7l-1 8 9-12h-7z" />,
  key: (
    <>
      <circle cx="8" cy="15" r="4" />
      <path d="m11 12 9-9m-4 4 3 3m-5-1 2 2" />
    </>
  ),
  gauge: <path d="M4 18a8 8 0 1 1 16 0M12 18l4-6M8 18h8" />,
  trendDown: <path d="m3 7 6 6 4-4 8 8m0-6v6h-6" />,
  code: <path d="m8 7-5 5 5 5m8-10 5 5-5 5M14 4l-4 16" />,
  link: <path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" />,
  server: (
    <>
      <rect x="3" y="4" width="18" height="7" rx="1.5" />
      <rect x="3" y="13" width="18" height="7" rx="1.5" />
      <path d="M7 7.5h.1M7 16.5h.1" />
    </>
  ),
  receipt: <path d="M6 3h12v18l-3-2-3 2-3-2-3 2zM9 8h6M9 12h6M9 16h3" />,
  tool: <path d="M14 6a4 4 0 0 0 5 5l-9 9a2 2 0 0 1-3-3l9-9a4 4 0 0 1-2-2zm1-3 4 4" />,
  plus: <path d="M12 5v14M5 12h14" />,
  edit: <path d="M4 20h4L19 9l-4-4L4 16zm9-13 4 4" />,
  trash: <path d="M4 7h16M9 7V4h6v3m-8 0 1 13h8l1-13M10 11v6m4-6v6" />,
  external: <path d="M14 4h6v6m0-6-9 9M18 14v6H4V6h6" />,
  dot: <circle cx="12" cy="12" r="3" />,
} satisfies Record<string, ReactNode>

export type IconName = keyof typeof icons

export function Icon({ name, size = 18, className }: { name: IconName; size?: number; className?: string }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={className}
    >
      {icons[name]}
    </svg>
  )
}

// 导航项 id → 图标。未登记的功能使用圆点，新增功能不需要改这里也能显示。
const navIcons: Record<string, IconName> = {
  'analytics-overview': 'overview',
  'analytics-rank': 'rank',
  'analytics-bills': 'receipt',
  'analytics-logs': 'logs',
  'analytics-error-governance': 'alert',
  'error-monitor': 'alert',
  'balance-monitor': 'wallet',
  'probe-intelligence': 'activity',
  'probe-availability': 'gauge',
  dashboard: 'activity',
  channel: 'plug',
  logaggr: 'inbox',
  errmon: 'alert',
  billingalert: 'receipt',
  latmon: 'clock',
  tokenaggr: 'key',
  userbalance: 'wallet',
  'datasource-monitor': 'card',
  chquality: 'gauge',
  datasource: 'database',
  logdegrade: 'trendDown',
  logsync: 'sync',
  sqltpl: 'code',
  maintenance: 'tool',
  modeltest: 'flask',
  alert: 'bell',
  benchmark: 'zap',
  'linked-sites': 'link',
  'ops-sites': 'server',
  admin: 'shield',
}

export function navIcon(id: string): IconName {
  return navIcons[id] ?? 'dot'
}
