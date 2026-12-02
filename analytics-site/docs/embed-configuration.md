# 运管站嵌入会话：复用运营站点管理员 SK

新版分析站在 HTTPS 镜像模式中默认提供嵌入认证入口，无独立开关、共享签名密钥或固定父站 Origin。旧 ANALYTICS_EMBED_SKEY_SECRET、ANALYTICS_EMBED_PARENT_ORIGIN 及旧锁列表、加密历史仅为兼容读取，不再参与认证。旧票据失效，升级两站后重新打开运营页。

## 认证链路

运管站超级管理员登录后，按已登记运营站点选择对应分析站 HTTPS 地址；服务端使用该站既有管理 Access Token（SK）和 UID 调用分析站 /api/analytics/v1/embed/ticket。分析站以自己的固定只读 PG 来源、参数化 SELECT EXISTS 核验 users.id、access_token、status、role(10/100)、deleted_at 和 username。普通令牌、禁用/删除用户、非管理员和其他站点凭据均拒绝。仅用于原本具有全站日志/排行读取权限的管理身份，不支持站点受限的运管站用户。不会 SELECT 或返回 SK，不存入分析快照、不发给浏览器；需确保 HTTPS 反代不记录 Authorization 头，PG 不记录绑定参数。源端不可用或无相应字段权限则拒绝。不同站点若人为复用同一 SK/UID，须由管理员确保站点对应关系。

分析站随机进程签名密钥分别签发 frame grant（仅决定允许的父页面）、90秒一次性 ticket、30分钟只读 session。frame 通过 URL query 绑定精确 HTTPS 父 Origin 与页面，ticket 仅在 fragment；Redis SET NX 防重放，交换后仅在 iframe JS 内存持有 session，不依赖第三方 Cookie。嵌入请求显式传递 frame/session 头，不可借已有独立管理员 Cookie 提权。普通页面仍 frame-ancestors none，签发失败不开放 iframe。页面完整重载、进程重启或会话到期需从运管站重新打开；SK 撤销在下一次签发时生效，已有只读会话最长30分钟。独立管理员登录不变。演示或非安全 HTTP 模式不签发嵌入会话。

## 运维

只需在运管站配置运营站点与分析站的 HTTPS 地址绑定；无需为嵌入生成、保存或同步任何新密钥，不需改分析站 K3s 锁。分析站设置中的鉴权与集成只显示状态和 PG/Redis 检查结果。真正跨站换票时间为诊断证据，不等同于已验证实际浏览器渲染。原账单中心权限由并行菜单改造单独验收，本方案不扩大账单写入或制品下载权限。
