import { useMemo } from 'react'
import { useApp, useCanWrite } from '../../app/context'
import type { Route } from '../../app/route'
import { Panel, PageHeader, Segmented } from '../../components/ui'
import { ChannelBalancePage } from '../channel-balance/ChannelBalancePage'
import { ErrmonPage } from '../errmon/ErrmonPage'
import { LatmonPage } from '../latmon/LatmonPage'
import { UserBalancePage } from '../userbalance/UserBalancePage'

type ErrorTab = 'errors' | 'latency' | 'billing'
type BalanceTab = 'channel' | 'user'

function EmbeddedLegacyPage({ src, title }: { src: string; title: string }) {
  return (
    <Panel className="min-h-[calc(100vh-15rem)] overflow-hidden" bodyClassName="h-[calc(100vh-15rem)] min-h-[560px]">
      <iframe title={title} src={src} className="h-full min-h-[560px] w-full border-0 bg-[#f3f6fa]" />
    </Panel>
  )
}

export function ErrorMonitoringPage({ route }: { route: Route }) {
  const { navigate } = useApp()
  const canWrite = useCanWrite('error-monitor')
  const tab = useMemo<ErrorTab>(() => {
    if (route.path === '/f/latmon/') return 'latency'
    if (route.path === '/f/billingalert/') return 'billing'
    return 'errors'
  }, [route.path])

  const changeTab = (next: ErrorTab) => {
    if (next === 'latency') navigate('/f/latmon/')
    else if (next === 'billing') navigate('/f/billingalert/')
    else navigate('/f/errmon/')
  }

  return (
    <>
      <PageHeader title="错误监控" description="报错、延迟与扣费异常统一在一个工作区查看和处置。" />
      <Segmented<ErrorTab>
        ariaLabel="错误监控分类"
        value={tab}
        options={[
          ['errors', '报错监控'],
          ['latency', '延迟预警'],
          ['billing', '扣费异常'],
        ]}
        onChange={changeTab}
      />
      {tab === 'errors' && <ErrmonPage route={route} embedded canWriteOverride={canWrite} />}
      {tab === 'latency' && <LatmonPage route={route} embedded canWriteOverride={canWrite} />}
      {tab === 'billing' && <EmbeddedLegacyPage src="/f/billingalert/" title="扣费异常" />}
    </>
  )
}

export function BalanceMonitoringPage({ route }: { route: Route }) {
  const { navigate } = useApp()
  const canWrite = useCanWrite('balance-monitor')
  const tab: BalanceTab = route.path === '/f/userbalance/' ? 'user' : 'channel'

  return (
    <>
      <PageHeader title="余额监控" description="渠道余额和用户余额共用同一入口；站点筛选保留在各自工作区，切换 tab 不丢筛选条件。" />
      <Segmented<BalanceTab>
        ariaLabel="余额监控分类"
        value={tab}
        options={[
          ['channel', '渠道余额'],
          ['user', '用户余额'],
        ]}
        onChange={(next) => navigate(next === 'user' ? '/f/userbalance/' : '/f/datasource/monitor')}
      />
      {tab === 'channel' && <ChannelBalancePage embedded canWriteOverride={canWrite} />}
      {tab === 'user' && <UserBalancePage embedded canWriteOverride={canWrite} />}
    </>
  )
}
