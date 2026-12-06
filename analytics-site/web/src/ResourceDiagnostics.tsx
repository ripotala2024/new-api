import React from 'react'
import CatchupTuning from './CatchupTuning'

type Obj=Record<string,any>
const known=(v:any)=>v!==null&&v!==undefined&&v!==''&&Number.isFinite(Number(v))&&Number(v)>=0
const integer=(v:any)=>known(v)?Number(v).toLocaleString('zh-CN',{maximumFractionDigits:0}):'—'
export function formatBytes(value:any,unlimited=false){
 if(value==='max')return unlimited?'不限':'—'
 if(!known(value))return '—'
 let n=Number(value),i=0
 const units=['B','KiB','MiB','GiB','TiB','PiB']
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return n.toLocaleString('zh-CN',{maximumFractionDigits:i?2:0})+' '+units[i]
}
export function formatCPUQuota(raw:any){
 if(typeof raw!=='string'||!raw)return '未观测'
 const [quota,period]=raw.trim().split(/\s+/)
 if(quota==='max')return '不限'
 if(!known(quota)||!known(period)||Number(period)<=0)return '未观测'
 return (Number(quota)/Number(period)).toLocaleString('zh-CN',{maximumFractionDigits:2})+' vCPU'
}
function time(v:any){return Number(v)>0?new Date(Number(v)*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'}
function ratio(h:any,m:any){if(!known(h)||!known(m)||Number(h)+Number(m)===0)return '—';return (100*Number(h)/(Number(h)+Number(m))).toFixed(1)+'%'}
function latency(v:any){return known(v)?Number(v).toLocaleString('zh-CN')+' ms':'—'}
function uptime(v:any){if(!known(v))return '—';const n=Number(v);return Math.floor(n/86400)+' 天 '+Math.floor(n%86400/3600)+' 小时 '+Math.floor(n%3600/60)+' 分'}
function FieldGrid({items}:{items:[string,React.ReactNode][]}){
 return <dl className="grid grid-cols-2 gap-x-5 gap-y-4 sm:grid-cols-3 xl:grid-cols-4">{items.map(([label,value])=><div key={label} className="min-w-0"><dt className="text-xs leading-5 text-muted">{label}</dt><dd className="mt-1 break-words text-sm font-semibold tabular-nums">{value??'—'}</dd></div>)}</dl>
}
function Section({title,description,extra,children,testid}:{title:string;description:string;extra?:React.ReactNode;children:React.ReactNode;testid?:string}){
 return <section className="space-y-4 border-b border-line px-5 py-5 last:border-b-0" data-testid={testid}><header className="flex flex-wrap items-start justify-between gap-3"><div><h4 className="text-sm font-semibold text-ink">{title}</h4><p className="mt-1 text-xs leading-5 text-muted">{description}</p></div>{extra}</header>{children}</section>
}
function MemoryBar({used,limit,label}:{used:any;limit:any;label:string}){
 if(!known(used)||!known(limit)||Number(limit)<=0)return null
 const pct=100*Number(used)/Number(limit)
 return <div className="space-y-2"><div className="flex flex-wrap items-baseline justify-between gap-2 text-xs text-muted"><span>{label}</span><span className="font-medium tabular-nums text-ink">{formatBytes(used)} / {formatBytes(limit)} · {pct.toFixed(1)}%</span></div><div className="h-2 overflow-hidden rounded-full bg-slate-100" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.min(100,pct)} aria-valuetext={pct.toFixed(1)+'%'}><div style={{width:Math.min(100,pct)+'%'}} className={'h-full rounded-full '+(pct>=90?'bg-rose-500':pct>=75?'bg-amber-500':'bg-teal-600')}/></div></div>
}
function cgroupStat(raw:any):Obj{
 if(typeof raw!=='string')return {}
 const out:Obj={}
 for(const line of raw.split('\n')){const [key,val]=line.trim().split(/\s+/);if(key&&known(val))out[key]=Number(val)}
 return out
}
const strategyLabels:Obj={stable:'稳定优先',balanced:'均衡模式',performance:'性能优先'}
const taskLabels:Obj={read:'读取 / 查询',write:'同步 / 写入',restore:'恢复校验',waiting:'准入等待',idle:'空闲',control:'控制操作',sync:'增量同步',customer:'对客查询',query:'在线查询',export:'导出分片',maintenance:'历史导入 / 维护',count:'统计计数',warm:'预热'}
const laneLabels:Obj={admin:'管理端',customer:'对客端'}
const triggerLabels:Obj={task_finished:'任务结束',admission:'压力准入',idle_pressure:'空闲高压'}
function RecoveryRows({items}:{items:Obj[]}){
 if(!items?.length)return <p className="text-sm text-muted">暂无回收采样记录。</p>
 return <div className="overflow-x-auto"><table className="min-w-[840px] text-xs">
  <thead><tr><th>时间 / 任务</th><th>执行前匿名内存</th><th>关闭连接后</th><th>回收后</th><th>Go 管理内存（前 → 后）</th><th>主动 GC / 耗时</th></tr></thead>
  <tbody>{[...items].reverse().map((v,i)=><tr key={String(v.finished_at)+'-'+i}>
   <td>{time(Number(v.finished_at)/1000)}<div className="text-muted">{laneLabels[v.lane]||v.lane} · {taskLabels[v.task]||v.task} · {triggerLabels[v.trigger]||v.trigger}{v.close_ok===false?' · 关闭异常':''}</div></td>
   <td>{formatBytes(v.before?.anonymous_bytes)}</td><td>{formatBytes(v.after_close?.anonymous_bytes)}</td><td>{formatBytes(v.after?.anonymous_bytes)}</td>
   <td>{formatBytes(v.after_close?.go?.managed_bytes)} → {formatBytes(v.after?.go?.managed_bytes)}</td>
   <td>{v.forced_go_gc?'已执行 · '+latency(v.gc_ms):'未触发 / 冷却'}</td>
  </tr>)}</tbody>
 </table></div>
}
export default function ResourceDiagnostics({status,restart}:{status:Obj;restart?:Obj|null}){
 const d=status.duckdb||{},r=status.redis||{},c=status.cache||{},storage=status.storage||{},guard=status.warm_guard||{},g=guard.current||{},prior=guard.previous
 const cg=cgroupStat(status.resource?.sample?.memory_stat),events=cgroupStat(status.resource?.sample?.memory_events),go=status.go_memory||{}
 const recovery=status.memory_recovery
 const governor=recovery?.governor
 const memLimit=d.sample_budget?.memory_mb?Number(d.sample_budget.memory_mb)*1000000:known(d.memory_limit_mb)?Number(d.memory_limit_mb)*1000000:null
 const lastSample=d.sampled_at?time(d.sampled_at):'尚未采样'
 const redisSample=r.sampled_at?time(r.sampled_at):'尚未采样'
 const running=d.active_job==='read'?'查询 / 读取':d.active_job==='write'?'写入 / 预聚合':d.busy?'快照维护':'空闲'
 const redisState=status.redis_ok===true?'连接正常':status.redis_ok===false?'连接异常':'待检查'
 return <div data-testid="resource-diagnostics">
  {recovery&&<Section title="资源运行策略与内存回收" description="稳定优先模式将管理端和对客端冷计算串行化，缓存命中不占用计算槽。主动 GC 只回收 Go 管理的内存，原生内存效果需看匿名内存的实测变化。" testid="memory-recovery">
   <FieldGrid items={[['当前运行策略',strategyLabels[recovery.strategy]||recovery.strategy],['重型计算槽',recovery.shared_engine_slot?'全局共享 1 个':'各通道独立'],['共享槽等待任务',recovery.shared_engine_slot?integer(recovery.waiting):'—'],['普通任务当前预算',recovery.admission_blocked?'高压 · 暂缓':known(recovery.next_admin_read_budget?.memory_mb)?recovery.next_admin_read_budget.memory_mb+' MB':'—'],['主动 Go GC 次数（本次启动）',integer(recovery.gc_count)],['最近主动回收',time(Number(recovery.last_gc_at)/1000)],['GOGC',known(go.gc_percent)?integer(go.gc_percent):'—'],['回收记录持久化',recovery.storage_error?'写入失败':'正常']]}/>
   {recovery.strategy==='stable'&&<p className="text-xs text-muted">工作集 ≥50% 暂缓历史预热，≥60% 暂停新预热，≥70% 新计算先回收并有限等待，≥80% 请求取消可中断的只读查询。已进入写入发布阶段的任务不会被强制终止。资源仍不足时返回可重试的压力错误。</p>}
   {governor&&<div className="space-y-3 rounded-lg border border-line p-3" data-testid="resource-governor">
    <h5 className="text-xs font-semibold">全局计算资源租约与调度</h5>
    <FieldGrid items={[[ 'DuckDB 总准入预算',integer(governor.ceiling_mb)+' MB'],['当前已租用',integer(governor.leased_mb)+' MB'],['当前引擎线程合计',integer(governor.leased_threads)],['资源准入拒绝（本次启动）',integer(governor.refused)]]}/>
    <MemoryBar used={Number(governor.leased_mb)*1000000} limit={Number(governor.ceiling_mb)*1000000} label="已租用 DuckDB 预算 / 总准入预算"/>
    {governor.active?.length>0?<div className="space-y-1 text-xs">{governor.active.map((lease:Obj)=><div key={lease.lane}>{laneLabels[lease.lane]||lease.lane} · {taskLabels[lease.task]||lease.task} · {integer(lease.budget?.memory_mb)} MB · {integer(lease.budget?.threads)} 线程 · {time(lease.since)}</div>)}</div>:<p className="text-xs text-muted">当前没有引擎内存租约。</p>}
    <FieldGrid items={Object.entries(governor.waiting||{}).map(([task,count])=>[taskLabels[task]||task,integer(count)])}/>
    <p className="text-xs leading-5 text-muted">同步和对客优先于在线查询及后台任务；等待中的导出和维护会逐步提升优先级。现有计算完成后才让行，不抢占写入发布。租约是 DuckDB 预算，不是进程 RSS 或 Go、压缩等内存的硬限制。</p>
   </div>}
   <CatchupTuning sync={status.sync} compact/>
   <div className="rounded-md border border-line px-3 py-2">
    <h5 className="mb-2 text-xs font-semibold">最近任务前后内存（最多 24 条）</h5>
    <RecoveryRows items={recovery.recent||[]}/>
   </div>
   {recovery.previous?.length>0&&<details className="rounded-md border border-line px-3 py-2"><summary className="cursor-pointer text-xs font-medium">上次进程留存的回收记录（非完整历史）</summary><RecoveryRows items={recovery.previous}/></details>}
  </Section>}
  <Section title="同步启停与重启恢复" description="普通同步按持久化意图恢复，首次安装、旧版本未知状态及维护/恢复安全门禁优先。">
   <FieldGrid items={[['运行状态',status.sync?.paused?'已暂停':status.sync?.running?'同步中':'待命'],['已持久化意图',status.sync?.intent?.known?(status.sync.intent.enabled?'开启':'暂停'):'未知'],['恢复原因',({first_start:'首次初始化',legacy_state_unknown:'旧版本状态未知',persisted_pause:'保持暂停',restart_recovered:'重启自动恢复',operator_pause:'人工暂停',operator_resume:'人工恢复',interrupted_import:'导入中断',pg_maintenance:'PG 维护',pg_maintenance_interrupted:'PG 维护中断',catchup_completed:'追平完成',source_or_restore_changed:'恢复代次或来源变化',invalid_state:'状态无效',persistence_failed:'持久化失败',pg_maintenance_completed:'PG 维护完成'} as Obj)[status.sync?.intent?.reason]||'—'],['自动恢复时间',time(status.sync?.intent?.recovered_at)],['状态更新时间',time(status.sync?.intent?.updated_at)],['状态错误',status.sync?.intent?.error||'—']]}/>
  </Section>
  <Section title="容器内存构成" description="cgroup 分类口径；Go 属于进程内存的一部分，文件缓存和内核子项不可简单重复相加。">
   <MemoryBar used={status.resource?.sample?.memory_current} limit={status.resource?.sample?.memory_max} label="容器当前内存 / 硬上限"/>
   <FieldGrid items={[['匿名内存（含原生分配）',formatBytes(cg.anon)],['文件缓存',formatBytes(cg.file)],['非活跃文件缓存',formatBytes(cg.inactive_file)],['内核内存',formatBytes(cg.kernel)],['达到内存上限（累计）',integer(events.max)],['OOM 事件（累计）',integer(events.oom)],['OOM kill（累计）',integer(events.oom_kill)],['压力等级',g.memory_level===undefined||(!known(g.memory_ratio)&&!known(g.memory_full_avg10))?'未观测':['正常','轻度 ≥60%','高压 ≥70%','取消预热 ≥80%','严重 · 阻止新计算'][g.memory_level]||'—']]}/>
  </Section>
  <Section title="K3s 容器退出记录" description="仅查询当前 Pod 的 analytics 容器 lastState；Pod 已重建或权限不足时无法确认上一 Pod 的真实终止原因。">
   <FieldGrid items={[['当前 Pod 重启次数',integer(restart?.restart_count)],['上次终止原因',restart?.known?(restart.reason||'未知'):'未知'],['退出码',restart?.known?integer(restart.exit_code):'—'],['信号',restart?.known?integer(restart.signal):'—'],['终止时间',restart?.known&&restart.finished_at?new Date(restart.finished_at).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'—'],['来源',restart?.known?'Kubernetes lastState':restart?.unavailable||'等待采样']]}/>
  </Section>
  <Section title="Analytics Site · Go 进程" description="应用自身 Go 运行时内存，不含 DuckDB 原生分配及独立 Redis；软限制不是容器硬上限。">
   <FieldGrid items={[['Go Heap',formatBytes(status.go_heap_bytes)],['Go Sys',formatBytes(status.go_sys_bytes)],['Go 管理内存（估计）',formatBytes(go.managed_bytes)],['Go 软限制',Number(go.soft_limit_bytes)>9e18?'未设限':formatBytes(go.soft_limit_bytes)],['GOGC',known(go.gc_percent)?integer(go.gc_percent):'—'],['应用层 I/O 预算',known(status.settings?.IOBytesPerSecond)?(Number(status.settings.IOBytesPerSecond)/1000000).toLocaleString('zh-CN')+' MB/s':'—'],['I/O 限速模式','应用层估算（硬限速依赖宿主）']]}/>
  </Section>
  {guard.current&&<Section title="容器资源保护与重启诊断" description="基于工作集、PSI 和内存事件保护预热；新查询及同步在安全边界按实际压力缩减预算或推迟。无采样时不推断故障。" testid="warm-resource-guard">
   <MemoryBar used={g.working_set_bytes} limit={g.memory_limit_bytes} label="容器工作集（扣除可回收 inactive_file）"/>
   <FieldGrid items={[['保护状态',({normal:'正常',unknown:'未观测',tight:'资源紧张 · 降低预热频率',blocked:'暂停新预热',critical:'危险 · 请求取消预热'} as Obj)[g.state]||'—'],['当前阻塞原因',guard.blocked_reason||'—'],['容器 CPU 限额',formatCPUQuota(g.sample?.cpu_max)],['容器内存硬上限',formatBytes(g.sample?.memory_max,true)],['内存当前 / 峰值',formatBytes(g.sample?.memory_current)+' / '+formatBytes(g.sample?.memory_peak)],['CPU PSI some avg10',known(g.cpu_some_avg10)?g.cpu_some_avg10+'%':'—'],['IO PSI full avg10',known(g.io_full_avg10)?g.io_full_avg10+'%':'—'],['内存 PSI full avg10',known(g.memory_full_avg10)?g.memory_full_avg10+'%':'—'],['当前任务',g.activity||'—'],['最近预热目标',g.target||'—'],['异常中断计数',integer(g.consecutive_interruptions)],['重启退避截止',time(g.cooldown_until)],['最近采样',time(g.updated_at)],['诊断保存',g.storage_error?'写入失败':'正常']]}/>
   {prior&&<div className="rounded-lg border border-line p-3 space-y-2"><h5 className="text-xs font-semibold">上一次进程留存的诊断</h5><FieldGrid items={[['记录时间',time(prior.updated_at)],['任务',prior.activity||'—'],['预热目标',prior.target||'—'],['记录时仍在预热',prior.warm_active?'是':'否'],['内存当前 / 峰值',formatBytes(prior.sample?.memory_current)+' / '+formatBytes(prior.sample?.memory_peak)],['压力状态',prior.state||'—'],['Go 管理内存',formatBytes(prior.go_memory?.managed_bytes)],['Go Heap',formatBytes(prior.go_memory?.heap_bytes)]]}/><details className="text-xs text-muted"><summary>上次 cgroup 事件与压力原始计数</summary><pre className="whitespace-pre-wrap break-all">{[prior.sample?.memory_events,prior.sample?.cpu_stat,prior.sample?.cpu_pressure,prior.sample?.io_pressure,prior.sample?.memory_pressure].filter(Boolean).join('\n\n')||'未采集'}</pre></details></div>}
   {Object.keys(guard.target_cooldowns||{}).length>0&&<div className="rounded-lg border border-amber-200 bg-amber-50 p-3"><h5 className="text-xs font-semibold text-amber-900">高风险预热目标冷却中</h5><div className="mt-2 space-y-1 text-xs">{Object.entries(guard.target_cooldowns).map(([target,until])=><div key={target} className="flex flex-wrap justify-between gap-2"><span>{target}</span><span>{time(until)}</span></div>)}</div></div>}
   <p className="text-xs text-muted">进程留存诊断仅说明当时的资源和任务活动；实际 OOMKilled、退出码及探针失败仍以 Kubernetes 记录和日志为准。</p>
  </Section>}
  <Section title="DuckDB · 分析引擎" description="嵌入式引擎，查询与写入串行执行；内存为最近一次任务结束前的缓冲管理器采样，不是实时 RSS 或实际峰值。" extra={<span className="rounded-full bg-slate-100 px-3 py-1 text-xs font-medium text-slate-700">{d.version||'版本待采样'} · {running}</span>} testid="duckdb-diagnostics">
   <MemoryBar used={d.buffer_memory_bytes} limit={memLimit} label="最近缓冲内存 / 该任务预算"/>
   <FieldGrid items={[['日常配置内存预算',known(d.memory_limit_mb)?d.memory_limit_mb+' MB':'—'],['最近缓冲内存',formatBytes(d.buffer_memory_bytes)],['采样最大缓冲内存',formatBytes(d.observed_peak_bytes)],['最近临时磁盘占用',formatBytes(d.temporary_storage_bytes)],['临时磁盘上限',known(d.spill_limit_mb)?d.spill_limit_mb+' MB':'—'],['执行线程',integer(d.threads)],['等待任务',integer(d.waiting)],['运行状态',running],['当前任务内存预算',d.active_budget?.memory_mb?d.active_budget.memory_mb+' MB':'—'],['当前任务线程',d.active_budget?.threads?integer(d.active_budget.threads):'—'],['读取任务（累计）',integer(d.read_jobs)],['写入任务（累计）',integer(d.write_jobs)],['失败任务（累计）',integer(d.failed_jobs)],['最近任务耗时',d.last_finished?latency(d.last_job_ms):'—'],['明细 Parquet 文件',integer(d.fact_files)],['物理明细行（含版本）',integer(d.fact_physical_rows)],['排行状态文件 / 行',integer(d.rank_state_files)+' / '+integer(d.rank_state_rows)],['总览状态文件 / 行',integer(d.overview_state_files)+' / '+integer(d.overview_state_rows)],['最近排行输入估算',integer(d.last_rank?.input_estimate)],['最近排行实际预算',known(d.last_rank?.memory_mb)?d.last_rank.memory_mb+' MB':'—'],['排行计算策略',({shared:'共享分桶',stable:'稳定低内存',stable_serial:'逐维精确回退'} as Obj)[d.last_rank?.profile]||'—'],['目标桶行数 / 粗桶数',integer(d.last_rank?.target_rows)+' / '+integer(d.last_rank?.coarse_buckets)],['最近排行失败阶段',d.last_rank?.failure_stage||'—'],['最近排行错误类型',d.last_rank?.failure_code||'—'],['历史分桶复用数',integer(d.last_rank?.reused_stage_chunks)],['历史分桶复用字节',formatBytes(d.last_rank?.reused_stage_bytes)],['历史聚合复用桶',integer(d.last_rank?.reused_prefix_buckets)],['请求增量计算桶',integer(d.last_rank?.delta_buckets)],['增量回退桶',integer(d.last_rank?.delta_fallbacks)],['最近排行处理桶数',d.last_rank?integer(d.last_rank.completed)+' / '+integer(d.last_rank.buckets+d.last_rank.split_retries):'—'],['排行临时分桶文件',formatBytes(d.last_rank?.staged_bytes)],['最近排行分桶 / 聚合',d.last_rank?latency(d.last_rank.stage_ms)+' / '+latency(d.last_rank.aggregate_ms):'—'],['活跃快照大小',storage.active_size_known?formatBytes(storage.active_bytes):'—']]}/>
   {d.allocator_options&&<div className="rounded-lg border border-line p-3"><h5 className="mb-2 text-xs font-semibold">DuckDB 原生分配器回收设置（最近连接）</h5><FieldGrid items={Object.entries(d.allocator_options).map(([key,ok])=>[key,ok?'设置已接受':'不支持或设置失败'])}/><p className="mt-2 text-xs text-muted">设置被接受不等于原生内存已归还，实际效果请结合回收记录判断。</p></div>}
   <p className="text-xs leading-5 text-muted">最近采样：{lastSample}。{d.sample_attempt_at&&!d.sample_ok?'最近采样未成功；保留上次观测值。':''}任务结束后连接关闭；采样最大值仅为本进程已观测样本最大值。物理行数不等于去重后的日志总数。</p>
  </Section>
  <Section title="Redis · 独立缓存服务" description="实例内存、连接与命中统计来自 Redis INFO；共享 Redis 时包含其他应用及数据库的活动。" extra={<span className={'rounded-full px-3 py-1 text-xs font-medium '+(status.redis_ok===true?'bg-emerald-50 text-emerald-700':status.redis_ok===false?'bg-rose-50 text-rose-700':'bg-slate-100 text-slate-600')}>{redisState}{r.version?' · '+r.version:''}</span>} testid="redis-diagnostics">
   {r.info_ok===false&&<p className="rounded-md bg-amber-50 px-3 py-2 text-xs text-amber-800">INFO 暂不可用或权限不足；{r.sampled_at?'下面保留上一次成功采样，不代表当前值。':'未获得的指标显示为 —。'}连接可用性仍以 PING 为准。</p>}
   <MemoryBar used={r.used_memory_bytes} limit={r.maxmemory_bytes} label="Redis 已分配内存 / maxmemory"/>
   <FieldGrid items={[['已分配内存',formatBytes(r.used_memory_bytes)],['进程 RSS',formatBytes(r.rss_bytes)],['内存峰值',formatBytes(r.peak_bytes)],['maxmemory',r.maxmemory_bytes===0?'不限':formatBytes(r.maxmemory_bytes)],['淘汰策略',r.eviction_policy||'—'],['连接客户端',integer(r.connected_clients)],['阻塞客户端',integer(r.blocked_clients)],['操作数 / 秒',integer(r.ops_per_sec)],['实例命中率',ratio(r.keyspace_hits,r.keyspace_misses)],['淘汰 Key（累计）',integer(r.evicted_keys)],['过期 Key（累计）',integer(r.expired_keys)],['运行时间',uptime(r.uptime_seconds)],['当前 DB（逻辑库）',known(r.db)?'DB '+r.db:'—'],['当前 DB Key 数',integer(r.db_keys)],['其中有过期时间',integer(r.db_expires)],['INFO 采样时间',redisSample]]}/>
   <div className="border-t border-line pt-4"><h5 className="mb-3 text-xs font-semibold text-ink">Analytics Site 专属缓存与连接池</h5><FieldGrid items={[['应用缓存命中率',ratio(c.hits,c.misses)],['命中 / 未命中',integer(c.hits)+' / '+integer(c.misses)],['缓存异常（累计）',integer(c.failures)],['结果缓存 TTL',known(r.result_ttl_seconds)?r.result_ttl_seconds/60+' 分钟':'—'],['连接池总连接 / 上限',integer(r.pool_total)+' / '+integer(r.pool_limit)],['空闲连接',integer(r.pool_idle)],['连接池等待超时',integer(r.pool_timeouts)]]}/></div>
   <p className="text-xs leading-5 text-muted">INFO 最多每 10 秒采样一次，不扫描 Key、不修改 Redis 配置。当前 DB Key 数不是 analytics-site 命名空间独占数量。应用计数随 analytics-site 重启归零，实例计数遵循 Redis 自身生命周期。</p>
  </Section>
 </div>
}
