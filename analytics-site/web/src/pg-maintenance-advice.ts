type Logs={estimated_rows?:number|null;dead_rows?:number|null;visible_pct?:number|null;modified_since_analyze?:number|null;request_id_exists?:boolean;request_id_stats?:boolean|null;last_vacuum?:number|null;last_autovacuum?:number|null;last_analyze?:number|null;last_autoanalyze?:number|null;autovacuum_options?:Record<string,string>}
type Section<T>={ok?:boolean;data?:T|null}
type Report={connected?:boolean;refresh_deferred?:boolean;checked_at?:number;sections?:{logs?:Section<Logs>;settings?:Section<{name:string;value:string}[]>}}

function threshold(logs:Logs,settings:{name:string;value:string}[],operation:'vacuum'|'analyze') {
 const param=(suffix:string)=>{
  const key=`autovacuum_${operation}_${suffix}`
  const raw=logs.autovacuum_options?.[key]??settings.find(s=>s.name===key)?.value
  return raw?.trim()?Number(raw):NaN
 }
 const base=param('threshold'),scale=param('scale_factor'),rows=logs.estimated_rows
 if(rows==null||!Number.isFinite(rows)||rows<0||!Number.isFinite(base)||base<0||!Number.isFinite(scale)||scale<0)return null
 return base+scale*rows
}

// Advisory only: no server-side write or query is triggered by this check.
// The execution timestamps are table-level statistics, not proof that a
// particular operator previously ran the Portal's targeted command.
export function pgMaintenanceAdvice(report:Report|null|undefined,now:number){
 const logs=report?.sections?.logs?.ok?report.sections.logs.data:undefined
 const ran={vacuum:Math.max(logs?.last_vacuum??0,logs?.last_autovacuum??0),analyze:Math.max(logs?.last_analyze??0,logs?.last_autoanalyze??0)}
 const unknown={skip:false,label:'无法判断',reason:'检测未刷新或统计不可用，请先刷新 PG 检测。'}
 const age=now-(report?.checked_at??0)
 if(!logs||!report?.connected||report.refresh_deferred||!report.checked_at||age<0||age>120)return {ran,vacuum:unknown,analyze:unknown}
 const settings=report.sections?.settings?.ok?report.sections.settings.data??[]:[]
 const vacuumThreshold=threshold(logs,settings,'vacuum'),analyzeThreshold=threshold(logs,settings,'analyze')
 const dead=logs.dead_rows,visible=logs.visible_pct,modified=logs.modified_since_analyze
 const vacuumHealthy=ran.vacuum>0&&visible!=null&&visible>=90&&dead!=null&&dead>=0&&(dead===0||vacuumThreshold!=null&&dead<vacuumThreshold)
 const analyzeHealthy=ran.analyze>0&&logs.request_id_exists===true&&logs.request_id_stats===true&&modified!=null&&modified>=0&&(modified===0||analyzeThreshold!=null&&modified<analyzeThreshold)
 const vacuum=vacuumHealthy?{skip:true,label:'已维护，当前无需重复',reason:'可见页比例至少 90%，死元组为零或低于常规清理阈值。'}:{skip:false,label:visible==null||dead==null?'无法判断':'需评估',reason:'没有足够证据可跳过。结合死元组、可见页比例和业务负载判断，不建议仅凭时间戳执行。'}
 const analyze=analyzeHealthy?{skip:true,label:'已维护，当前无需重复',reason:'request_id 列统计存在，上次分析以来修改量为零或低于自动分析阈值。'}:logs.request_id_exists===true&&logs.request_id_stats===false?{skip:false,label:'列统计缺失',reason:'PG 确认 request_id 尚无列统计，可评估定向 ANALYZE。'}:{skip:false,label:logs.request_id_stats==null||modified==null?'无法判断':'需评估',reason:'列统计存在不等于仍适用。请结合修改量与执行计划核对。'}
 return {ran,vacuum,analyze}
}
