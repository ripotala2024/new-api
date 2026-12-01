type Logs={last_vacuum?:number|null;last_autovacuum?:number|null;last_analyze?:number|null;last_autoanalyze?:number|null}
type Item={state:'recommended'|'not_needed'|'unknown'|'recheck';reason:string}
type Report={connected?:boolean;refresh_deferred?:boolean;checked_at?:number;sections?:{logs?:{ok?:boolean;data?:Logs|null}};maintenance_advice?:{vacuum:Item;analyze:Item}}

export function pgMaintenanceAdvice(report:Report|null|undefined,now:number){
 const logs=report?.sections?.logs?.data
 const ran={vacuum:Math.max(logs?.last_vacuum??0,logs?.last_autovacuum??0),analyze:Math.max(logs?.last_analyze??0,logs?.last_autoanalyze??0)}
 const unknown:Item={state:'unknown',reason:'检测未刷新或统计不可用，请先刷新 PG 检测。'}
 const age=now-(report?.checked_at??0)
 const fresh=report?.connected&&!report.refresh_deferred&&!!report.checked_at&&age>=0&&age<=120
 const convert=(item:Item)=>({...item,allowed:item.state==='recommended',label:item.state==='recommended'?'可安排维护':item.state==='not_needed'?'当前无需重复':item.state==='recheck'?'等待复检':'无法判断'})
 return {ran,vacuum:convert((fresh?report?.maintenance_advice?.vacuum:undefined)??unknown),analyze:convert((fresh?report?.maintenance_advice?.analyze:undefined)??unknown)}
}
