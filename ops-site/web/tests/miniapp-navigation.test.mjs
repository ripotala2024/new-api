import test from 'node:test'
import assert from 'node:assert/strict'
import { miniappTabs, miniappDefaultPath, miniappActiveTab, miniappMoreGroups, MINIAPP_MORE_PATH, ERROR_OVERVIEW_PATH, canReadErrorOverview, mobileMonitorPath, mobileAnalysisItems, mobileAnalysisNavItem, mobileAnalysisActiveId } from '../src/app/miniapp-nav.ts'

const all = [
  { id: 'analytics-overview', path: '/analytics/embed?page=overview', title: '经营总览', level: 'read' },
  { id: 'error-monitor', path: '/f/latmon/', title: '错误监控', level: 'read' },
  { id: 'balance-monitor', path: '/f/userbalance/', title: '余额监控', level: 'write' },
  { id: 'analytics-logs', path: '/analytics/embed?page=logs', title: '日志查询', level: 'read' },
  { id: 'channel', path: '/f/channel/', title: '渠道管理', level: 'write' },
  { id: 'analytics-error-governance', path: '/analytics/embed?page=error-governance', title: '错误日志清理', level: 'write' },
]
test('fixed six tabs, authorized H5 paths only, assistant reserved', () => {
  const tabs = miniappTabs(all)
  assert.deepEqual(tabs.map(tab => tab.label), ['首页','监控','余额','分析','助手','更多'])
  assert.deepEqual(tabs.slice(0,4).map(tab => tab.path), [all[0].path, ERROR_OVERVIEW_PATH, all[2].path, all[3].path])
  assert.equal(tabs[4].path,'')
  assert.equal(tabs[5].path,MINIAPP_MORE_PATH)
  assert.equal(miniappDefaultPath(all),all[0].path)
  assert.equal(miniappActiveTab('channel'),'more')
  assert.equal(miniappActiveTab('analytics-error-governance'),'more')
  assert.equal(miniappActiveTab('analytics-logs'),'analytics-logs')
})
test('missing permissions do not create synthetic business routes', () => {
  const tabs = miniappTabs([all[2]])
  assert.deepEqual(tabs.map(tab => Boolean(tab.path)),[false,false,true,false,false,true])
  assert.equal(miniappDefaultPath([all[2]]),MINIAPP_MORE_PATH)
  assert.equal(miniappDefaultPath([]),MINIAPP_MORE_PATH)
})
test('more lists only the remaining permission-filtered items', () => {
  const groups = [{ group:'运营',order:1,items:all.slice(0,1) },{ group:'系统',order:2,items:all.slice(1) }]
  assert.deepEqual(miniappMoreGroups(groups),[{ group:'系统',order:2,items:[all[4],all[5]] }])
  assert.equal(groups[1].items.length,5,'input nav stays unchanged')
})

test('analysis combines only authorized log and rank paths', () => {
  const rank = { id:'analytics-rank', path:'/analytics/embed?page=rank', title:'分类排行', level:'read' }
  const logs = all[3]
  assert.deepEqual(mobileAnalysisItems([rank,logs]),[logs,rank])
  assert.equal(miniappTabs([rank,logs])[3].path,logs.path)
  assert.equal(miniappTabs([rank])[3].path,rank.path)
  assert.equal(miniappTabs([])[3].path,'')
  assert.equal(mobileAnalysisNavItem([rank]).title,'分析')
  assert.equal(mobileAnalysisActiveId(rank.id),logs.id)
  assert.equal(miniappActiveTab(rank.id),logs.id)
  assert.deepEqual(miniappMoreGroups([{group:'日志与监控',order:1,items:[rank,logs,all[5]]}]),[{group:'日志与监控',order:1,items:[all[5]]}])
})

test('monitor defaults to overview with errmon read or write, or the existing root grant', () => {
  const normal = all.filter(item => item.id !== 'analytics-error-governance')
  assert.equal(miniappTabs(normal)[1].path, '/f/latmon/')
  assert.equal(mobileMonitorPath(normal, '/f/latmon/'), '/f/latmon/')
  for(const level of ['read','write']){
    assert.equal(miniappTabs(normal,level)[1].path,ERROR_OVERVIEW_PATH)
    assert.equal(mobileMonitorPath(normal,'/f/latmon/',level),ERROR_OVERVIEW_PATH)
    assert.equal(canReadErrorOverview(level),true)
  }
  assert.equal(canReadErrorOverview(''),false)
  assert.equal(canReadErrorOverview('invalid'),false)
  assert.equal(miniappTabs([all[5]],'read')[1].path,'')
  assert.equal(mobileMonitorPath(all, '/f/latmon/'), ERROR_OVERVIEW_PATH)
  assert.equal(miniappTabs([all[5]])[1].path, '')
  assert.equal(miniappTabs(all.map(item => item.id === 'analytics-error-governance' ? {...item, level:'read'} : item))[1].path, '/f/latmon/')
})
