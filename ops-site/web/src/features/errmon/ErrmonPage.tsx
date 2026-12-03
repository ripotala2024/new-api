import { useEffect, useState } from 'react'
import type { Route } from '../../app/route'
import { DETAIL_PATH } from './api'
import { ErrmonDetail } from './ErrmonDetail'
import { ErrmonList, initialListState, type ListState } from './ErrmonList'

// 报错监控：列表 /f/errmon/ 与事件详情 /f/errmon/detail?event=<id> 共用这一个原生页面。
// 本组件在两者之间切换时保持挂载，列表的筛选与页码放在这里，从详情返回时原样恢复。
// 行为基线：docs/superpowers/specs/2026-11-29-ops-site-analytics-ui-parity/errmon.md
export function ErrmonPage({ route, embedded = false, canWriteOverride }: { route: Route; embedded?: boolean; canWriteOverride?: boolean }) {
  const [listState, setListState] = useState<ListState>(initialListState)
  const isDetail = route.path === DETAIL_PATH
  const eventId = isDetail ? (route.query.get('event') ?? '') : ''

  // 列表与详情互相切换时回到页顶，避免停在上一个视图的滚动位置。
  useEffect(() => {
    window.scrollTo(0, 0)
  }, [isDetail, eventId])

  if (isDetail) return <ErrmonDetail key={eventId} eventId={eventId} canWriteOverride={canWriteOverride} />
  return <ErrmonList state={listState} onChange={setListState} embedded={embedded} canWriteOverride={canWriteOverride} />
}
