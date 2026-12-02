import { useMemo } from 'react'
import { useApp, useCanWrite } from '../../app/context'
import type { Route } from '../../app/route'
import { PageHeader, Segmented } from '../../components/ui'
import { LinkedTab } from './LinkedTab'
import { MonitorSitesTab } from './MonitorSitesTab'
import { OperateTab } from './OperateTab'
import { DATASOURCE_NAV_ID } from './types'
import { UpstreamTab } from './UpstreamTab'

export type DatasourceTabKey = 'operate' | 'upstream' | 'linked' | 'ops-linked' | 'monitor-sites'

const TAB_OPTIONS: ReadonlyArray<readonly [DatasourceTabKey, string]> = [
  ['operate', '运营站点'],
  ['upstream', '上游站点'],
  ['linked', '关联系统'],
  ['ops-linked', '运维系统'],
  ['monitor-sites', '监控站点'],
]

export function resolveDatasourceTab(path: string): DatasourceTabKey {
  if (path === '/f/datasource/upstream' || path === '/f/datasource/#upstream') return 'upstream'
  if (path === '/f/datasource/linked' || path === '/f/datasource/#linked') return 'linked'
  if (path === '/f/datasource/ops-linked' || path === '/f/datasource/#ops-linked') return 'ops-linked'
  if (path === '/f/datasource/monitor-sites' || path === '/f/datasource/#monitor-sites') return 'monitor-sites'
  return 'operate'
}

export function DatasourcePage({ route }: { route: Route }) {
  const { navigate } = useApp()
  const canWrite = useCanWrite(DATASOURCE_NAV_ID)
  const tab = useMemo(() => resolveDatasourceTab(route.path), [route.path])

  function changeTab(next: DatasourceTabKey) {
    navigate(next === 'operate' ? '/f/datasource/#operate' : `/f/datasource/#${next}`)
  }

  return (
    <>
      <PageHeader
        title="数据源设置"
        description="统一维护运营站点（含主站凭据与分析站嵌入密钥）、上游站点、关联系统、运维系统与监控站点。"
      />
      <Segmented<DatasourceTabKey>
        ariaLabel="数据源设置分类"
        value={tab}
        options={TAB_OPTIONS}
        onChange={changeTab}
      />
      {tab === 'operate' && <OperateTab canWrite={canWrite} />}
      {tab === 'upstream' && <UpstreamTab canWrite={canWrite} />}
      {tab === 'linked' && <LinkedTab category="linked" canWrite={canWrite} />}
      {tab === 'ops-linked' && <LinkedTab category="ops" canWrite={canWrite} />}
      {tab === 'monitor-sites' && <MonitorSitesTab canWrite={canWrite} />}
    </>
  )
}
