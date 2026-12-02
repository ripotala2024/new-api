import { useState } from 'react'
import { useApp, useCanWrite } from '../../app/context'
import { Btn, ErrorBanner, Panel, Segmented, cx } from '../../components/ui'
import { getJSON } from '../../lib/api'
import { useRemote } from '../../lib/useRemote'
import { ChannelsTab, ImpactTab, TraceTab } from './DetailTabs'
import { LIST_PATH, NAV_ID, READONLY_TITLE, eventURL } from './api'
import { fmtShort, fmtTime } from './format'
import { LogDrawer, useLogDrawer } from './LogDrawer'
import { Duration, HandleModal, LiveBadge, ReadonlyNote, Stat, StatusBadge, useReopenEvent } from './shared'
import type { ErrEvent, ErrorLog, Paged } from './types'

// 报错事件详情（外壳内路由 /f/errmon/detail?event=<id>，钉钉告警链接经 Go 重定向进来）。
// 行为基线：对等清单第二部分。

type TabKey = 't1' | 't3' | 't4'

const tabOptions = [
  ['t1', '① 本次调用链'],
  ['t3', '② 影响范围'],
  ['t4', '③ 渠道情况'],
] as const

function Timeline({ ev }: { ev: ErrEvent }) {
  const entries = [
    { dot: 'bg-rose-500', title: '事件创建', time: ev.first_seen, desc: `首条业务站报错日志触发，合并键 ${ev.merge_key}` },
    {
      dot: 'bg-sky-500',
      title: '最近一次报错',
      time: ev.last_seen,
      desc: `累计 ${ev.log_count} 条报错日志 · ${ev.call_count} 次调用 · ${ev.user_count} 个用户`,
    },
  ]
  if (ev.status !== 'unhandled' && ev.handled_at) {
    entries.push({
      dot: 'bg-emerald-500',
      title: ev.status === 'handled' ? '标记为已处理' : '标记为不需要处理',
      time: ev.handled_at,
      desc: `${ev.resolution || '-'}　（操作人 ${ev.handled_by || '-'}）`,
    })
  }
  return (
    <ol className="space-y-4 border-l border-line pl-5">
      {entries.map((entry) => (
        <li key={entry.title} className="relative">
          <span className={cx('absolute top-1.5 -left-[25px] size-2.5 rounded-full ring-4 ring-white', entry.dot)} aria-hidden="true" />
          <div className="text-sm font-semibold">{entry.title}</div>
          <div className="num text-xs text-muted">{fmtTime(entry.time)}</div>
          <div className="mt-1 text-sm break-all text-slate-600">{entry.desc}</div>
        </li>
      ))}
    </ol>
  )
}

export function ErrmonDetail({ eventId, canWriteOverride }: { eventId: string; canWriteOverride?: boolean }) {
  const { navigate } = useApp()
  const canWriteFromContext = useCanWrite(NAV_ID)
  const canWrite = canWriteOverride ?? canWriteFromContext
  const [version, setVersion] = useState(0)
  const [tab, setTab] = useState<TabKey>('t1')
  const [handleOpen, setHandleOpen] = useState(false)

  // 先取事件，成功后三个 Tab 同时请求；处置/改回成功后 version 递增，全部重新拉取。
  const event = useRemote(`event:${eventId}:${version}`, (signal) => getJSON<ErrEvent>(eventURL(eventId), { signal }), { enabled: Boolean(eventId) })
  const ev = event.data
  const logs = useRemote(`logs:${eventId}:${version}`, (signal) => getJSON<Paged<ErrorLog>>(eventURL(eventId, '/logs?page_size=100'), { signal }), {
    enabled: Boolean(ev),
  })
  const drawer = useLogDrawer(eventId, logs.data)

  const afterWrite = () => setVersion((value) => value + 1)
  const reopen = useReopenEvent(afterWrite)
  const writeTitle = canWrite ? undefined : READONLY_TITLE

  let headline: string | null = null
  if (!eventId) headline = '缺少 event 参数'
  else if (!ev) headline = event.error ? `加载失败：${event.error}` : '加载中…'

  return (
    <>
      <div>
        <Btn variant="ghost" size="sm" icon="back" onClick={() => navigate(LIST_PATH)}>
          返回报错列表
        </Btn>
      </div>
      {!canWrite && <ReadonlyNote />}
      {ev && <ErrorBanner message={event.error ? `加载失败：${event.error}` : undefined} onRetry={() => void event.reload()} />}

      <Panel className="border-l-4 border-l-rose-500">
        {headline !== null || !ev ? (
          <div className="flex flex-wrap items-center gap-3 p-5">
            <h2 className="text-lg font-semibold break-all">{headline}</h2>
            {eventId && event.error && (
              <Btn size="sm" icon="refresh" onClick={() => void event.reload()}>
                重试
              </Btn>
            )}
          </div>
        ) : (
          <div className="flex flex-col gap-4 p-5 md:flex-row md:items-start md:justify-between">
            <div className="min-w-0 space-y-2.5">
              <div className="flex flex-wrap items-center gap-2.5">
                <h2 className="text-lg font-semibold break-all">
                  {ev.status_code || '—'} 报错事件
                  <span className="text-sm font-normal text-muted">
                    {' '}
                    （{ev.channel_name || '未记录渠道'}
                    {ev.channel_id ? ` #${ev.channel_id}` : ''}）
                  </span>
                </h2>
                <StatusBadge status={ev.status} />
                <LiveBadge status={ev.status} />
              </div>
              <div className="flex flex-wrap gap-x-5 gap-y-1.5 text-xs text-muted">
                <span>
                  事件ID <b className="font-mono font-semibold text-ink">{ev.id}</b>
                </span>
                <span>
                  业务站 <b className="font-semibold text-ink">{ev.station_id}</b>
                </span>
                <span>
                  请求模型 <b className="font-semibold break-all text-ink">{ev.model_name || '-'}</b>
                </span>
                <span>
                  首次报错 <b className="num font-semibold text-ink">{fmtTime(ev.first_seen)}</b>
                </span>
                <span>
                  持续时长{' '}
                  <b className="num font-semibold text-ink">
                    <Duration event={ev} />
                  </b>
                </span>
                <span>
                  首个请求ID <b className="font-mono text-[11px] font-semibold break-all text-ink">{ev.first_request_id || '-'}</b>
                </span>
                <span>
                  合并键 <b className="font-mono text-[11px] font-semibold break-all text-ink">{ev.merge_key}</b>
                </span>
              </div>
              {ev.status !== 'unhandled' && ev.resolution && (
                <div className="rounded-lg bg-slate-50 px-3 py-2 text-sm break-all">
                  <b>{ev.status === 'handled' ? '处理方案' : '不需要处理的原因'}：</b>
                  {ev.resolution}
                  <span className="text-xs text-muted">
                    　（{ev.handled_by || '-'} · {fmtTime(ev.handled_at)}）
                  </span>
                </div>
              )}
            </div>
            <div className="flex shrink-0 flex-wrap items-center gap-2">
              {ev.status === 'unhandled' ? (
                <Btn variant="primary" disabled={!canWrite} title={writeTitle} onClick={() => setHandleOpen(true)}>
                  处理
                </Btn>
              ) : (
                <Btn disabled={!canWrite || reopen.busy} title={writeTitle} onClick={() => void reopen.reopen(ev.id)}>
                  改回未处理
                </Btn>
              )}
            </div>
          </div>
        )}
      </Panel>

      {ev && (
        <>
          <Panel title="影响范围统计" bodyClassName="p-4 sm:p-5">
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
              <Stat value={fmtShort(ev.last_seen)} label="最近发生时间" small />
              <Stat value={ev.log_count} label="累计报错条数" tone="bad" />
              <Stat value={ev.call_count} label="影响调用次数" />
              <Stat value={ev.user_count} label="影响用户数" />
              <Stat value={ev.token_count} label="影响令牌数" />
              <Stat value={ev.ip_count} label="影响 IP 数" />
            </div>
          </Panel>

          <Panel>
            <div className="border-b border-line px-4 py-3 sm:px-5">
              <Segmented
                ariaLabel="事件视角"
                className="w-full sm:w-fit [&>button]:flex-1 [&>button]:px-2 sm:[&>button]:flex-none sm:[&>button]:px-4"
                value={tab}
                options={tabOptions}
                onChange={setTab}
              />
            </div>
            <div role="tabpanel" aria-label="本次调用链" hidden={tab !== 't1'} className="p-4 sm:p-5">
              <TraceTab logs={logs} version={version} />
            </div>
            <div role="tabpanel" aria-label="影响范围" hidden={tab !== 't3'} className="p-4 sm:p-5">
              <ImpactTab eventId={eventId} event={ev} version={version} onOpenLog={(srcLogID) => void drawer.open(srcLogID)} />
            </div>
            <div role="tabpanel" aria-label="渠道情况" hidden={tab !== 't4'} className="p-4 sm:p-5">
              <ChannelsTab eventId={eventId} version={version} />
            </div>
          </Panel>

          <Panel title="处理记录" bodyClassName="p-4 sm:p-5">
            <Timeline ev={ev} />
          </Panel>
        </>
      )}

      {handleOpen && ev && (
        <HandleModal
          eventId={ev.id}
          canWrite={canWrite}
          onClose={() => setHandleOpen(false)}
          onDone={() => {
            setHandleOpen(false)
            afterWrite()
          }}
        />
      )}
      {drawer.opened && <LogDrawer key={drawer.opened.row.id} row={drawer.opened.row} currency={drawer.opened.currency} onClose={drawer.close} />}
    </>
  )
}
