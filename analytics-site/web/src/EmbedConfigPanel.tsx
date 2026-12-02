export const embedKeys=['ANALYTICS_EMBED_SKEY_SECRET','ANALYTICS_EMBED_PARENT_ORIGIN']
export type EmbedStatus={available:boolean;secure_cookies:boolean;authentication:string;last_accepted_at?:number}
export default function EmbedConfigPanel({view,disabled,onTest,Btn,Badge}:any){
 const s:EmbedStatus|undefined=view.embed
 if(!s)return null
 return <section data-testid="embed-config-panel" className="mx-5 my-4 space-y-3 rounded-xl border border-line bg-slate-50 p-4 text-sm">
  <div className="flex flex-wrap items-center justify-between gap-2"><h3 className="font-semibold">嵌入会话 · 管理员 SK 鉴权</h3><Badge tone={s.available?'good':'warn'}>{s.available?'默认可用':'需要真实 PG 镜像模式'}</Badge></div>
  <p className="text-xs leading-6 text-muted">无需任何独立的嵌入密钥、启停开关或父站域名配置。运管站使用已登记的运营站点 SK 和 UID 申请一次性票据，分析站只读核对本源 PG 管理员身份；只有成功签发的票据可以建立限定父页面的只读会话。</p>
  <div className="rounded-lg border border-line bg-white p-3 text-xs leading-6"><b>最近成功换票</b><div>{s.last_accepted_at?new Date(s.last_accepted_at*1000).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',hour12:false}):'本次启动尚无成功换票记录'}</div><p className="text-muted">请在运管站运营入口绑定本分析站访问地址（生产 HTTPS，本地回环 HTTP 也支持），现有站点 SK 无需再次录入。旧嵌入环境变量和配置锁已退役，不影响新认证。普通管理页面仍禁止嵌入。WAF / Nginx 终止 TLS 或独立登录 Cookie 的 HTTP 调试设置不会禁用嵌入认证。</p></div>
  <Btn disabled={disabled||!s.available} onClick={onTest}>检查来源认证与 Redis 防重放</Btn>
  <p className="text-xs text-muted">本地检查仅核对 PG 鉴权字段权限和 Redis 防重放，不读取用户密钥；真实换票及浏览器渲染需从运管站打开运营页面。</p>
 </section>
}
