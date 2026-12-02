import { useEffect, useMemo } from 'react'
import { useApp } from '../../app/context'
import type { Route } from '../../app/route'
import { PageHeader, Panel, Segmented } from '../../components/ui'
import { LinkedTab } from './LinkedTab'
import { MonitorSitesTab } from './MonitorSitesTab'
import { OperateTab } from './OperateTab'
import { UpstreamTab } from './UpstreamTab'

export type DatasourceTabKey = 'operate' | 'upstream' | 'linked' | 'ops-linked' | 'monitor-sites'

const TAB_SPECS: ReadonlyArray<{ key: DatasourceTabKey; label: string; permId: string }> = [
  { key: 'operate', label: '运营站点', permId: 'datasource-operate' },
  { key: 'upstream', label: '上游站点', permId: 'datasource-upstream' },
  { key: 'linked', label: '关联系统', permId: 'datasource-linked' },
  { key: 'ops-linked', label: '运维系统', permId: 'datasource-ops' },
  { key: 'monitor-sites', label: '监控站点', permId: 'datasource-monitor-sites' },
]

export function resolveDatasourceTab(path: string): DatasourceTabKey {
  if (path === '/f/datasource/upstream' || path === '/f/datasource/#upstream') return 'upstream'
  if (path === '/f/datasource/linked' || path === '/f/datasource/#linked') return 'linked'
  if (path === '/f/datasource/ops-linked' || path === '/f/datasource/#ops-linked') return 'ops-linked'
  if (path === '/f/datasource/monitor-sites' || path === '/f/datasource/#monitor-sites') return 'monitor-sites'
  return 'operate'
}

export function DatasourcePage({ route }: { route: Route }) {
  const { navigate, levelOf } = useApp()
  const visibleTabs = useMemo(
    () => TAB_SPECS.filter((item) => Boolean(levelOf(item.permId))),
    [levelOf],
  )
  const requestedTab = useMemo(() => resolveDatasourceTab(route.path), [route.path])
  const activeSpec = visibleTabs.find((item) => item.key === requestedTab) ?? visibleTabs[0]
  const tab = activeSpec?.key

  useEffect(() => {
    if (activeSpec && activeSpec.key !== requestedTab) {
      navigate(`/f/datasource/#${activeSpec.key}`)
    }
  }, [activeSpec, requestedTab, navigate])

  function changeTab(next: DatasourceTabKey) {
    navigate(`/f/datasource/#${next}`)
  }

  const options = useMemo<ReadonlyArray<readonly [DatasourceTabKey, string]>>(
    () => visibleTabs.map((item) => [item.key, item.label] as const),
    [visibleTabs],
  )

  const canWriteActive = activeSpec ? levelOf(activeSpec.permId) === 'write' : false

  return (
    <>
      <PageHeader
        title="数据源设置"
        description="统一维护运营站点（含主站凭据与分析站嵌入密钥）、上游站点、关联系统、运维系统与监控站点。"
      />
      {options.length > 0 && tab ? (
        <>
          <Segmented<DatasourceTabKey>
            ariaLabel="数据源设置分类"
            value={tab}
            options={options}
            onChange={changeTab}
          />
          {tab === 'operate' && <OperateTab canWrite={canWriteActive} />}
          {tab === 'upstream' && <UpstreamTab canWrite={canWriteActive} />}
          {tab === 'linked' && <LinkedTab category="linked" canWrite={canWriteActive} />}
          {tab === 'ops-linked' && <LinkedTab category="ops" canWrite={canWriteActive} />}
          {tab === 'monitor-sites' && <MonitorSitesTab canWrite={canWriteActive} />}
        </>
      ) : (
        <Panel bodyClassName="p-6 text-sm text-muted">当前账号没有可访问的数据源设置分类。</Panel>
      )}
    </>
  )
}
