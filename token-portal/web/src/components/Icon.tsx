/**
 * 扁平线性图标，迁移自原型 assets/shell.js 的 ICON_PATHS。
 *
 * 为什么不用 @ant-design/icons：原型这套是统一 1.7 描边、24 视口的线性图标，
 * 与 antd 的实心/双色图标混排时粗细和留白不一致。自绘块（.stat-row、.tk-cap）
 * 用本组件，antd 控件内部仍用它自带的图标，两套各自成体系。
 *
 * 描边取 currentColor，颜色由外层 .ico 色类或文字色决定。
 */

import type { ReactElement } from 'react';

export type IconName =
  | 'key'
  | 'user'
  | 'building'
  | 'note'
  | 'wallet'
  | 'coins'
  | 'zap'
  | 'activity'
  | 'check'
  | 'clock'
  | 'timer'
  | 'refresh'
  | 'search'
  | 'inbox'
  | 'file'
  | 'image'
  | 'chart'
  | 'calendar'
  | 'help';

const PATHS: Record<IconName, ReactElement> = {
  key: (
    <path d="M21 2l-2 2m-7.61 7.61a5.5 5.5 0 1 1-7.778 7.778 5.5 5.5 0 0 1 7.777-7.777zM11.39 11.61 15.5 7.5m0 0 3 3L22 7l-3-3" />
  ),
  user: (
    <>
      <path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2" />
      <circle cx="12" cy="7" r="4" />
    </>
  ),
  building: (
    <>
      <path d="M4 21V5a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v16" />
      <path d="M16 9h2a2 2 0 0 1 2 2v10" />
      <path d="M2 21h20" />
      <path d="M8 7h2M8 11h2M8 15h2" />
    </>
  ),
  note: (
    <>
      <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
      <path d="M8 9h8M8 13h5" />
    </>
  ),
  wallet: (
    <>
      <path d="M19 7V5a2 2 0 0 0-2-2H5a2 2 0 0 0 0 4h15a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5" />
      <path d="M17.5 12.5h.01" />
    </>
  ),
  coins: (
    <>
      <circle cx="9" cy="9" r="6" />
      <path d="M18.5 10.6A6 6 0 1 1 11 18.4" />
      <path d="M8 7h1.5v4" />
    </>
  ),
  zap: <path d="M13 2 3 14h8l-1 8 10-12h-8l1-8Z" />,
  activity: <path d="M22 12h-4l-3 9-6-18-3 9H2" />,
  check: (
    <>
      <path d="M22 11.1V12a10 10 0 1 1-5.9-9.1" />
      <path d="M22 4 12 14l-3-3" />
    </>
  ),
  clock: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5l3.5 2" />
    </>
  ),
  timer: (
    <>
      <path d="M10 2h4" />
      <path d="M12 14l3-3" />
      <circle cx="12" cy="14" r="8" />
    </>
  ),
  refresh: (
    <>
      <path d="M21 4v6h-6" />
      <path d="M3 20v-6h6" />
      <path d="M3.5 9a9 9 0 0 1 14.6-3.4L21 10" />
      <path d="M3 14l2.9 2.6A9 9 0 0 0 20.5 15" />
    </>
  ),
  search: (
    <>
      <circle cx="11" cy="11" r="7.5" />
      <path d="M21 21l-4.4-4.4" />
    </>
  ),
  inbox: (
    <>
      <path d="M22 12h-6l-2 3h-4l-2-3H2" />
      <path d="M5.5 5.1 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.5-6.9A2 2 0 0 0 16.8 4H7.2a2 2 0 0 0-1.7 1.1z" />
    </>
  ),
  file: (
    <>
      <path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z" />
      <path d="M14 3v6h6" />
      <path d="M9 13h6M9 17h6" />
    </>
  ),
  image: (
    <>
      <rect x="3" y="3" width="18" height="18" rx="2.5" />
      <circle cx="8.5" cy="8.5" r="1.6" />
      <path d="M21 15l-5-5L5 21" />
    </>
  ),
  chart: <path d="M6 20v-6M12 20V4M18 20v-9" />,
  calendar: (
    <>
      <rect x="3" y="5" width="18" height="16" rx="2.5" />
      <path d="M8 3v4M16 3v4M3 11h18" />
    </>
  ),
  help: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="M9.6 9.4a2.5 2.5 0 1 1 3.4 2.3c-.6.3-1 .9-1 1.6v.2" />
      <path d="M12 17h.01" />
    </>
  ),
};

type Size = '' | 'sm' | 'lg';

export function Icon({ name, size = '' }: { name: IconName; size?: Size }) {
  return (
    <svg className={`ic ${size}`.trim()} viewBox="0 0 24 24" aria-hidden="true">
      {PATHS[name]}
    </svg>
  );
}

/** 带底色方块的图标。tone 决定 currentColor，底色由它混出 12%。 */
export function IconBox({
  name,
  tone = 'brand',
  size = '',
}: {
  name: IconName;
  tone?: 'brand' | 'info' | 'up' | 'warn' | 'dim';
  size?: Size;
}) {
  return (
    <span className={`ico ${tone} ${size}`.trim()}>
      <Icon name={name} size={size} />
    </span>
  );
}
