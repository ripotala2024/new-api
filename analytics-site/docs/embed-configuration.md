# 运管站嵌入会话：复用运营站点管理员 SK

新版分析站在真实 PG 镜像模式中默认提供嵌入认证入口，无独立开关、共享签名密钥或固定父站 Origin。旧 ANALYTICS_EMBED_SKEY_SECRET、ANALYTICS_EMBED_PARENT_ORIGIN 及旧锁列表、加密历史仅为兼容读取，不再参与认证。旧票据失效，升级两站后重新打开运营页。

## 认证链路

运管站超级管理员登录后，按已登记运营站点选择对应分析站访问地址（生产 HTTPS；本地回环 HTTP）；服务端使用该站既有管理 Access Token（SK）和 UID 调用分析站 /api/analytics/v1/embed/ticket。分析站以自己的固定只读 PG 来源、参数化 SELECT EXISTS 核验 users.id、access_token、status、role(10/100)、deleted_at 和 username。普通令牌、禁用/删除用户、非管理员和其他站点凭据均拒绝。仅用于原本具有全站日志/排行读取权限的管理身份，不支持站点受限的运管站用户。不会 SELECT 或返回 SK，不存入分析快照、不发给浏览器；需确保 HTTPS 反代不记录 Authorization 头，PG 不记录绑定参数。源端不可用或无相应字段权限则拒绝。不同站点若人为复用同一 SK/UID，须由管理员确保站点对应关系。

分析站随机进程签名密钥分别签发 frame grant（仅决定允许的父页面）、90秒一次性 ticket、30分钟按权限签发的 session。frame 通过 URL query 绑定精确父 Origin 与页面（HTTPS 或本地回环 HTTP），ticket 仅在 fragment；Redis SET NX 防重放，交换后仅在 iframe JS 内存持有 session，不依赖第三方 Cookie。嵌入请求显式传递 frame/session 头，不可借已有独立管理员 Cookie 提权。普通页面仍 frame-ancestors none，签发失败不开放 iframe。页面完整重载、进程重启或会话到期需从运管站重新打开；SK 撤销在下一次签发时生效，已有会话最长30分钟。独立管理员登录不变。演示模式不签发嵌入会话。ANALYTICS_INSECURE_HTTP 仅控制独立登录 Cookie，不再作为嵌入认证门禁；签发/交换/使用仍须满足原有身份、签名、过期及防重放规则。

## 运维

只需在运管站配置运营站点与分析站的访问地址绑定；无需为嵌入生成、保存或同步任何新密钥，不需改分析站 K3s 锁。分析站设置中的鉴权与集成只显示状态和 PG/Redis 检查结果。真正跨站换票时间为诊断证据，不等同于已验证实际浏览器渲染。账单中心支持读、写两级权限。运管站服务端仅在当前用户拥有账单中心写权限时请求 bill_write，分析站将其绑定到 bills 页面签名票据与会话。读权限仍仅能预览、查看、下载；写权限可确认生成、取消、作废与删除，不可访问独立站配置、同步、备份等管理接口。权限变化会使运管站 iframe 复用标记失效；已经签发的会话最长30分钟到期。两站须配套升级。

## TLS 终止与本地开发

生产允许 WAF / Nginx 对外提供 HTTPS、内部回源 HTTP。运管站使用原始请求 Host 及 TLS / X-Forwarded-Proto=https 推导对外 Origin；公网域名在未透传协议时保持 HTTPS 默认。本地 localhost、127.0.0.0/8、::1 的直接 HTTP 请求保留真实协议和端口，不再伪装为 HTTPS。配置表单仍核对完整 Origin（包括端口和协议）。反向代理应保留浏览器访问的 Host，覆盖而非追加客户端传来的 X-Forwarded-Proto，不允许公网直接访问明文后端。

允许本地 HTTP 运管站嵌入远端 HTTPS 分析站，也允许本地开发时回环 HTTP 分析站；仅当父站也是回环地址时允许后者，localhost 回源固定至回环 IP，防止把长期管理员 SK 发送到非回环明文目的地。其他 HTTP 地址、路径、账号密码、通配符和开放重定向仍拒绝。不需要新增环境变量，不需要本地 HTTPS 反代。WAF 层仍应禁止记录认证头并限制直接回源访问。

## November upstream PAT cutover

升级后的站点继续只在运管站登记一份管理凭据（PAT + UID）和原有两站地址。不新增共享密钥或鉴权地址。PAT 不会被传给分析站：运管站先用该站登记的 New API BaseURL 请求 `POST /api/analytics/embed/grant`（AdminAuth、log:read、UID 绑定），由主站读取最新角色、PAT 状态及 scope，签发 60 秒内有效的随机授权凭证 `aeg_...`。主站自动迁移 analytics_embed_grants 表，仅保存摘要及绑定信息，每小时清理过期记录。运管站将该凭证发给原分析站换票接口；分析站只从自己固定 PG 查询凭证与当前用户/PAT 一致性，以 Redis SET NX 保证单次使用，再沿用原有 frame/ticket/session 流程。两个 HTTP 跳转均禁止跟随重定向，不向浏览器暴露 PAT 或主站凭证。新 PAT 请求失败不得降级为旧协议。

普通页面及只读账单使用 log:read；账单写入还需 billing:write，且必须同时具有运管站账单写权限。错误概览需 root + ops:read，错误治理及告警投递需 root + ops:write，三者还需要 log:read。scope 是精确授权：ops:write 不自动包含 ops:read，billing:write 不代替 log:read。已经签发的分析站 session 仍最长 30 分钟，撤权/过期/降权在下一次换票生效；主站短时凭证在实际换票时检查实时变更，过期即拒绝。旧源库无 PAT 表时保留旧 SK 兼容；升级后读取实际 LegacyAccessTokenRetireAt，达到退役期限立即拒绝旧 SK，不因缺失或无效退役配置退回旧鉴权。旧分析站不能识别新协议，三个站点需配套升级，先迁移主站，确认分析站 PG SELECT，再升级分析站与运管站，最后在测试环境切换站点 PAT。不得在生产修改退役期限。

对使用非 root 只读 PG 角色的部署，升级后由 DBA 对原有只读角色授予所需列的 SELECT（不能授予 INSERT/UPDATE/DELETE）：analytics_embed_grants 的 hash,user_id,token_id,token_ref,scope_hash,role,auth_version,page,parent,bill_write,expires_at；user_access_tokens 的 id,user_id,token_hash,scopes,expires_at；users 增加 auth_version；options 的 key,value（如果该表中含敏感设置，应先审查该角色的隔离及权限，不建议直接扩大对整表的访问）。当前源 PG 账户已有所需权限时无需额外配置。不要将原始 PAT、短期凭证或 session 写入日志。上述迁移、最小权限、真实三站实测均是 #47 合并门禁，尚非验收通过。
