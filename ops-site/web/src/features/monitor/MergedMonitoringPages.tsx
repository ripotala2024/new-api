import { useEffect, useMemo } from 'react'
import { useApp } from '../../app/context'
import type { Route } from '../../app/route'
import { PageHeader, Panel, Segmented } from '../../components/ui'
import { BillingAlertPage } from '../billingalert/BillingAlertPage'
import { ChannelBalancePage } from '../channel-balance/ChannelBalancePage'
import { ErrmonPage } from '../errmon/ErrmonPage'
import { LatmonPage } from '../latmon/LatmonPage'
import { UserBalancePage } from '../userbalance/UserBalancePage'

type ErrorTab = 'errors' | 'latency' | 'billing'
type BalanceTab = 'channel' | 'user'

const ERROR_TABS: ReadonlyArray<{ key: ErrorTab; label: string; permId: string; path: string }> = [
  { key: 'errors', label: '报错监控', permId: 'errmon', path: '/f/errmon/' },
  { key: 'latency', label: '延迟预警', permId: 'latmon', path: '/f/latmon/' },
  { key: 'billing', label: '扣费异常', permId: 'billingalert', path: '/f/billingalert/' },
]

const BALANCE_TABS: ReadonlyArray<{ key: BalanceTab; label: string; permId: string; path: string }> = [
  { key: 'channel', label: '渠道余额', permId: 'datasource-monitor', path: '/f/datasource/monitor' },
  { key: 'user', label: '用户余额', permId: 'userbalance', path: '/f/userbalance/' },
]

export function ErrorMonitoringPage({ route }: { route: Route }) {
  const { navigate, levelOf } = useApp()
  const visibleTabs = useMemo(
    () => ERROR_TABS.filter((item) => Boolean(levelOf(item.permId))),
    [levelOf],
  )
  const requestedTab = useMemo<ErrorTab>(() => {
    if (route.path === '/f/latmon/') return 'latency'
    if (route.path === '/f/billingalert/') return 'billing'
    return 'errors'
  }, [route.path])
  const activeTab = visibleTabs.find((item) => item.key === requestedTab) ?? visibleTabs[0]

  useEffect(() => {
    if (activeTab && activeTab.key !== requestedTab) {
      navigate(activeTab.path)
    }
  }, [activeTab, requestedTab, navigate])

  const options = useMemo<ReadonlyArray<readonly [ErrorTab, string]>>(
    () => visibleTabs.map((item) => [item.key, item.label] as const),
    [visibleTabs],
  )

  const changeTab = (next: ErrorTab) => {
    const hit = ERROR_TABS.find((item) => item.key === next)
    if (hit) navigate(hit.path)
  }

  return (
    <>
      <PageHeader title="错误监控" description="报错、延迟与扣费异常统一在一个工作区查看和处置。" />
      {options.length > 0 && activeTab ? (
        <>
          <Segmented<ErrorTab>
            ariaLabel="错误监控分类"
            value={activeTab.key}
            options={options}
            onChange={changeTab}
          />
          {activeTab.key === 'errors' && <ErrmonPage route={route} embedded canWriteOverride={levelOf('errmon') === 'write'} />}
          {activeTab.key === 'latency' && <LatmonPage route={route} embedded canWriteOverride={levelOf('latmon') === 'write'} />}
          {activeTab.key === 'billing' && <BillingAlertPage embedded canWriteOverride={levelOf('billingalert') === 'write'} />}
        </>
      ) : (
        <Panel bodyClassName="p-6 text-sm text-muted">当前账号没有可访问的错误监控子模块。</Panel>
      )}
    </>
  )
}

export function BalanceMonitoringPage({ route }: { route: Route }) {
  const { navigate, levelOf } = useApp()
  const visibleTabs = useMemo(
    () => BALANCE_TABS.filter((item) => Boolean(levelOf(item.permId))),
    [levelOf],
  )
  const requestedTab: BalanceTab = route.path === '/f/userbalance/' ? 'user' : 'channel'
  const activeTab = visibleTabs.find((item) => item.key === requestedTab) ?? visibleTabs[0]

  useEffect(() => {
    if (activeTab && activeTab.key !== requestedTab) {
      navigate(activeTab.path)
    }
  }, [activeTab, requestedTab, navigate])

  const options = useMemo<ReadonlyArray<readonly [BalanceTab, string]>>(
    () => visibleTabs.map((item) => [item.key, item.label] as const),
    [visibleTabs],
  )

  return (
    <>
      <PageHeader title="余额监控" description="渠道余额和用户余额共用同一入口；站点筛选保留在各自工作区，切换 tab 不丢筛选条件。" />
      {options.length > 0 && activeTab ? (
        <>
          <Segmented<BalanceTab>
            ariaLabel="余额监控分类"
            value={activeTab.key}
            options={options}
            onChange={(next) => navigate(next === 'user' ? '/f/userbalance/' : '/f/datasource/monitor')}
          />
          {activeTab.key === 'channel' && <ChannelBalancePage embedded canWriteOverride={levelOf('datasource-monitor') === 'write'} />}
          {activeTab.key === 'user' && <UserBalancePage embedded canWriteOverride={levelOf('userbalance') === 'write'} />}
        </>
      ) : (
        <Panel bodyClassName="p-6 text-sm text-muted">当前账号没有可访问的余额监控子模块。</Panel>
      )}
    </>
  )
}
