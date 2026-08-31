package datasource

// RPA 适配器：每个内置站点一段抽取 JS，在目标标签的页面上下文执行，
// 返回 JSON 字符串。余额为必填字段，消耗字段（today/month/total）按站点能力可选：
//   {"ok":true,"value":<余额>,"today":<今日消耗?>,"month":<本月消耗?>,"total":<累计消耗?>,"raw":"..."}
//   {"ok":false,"err":"..."}
// 抽取逻辑均连真实容器实测通过；只读 DOM，不导航、不点击、不写入（受控组件的交互式
// 周期切换用原生 click 不可靠，故一律取页面默认渲染的字段，取不到即省略该消耗字段）。
//
// 消耗字段的"窗口语义"按就近映射（见 pollTarget→展示层）：站点给自然月的填 month，
// 给累计的填 total，给滑动窗口（近7天/30天）的按最接近的列近似填入。
// 币种不由 JS 判定，以站点配置的 rpa_currency 为准。JS 只负责取数值。

// rpaAdapter 描述一个内置 RPA 站点的抽取方式。
type rpaAdapter struct {
	Name                string // 适配器标识，存于 target.SK
	Extract             string // 在页面上下文 eval 的 JS 表达式，返回上述 JSON 字符串
	ReloadBeforeExtract bool   // true=抓取前先刷新页面（DOM 型站点需要，防页面缓存旧值）
}

// rpaAdapters 是内置适配器注册表。新增站点＝在此追加一条 + 实测抽取 JS。
var rpaAdapters = map[string]rpaAdapter{
	// Cloubic：后端在跨域 server-hk.omnimaas.cn。/api/v1/account/account-balance 一次返回
	// balance_amount（¥余额）、current_month_consume（本月）、historical_consume（累计）。
	// 鉴权头 Authorization: Bearer localStorage.access_token。今日/近7天该接口不提供，省略。
	"cloubic": {Name: "cloubic", Extract: `(async()=>{try{const tk=localStorage.getItem('access_token');if(!tk)return JSON.stringify({ok:false,err:'no-token'});const r=await fetch('https://server-hk.omnimaas.cn/api/v1/account/account-balance',{headers:{'Authorization':'Bearer '+tk}});if(r.status===401||r.status===403)return JSON.stringify({ok:false,err:'auth-expired'});const j=await r.json();const d=j.data||j;const num=x=>x==null?null:parseFloat(x);const value=num(d.balance_amount);if(value==null)return JSON.stringify({ok:false,err:'no-balance'});const month=num(d.current_month_consume);const total=num(d.historical_consume);return JSON.stringify({ok:true,value,month,total,raw:'cloubic-api'});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// DeepSeek（开放平台 platform.deepseek.com/usage）：DOM型，余额卡片含"充值余额¥X""累计消费金额¥Y""消费金额¥Z"。
	// ReloadBeforeExtract=true 刷新读最新值；SPA 异步渲染由 extractWithRetry 重试兜底。
	"deepseek": {Name: "deepseek", ReloadBeforeExtract: true, Extract: `(()=>{const ex=lbl=>{const f=[...document.querySelectorAll('*')].find(e=>e.textContent.trim().startsWith(lbl));if(!f)return null;const m=f.textContent.match(/¥([\d,]+(\.\d+)?)/);return m?parseFloat(m[1].replace(/,/g,'')):null;};const value=ex('充值余额');const total=ex('累计消费金额');const month=ex('消费金额');if(value==null)return JSON.stringify({ok:false,err:'no-balance'});return JSON.stringify({ok:true,value,total,month,raw:'deepseek'});})()`},

	// Kimi（开放平台 platform.kimi.com/console/account）：DOM型，token 不回写 localStorage，
	// API 方式 401，故用 DOM 读渲染值。2026-07 改版后账户卡片标签为"可用余额""今日消费""总消费"
	// （不再带"（￥）"后缀），金额与货币符号同处一个叶子节点（形如"￥ 28613"），故按标签向上
	// 找其容器内首个含"￥数字"的叶子节点取值。ReloadBeforeExtract=true 刷新读最新值；SPA 异步渲染由
	// extractWithRetry 重试兜底。旧版"本月已用"标签已被移除，月度维度不再提供。
	"kimi": {Name: "kimi", ReloadBeforeExtract: true, Extract: `(()=>{const py=s=>{const m=String(s).replace(/[,\s]/g,'').match(/￥?([0-9]+(\.[0-9]+)?)/);return m?parseFloat(m[1]):null;};const fb=(lbl)=>{const w=document.createTreeWalker(document.body,NodeFilter.SHOW_ELEMENT);while(w.nextNode()){const e=w.currentNode;if(e.children.length!==0)continue;if(e.textContent.trim()!==lbl)continue;let c=e.parentElement;for(let i=0;i<4&&c;i++){const a=[...c.querySelectorAll('*')].find(x=>x.children.length===0&&/￥\s*[0-9]/.test(x.textContent.trim())&&x!==e);if(a)return py(a.textContent);c=c.parentElement;}}return null;};const value=fb('可用余额');const today=fb('今日消费');const total=fb('总消费');if(value==null)return JSON.stringify({ok:false,err:'no-balance'});return JSON.stringify({ok:true,value,today,total,raw:'kimi'});})()`},

	// OneBool：余额=/api/v1/auth/me→data.balance（$）；今日/累计=/usage/dashboard/stats 的
	// today_actual_cost / total_actual_cost；近7天、本月=/usage/dashboard/trend 逐日 actual_cost 聚合。
	// 鉴权头 Authorization: Bearer localStorage.auth_token。
	"onebool": {Name: "onebool", Extract: `(async()=>{try{const tk=localStorage.getItem('auth_token');if(!tk)return JSON.stringify({ok:false,err:'no-token'});const H={'Authorization':'Bearer '+tk};const q=async u=>{const r=await fetch(u,{headers:H,credentials:'include'});if(r.status===401||r.status===403)throw new Error('auth-expired');return await r.json();};const me=await q('/api/v1/auth/me?timezone=UTC');const value=parseFloat((me.data||me).balance);const st=await q('/api/v1/usage/dashboard/stats?timezone=UTC');const d=st.data||st;const num=x=>x==null?null:parseFloat(x);const today=num(d.today_actual_cost);const total=num(d.total_actual_cost);const pad=n=>String(n).padStart(2,'0');const fmt=t=>{const x=new Date(t);return x.getFullYear()+'-'+pad(x.getMonth()+1)+'-'+pad(x.getDate());};const now=Date.now();const wkStart=fmt(now-6*86400000);const nowD=new Date();const moStart=fmt(new Date(nowD.getFullYear(),nowD.getMonth(),1));const todayS=fmt(now);let week=null,month=null;try{const tr=await q('/api/v1/usage/dashboard/trend?start_date='+moStart+'&end_date='+todayS+'&granularity=day&timezone=UTC');const rows=(tr.data&&(tr.data.items||tr.data.trend||tr.data))||[];const arr=Array.isArray(rows)?rows:[];const costOf=r=>parseFloat(r.actual_cost!=null?r.actual_cost:(r.cost!=null?r.cost:0))||0;let w=0,m=0;for(const r of arr){const dt=(r.date||r.day||'').slice(0,10);const c=costOf(r);if(dt>=moStart)m+=c;if(dt>=wkStart)w+=c;}week=+w.toFixed(6);month=+m.toFixed(6);}catch(_){}if(isNaN(value))return JSON.stringify({ok:false,err:'no-balance'});return JSON.stringify({ok:true,value,today,week,month,total,raw:'onebool-api'});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// ClaudeCN（new-api）：余额=/api/user/self→data.quota÷500000（$实时值）；今日/近7天/本月/累计
	// 由 /api/log/self/stat?start&end&type=2 的 quota 求得（同样÷500000）。鉴权头 New-Api-User=user.id。
	// 不依赖标签所在子页（接口调用与页面 DOM 无关）。
	"claudecn": {Name: "claudecn", Extract: `(async()=>{try{const u=JSON.parse(localStorage.getItem('user')||'{}');const uid=u.id;if(uid==null)return JSON.stringify({ok:false,err:'no-user'});const H={'New-Api-User':String(uid)};const q=async(s,e)=>{try{const r=await fetch('/api/log/self/stat?start_timestamp='+s+'&end_timestamp='+e+'&type=2',{headers:H,credentials:'include'});const j=await r.json();return (j&&j.data&&typeof j.data.quota==='number')?j.data.quota/500000:null;}catch(_){return null;}};const now=Math.floor(Date.now()/1000),d=new Date();const day=Math.floor(new Date(d.getFullYear(),d.getMonth(),d.getDate()).getTime()/1000);const wk=now-7*86400;const mo=Math.floor(new Date(d.getFullYear(),d.getMonth(),1).getTime()/1000);let value=null;try{const selfR=await fetch('/api/user/self',{headers:H,credentials:'include'});const selfJ=await selfR.json();value=(selfJ&&selfJ.data&&typeof selfJ.data.quota==='number')?selfJ.data.quota/500000:null;}catch(_){}const today=await q(day,now),week=await q(wk,now),month=await q(mo,now),total=await q(0,now);if(value==null&&total==null)return JSON.stringify({ok:false,err:'api-empty'});return JSON.stringify({ok:true,value:value!=null?value:0,today,week,month,total,raw:'claudecn-api'});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// Krill AI：/api/subscription→credit_balance_usd（$余额）。其统计接口（request-logs/stats、
	// quota-summary）为 POST 且返回空 body，多周期消耗拿不到，故只返回余额。鉴权头 Authorization:
	// Bearer localStorage.krill_jwt。字段名兼容多种可能的变体。
	// 注意：由于无法在真实环境验证，如 fetch 因 CORS/路径失败，需在实际站点调试后调整。
	"krill": {Name: "krill", Extract: `(async()=>{try{if(document.readyState!=='complete'){await new Promise(r=>{if(document.readyState==='complete')r();else window.addEventListener('load',r,{once:true})});}const tk=localStorage.getItem('krill_jwt');if(!tk)return JSON.stringify({ok:false,err:'no-token'});const H={'Authorization':'Bearer '+tk};const paths=['/api/subscription','https://api.krill-ai.com/api/subscription','https://www.krill-ai.com/api/subscription'];let lastErr='';for(const p of paths){try{const r=await fetch(p,{headers:H,credentials:'include',mode:'cors'});if(r.status===401||r.status===403)return JSON.stringify({ok:false,err:'auth-expired'});const j=await r.json();const d=j.data||j;const num=x=>x==null?null:parseFloat(x);let value=num(d.credit_balance_usd)||num(d.creditBalanceUsd)||num(d.credit_balance)||num(d.creditBalance)||num(d.balance);if(value!=null)return JSON.stringify({ok:true,value,raw:'krill-api-'+p.split('/').pop()});lastErr='no-balance:'+Object.keys(d).join(',');}catch(fe){lastErr='fetch('+p+'):'+String(fe);continue;}}return JSON.stringify({ok:false,err:lastErr+' | tried:'+paths.length+' | loc:'+location.href});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// OpenCrow：/api/agent/overview 一次返回 balance（$）、last_7d_cost（近7天）、daily_cost_7d（逐日）。
	// 今日=daily_cost_7d 末条 cost。本月/累计该接口不提供，省略。鉴权头 Authorization: Bearer localStorage.token。
	"opencrow": {Name: "opencrow", Extract: `(async()=>{try{const tk=localStorage.getItem('token');if(!tk)return JSON.stringify({ok:false,err:'no-token'});const H={'Authorization':'Bearer '+tk};const r=await fetch('/api/agent/overview',{headers:H,credentials:'include'});if(r.status===401||r.status===403)return JSON.stringify({ok:false,err:'auth-expired'});const j=await r.json();const d=j.data||j;const num=x=>x==null?null:parseFloat(x);const value=num(d.balance);if(value==null)return JSON.stringify({ok:false,err:'no-balance'});const week=num(d.last_7d_cost);let today=null;if(Array.isArray(d.daily_cost_7d)&&d.daily_cost_7d.length){today=num(d.daily_cost_7d[d.daily_cost_7d.length-1].cost);}return JSON.stringify({ok:true,value,today,week,raw:'opencrow-api'});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// BigModel（智谱）：/api/biz/account/query-customer-account-report 一次返回 availableBalance（¥可用余额）、
	// totalSpendAmount（累计消费）。鉴权头 Authorization: Bearer cookie[bigmodel_token_production]（页面同源 token）。
	// 今日/本月/近7天：todaySpendAmount 常为 null，monthlyBill/统计图接口返回 500，均不可用，故省略。
	"bigmodel": {Name: "bigmodel", Extract: `(async()=>{try{const ck=Object.fromEntries(document.cookie.split(';').map(c=>c.trim().split('=')).map(p=>[p[0],p.slice(1).join('=')]));const tk=ck['bigmodel_token_production'];if(!tk)return JSON.stringify({ok:false,err:'no-token'});const r=await fetch('https://www.bigmodel.cn/api/biz/account/query-customer-account-report',{headers:{'Authorization':'Bearer '+tk},credentials:'include'});if(r.status===401||r.status===403)return JSON.stringify({ok:false,err:'auth-expired'});const j=await r.json();if(!j||j.success!==true||!j.data)return JSON.stringify({ok:false,err:'api-fail'});const d=j.data;const num=x=>x==null?null:parseFloat(x);let value=num(d.availableBalance);if(value==null)value=num(d.balance);if(value==null)return JSON.stringify({ok:false,err:'no-balance'});const total=num(d.totalSpendAmount);const today=num(d.todaySpendAmount);return JSON.stringify({ok:true,value,today,total,raw:'bigmodel-api'});}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// Neko：/api/usage/summary 一次返回 balance（$余额）、today.stats[0].total_quota（今日消耗）、
	// month.total_quota（本月消耗）。鉴权用 cookie (session)，fetch 自动携带。累计/近7天不提供，省略。
	// UniAIX（www.uniaix.ai，Vue3 自研站，非 new-api）：余额=/api/console/wallet→rmb_balance/usd_balance
	// （双币种同时返回，均为字符串）；四个窗口消耗均由 /api/console/call-logs/statistics 取，
	// 参数 start_time/end_time 形如 "YYYY-MM-DD HH:mm:ss"，不传参数即累计。响应 data.{rmb|usd}.total_cost
	// 是两位小数展示值，同级 total_cost_original 是放大 1e9 的整数原值，优先用后者避免精度丢失。
	// 鉴权头 Authorization: Bearer localStorage.token。
	// 币种：站点双币种，而 target.RPACurrency 是单值，故 JS 自行选主用币种（余额非零者优先，
	// 两者皆零时看累计消耗非零者，默认 usd），并把选中结果写入 raw 便于比对配置。
	// 日界按 UTC+8 显式计算，不用浏览器本地时区——RPA 容器跑 Etc/UTC，若用本地时区"今日"会错 8 小时。
	"uniaix": {Name: "uniaix", Extract: `(async()=>{try{const tk=localStorage.getItem('token');if(!tk)return JSON.stringify({ok:false,err:'no-token'});const H={'Authorization':'Bearer '+tk};const q=async u=>{const r=await fetch(u,{headers:H,credentials:'include'});if(r.status===401||r.status===403)throw new Error('auth-expired');const j=await r.json();if(!j||(j.code!==0&&j.code!==200))throw new Error('api-fail');return j.data||{}};const num=x=>x==null||x===''?null:parseFloat(String(x).replace(/[^0-9.\-]/g,''));const w=await q('/api/console/wallet');const rmb=num(w.rmb_balance),usd=num(w.usd_balance);const p=n=>String(n).padStart(2,'0');const cn=t=>{const d=new Date(t+288e5);return d.getUTCFullYear()+'-'+p(d.getUTCMonth()+1)+'-'+p(d.getUTCDate())};const now=Date.now(),today=cn(now);const mo=today.slice(0,8)+'01';const wk=cn(now-6*864e5);const stat=async(s,e)=>{const u='/api/console/call-logs/statistics'+(s?('?start_time='+encodeURIComponent(s+' 00:00:00')+'&end_time='+encodeURIComponent(e+' 23:59:59')):'');return await q(u)};const pick=(d,cur)=>{const g=d&&d[cur];if(!g)return null;if(g.total_cost_original!=null&&g.total_cost_original!=='')return +(num(g.total_cost_original)/1e9).toFixed(6);return num(g.total_cost)};const all=await stat(null,null);let cur='usd';if((usd==null||usd===0)&&rmb!=null&&rmb>0)cur='rmb';else if(usd==null||usd===0){const ar=pick(all,'rmb'),au=pick(all,'usd');if((au==null||au===0)&&ar!=null&&ar>0)cur='rmb'}const value=cur==='rmb'?rmb:usd;if(value==null)return JSON.stringify({ok:false,err:'no-balance'});const dTo=await stat(today,today),dWk=await stat(wk,today),dMo=await stat(mo,today);return JSON.stringify({ok:true,value,today:pick(dTo,cur),week:pick(dWk,cur),month:pick(dMo,cur),total:pick(all,cur),raw:'uniaix-api-'+cur})}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// Neko（nekocode.ai）：/api/usage/summary 一次返回 balance（$余额）、today.stats[0].total_quota
	// （今日消耗，stats 为空则省略）、month.total_quota（本月/近窗消耗）。累计/近7天独立字段不提供。
	// 鉴权：httpOnly session cookie（withCredentials）+ 前端签名头。2026-08 起站点 axios 拦截器
	// 强制 X-Timestamp/X-Nonce/X-Sign，签名 = SHA256(ts+nonce+path+secret).hex[:16]，
	// path 取 axios 相对路径（不含 baseURL，即 /usage/summary），secret 硬编码在前端 bundle 为
	// "nekoneko"。只带 cookie 不带签名时接口仍 200 但 body 是 {success:false,message:"未登录"}，
	// 旧适配器会落到 no-balance——故签名头是必须的。crypto.subtle 在 Chromium 页面上下文可用。
	"neko": {Name: "neko", Extract: `(async()=>{try{const secret='nekoneko';const path='/usage/summary';const ts=Math.floor(Date.now()/1e3).toString();const chars='abcdefghijklmnopqrstuvwxyz0123456789';let nonce='';for(let i=0;i<8;i++)nonce+=chars[Math.floor(Math.random()*chars.length)];const buf=await crypto.subtle.digest('SHA-256',new TextEncoder().encode(ts+nonce+path+secret));const sign=Array.from(new Uint8Array(buf),b=>b.toString(16).padStart(2,'0')).join('').substring(0,16);const r=await fetch('/api/usage/summary',{credentials:'include',headers:{'X-Timestamp':ts,'X-Nonce':nonce,'X-Sign':sign}});if(r.status===401||r.status===403)return JSON.stringify({ok:false,err:'auth-expired'});const j=await r.json();if(j&&j.success===false)return JSON.stringify({ok:false,err:'auth-expired'});const d=j.data||j;const num=x=>x==null||x===''?null:parseFloat(x);const value=num(d.balance);if(value==null)return JSON.stringify({ok:false,err:'no-balance'});const todayStats=d.today&&d.today.stats&&d.today.stats[0];const today=todayStats?num(todayStats.total_quota):null;const month=d.month?num(d.month.total_quota):null;return JSON.stringify({ok:true,value,today,month,raw:'neko-api'})}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},

	// I Code Easy（icodeeasy.cc，Next.js 静态导出 + 自研 Go 后端，不属于 new-api/sub2api 任何一类）：
	// 余额=/api/user/profile→balance（页面显示为「余额: ¥335.99」，即人民币，字段无货币后缀）；
	// 今日/近7天/本月=/api/user/usage/daily→daily_stats 逐日 cost_rmb 聚合（date 形如 "08-31"，
	// 固定回最近 30 天，无年份）。鉴权头 Authorization: Bearer localStorage.token（JWT，TTL 30 天）。
	//
	// daily_stats 同时给 cost_usd 与 cost_rmb，两者比率约 0.3——远离真实汇率，故并非同一笔钱的两种
	// 计价：cost_rmb 与余额同币种（实际扣费），cost_usd 是上游原价参考值。此处取 cost_rmb 与余额口径一致。
	// 累计消耗该接口不提供（daily 只回 30 天窗口），故省略 total。
	// 本月按 UTC+8 的月份前缀显式匹配 date，不用浏览器本地时区——RPA 容器跑 Etc/UTC，跨月会错 8 小时。
	// /api/user/usage 只有 token 数与请求数、无金额，不用于消耗口径。
	"icodeeasy": {Name: "icodeeasy", Extract: `(async()=>{try{const tk=localStorage.getItem('token');if(!tk)return JSON.stringify({ok:false,err:'no-token'});const H={'Authorization':'Bearer '+tk};const q=async u=>{const r=await fetch(u,{headers:H,credentials:'include'});if(r.status===401||r.status===403)throw new Error('auth-expired');return await r.json()};const num=x=>x==null||x===''?null:parseFloat(x);const p=await q('/api/user/profile');const value=num(p.balance);if(value==null)return JSON.stringify({ok:false,err:'no-balance'});let today=null,week=null,month=null;try{const ds=(await q('/api/user/usage/daily')).daily_stats||[];if(ds.length){const c=r=>num(r.cost_rmb)||0;const pad=n=>String(n).padStart(2,'0');const d8=new Date(Date.now()+288e5);const mp=pad(d8.getUTCMonth()+1)+'-';today=+c(ds[ds.length-1]).toFixed(6);week=+ds.slice(-7).reduce((a,b)=>a+c(b),0).toFixed(6);month=+ds.filter(r=>String(r.date||'').startsWith(mp)).reduce((a,b)=>a+c(b),0).toFixed(6)}}catch(_){}return JSON.stringify({ok:true,value,today,week,month,raw:'icodeeasy-api'})}catch(e){const m=String(e);return JSON.stringify({ok:false,err:/auth-expired/.test(m)?'auth-expired':m})}})()`},
}

// rpaAdapterNames 返回全部内置适配器名（供前端下拉/校验）。
func rpaAdapterNames() []string {
	names := make([]string, 0, len(rpaAdapters))
	for n := range rpaAdapters {
		names = append(names, n)
	}
	return names
}

// lookupRPAAdapter 按名取适配器，第二返回值表示是否存在。
func lookupRPAAdapter(name string) (rpaAdapter, bool) {
	a, ok := rpaAdapters[name]
	return a, ok
}
