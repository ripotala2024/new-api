import React from 'react'

const reasons:Record<string,string>={baseline:'基础预算',caught_up:'积压低于加速阈值',learning:'等待连续健康采样与成功批次回落',step_up:'资源健康，逐级升档',boost:'临时加速',metrics_unknown:'资源观测不足，不加速',headroom_limited:'工作集达到 50% 或内存 PSI 偏高，使用基础档',pressure_downshift:'内存压力，降低后续预算',pressure_wait:'资源压力过高，暂缓',batch_failed:'批次失败，重新积累健康证据'}
const stages:Record<string,string>={scan:'数据扫描',task_repair:'任务修正',rank:'日级重建',publish:'最终发布'}
export default function CatchupTuning({sync,compact=false}:{sync:any;compact?:boolean}){
 const p=sync?.catchup_tuning
 if(!p)return null
 const lag=Number(p.lag_seconds||0)
 const requested=p.scope==='quick'?sync?.bulk_import?.batch_size||p.requested_rows:p.requested_rows
 return <div data-testid="catchup-tuning" className={'rounded-lg border border-line bg-slate-50 px-3 py-3 text-xs space-y-2 '+(compact?'':'mx-5 mb-4')}>
  <div className="flex flex-wrap items-center justify-between gap-2"><b className="text-ink">{p.scope==='quick'?'快速追平':'普通同步'} · 自适应资源</b><span className="font-medium text-accent">{reasons[p.reason]||p.reason||'待采样'}</span></div>
  <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
   <div><div className="text-muted">计划时已发布水位积压</div><b>{Math.floor(lag/3600)}h {Math.floor(lag%3600/60)}m</b></div>
   <div><div className="text-muted">计算阶段 / 档位</div><b>{stages[p.stage]||p.stage} · {p.tier||0}</b></div>
   <div><div className="text-muted">{p.admitted?'已准入引擎预算':'计划引擎预算'}</div><b>{p.memory_mb>0?p.memory_mb+' MB':'暂缓'}</b></div>
   <div><div className="text-muted">单页行数上限 / 请求</div><b>{p.requested_rows>0?Number(p.batch_rows).toLocaleString('zh-CN')+' / '+Number(requested).toLocaleString('zh-CN'):'非扫描阶段'}</b></div>
  </div>
  <p className="text-muted">临时任务预算，不改变部署配置。{sync.running?'当前轮次':'最近轮次'}；达到内存压力线自动降档，人工暂停优先。</p>
 </div>
}
