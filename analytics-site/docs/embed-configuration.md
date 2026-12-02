# 运管站嵌入会话在线配置

分析站「系统设置 → 鉴权与集成 → 嵌入会话配置」。没有新增独立的持久化 enable 环境变量：只有签名密钥与 HTTPS Origin 均有效才启用；关闭以同一配置事务保存两个空值。保持原部署变量兼容。重启后生效。

## 既有 K3s / 手工安装模板的首次授权
新版安装模板默认允许 Portal 管理，但签名密钥及 Origin 为空，嵌入仍关闭；安装向导可以选择保持部署锁定。旧站点不会自动解锁：升级支持本功能的镜像、在 Portal 确认加密和历史配置状态后，通过安装向导第10项「允许后台管理嵌入会话」显式确认，或由部署管理员在 Kuboard 本实例 ConfigMap 的 ANALYTICS_CONFIG_LOCKED 中仅移除 ANALYTICS_EMBED_SKEY_SECRET、ANALYTICS_EMBED_PARENT_ORIGIN 两个键（保留其余），确保 ANALYTICS_CONFIG_MASTER_KEY 原有值有效、ANALYTICS_INSECURE_HTTP=0，安全重启。无需修改 ServiceAccount/Role 或授权 Secret API。任一键被锁定时在线修改整个嵌入配置均拒绝；重新锁定并重启后部署值优先。默认空配置解锁后仍关闭；已有部署值或曾被锁遮蔽的 Portal 覆盖值可能生效。若界面检测到被锁定遮蔽的历史配置，应先由部署管理员核实并清理旧值，不直接解锁。不要更换已有配置加密主密钥。无主密钥或不安全 Cookie 模式不能在线管理。

## 启用与验收
1. 两站应只通过受控 HTTPS 入口访问。运管站 Origin 必须是 scheme + host + optional port，不含路径、query、fragment、账号密码。
2. 开启嵌入，填入运管站 Origin；浏览器通过 Web Crypto 生成 32 随机字节的十六进制专用签名密钥，也可输入已有密钥。复制新密钥到运管站 Secret（OPS_ANALYTICS_EMBED_SKEY_SECRET）；运管站 ConfigMap 设置 OPS_ANALYTICS_EMBED_URL 为分析站 HTTPS Origin。
3. 检查配置与 Redis 防重放（一次 NX 成功、再次 NX 拒绝，短 TTL 隔离探针，不写业务数据，不发起任意 HTTP 请求）。使用原配置预览、确认保存流程；启用/换密钥保存前再次检查 Redis；配置 AES-256-GCM 加密，旧密钥不回显。关闭不依赖 Redis。
4. 在安全时机重启两个服务，从运管站超级管理员入口打开经营总览、日志查询或分类排行；刷新分析站设置，可看到当前进程最后一次成功验签/防重放/发放会话的时间。该证据不代表浏览器 Cookie/iframe 已成功渲染；不得将本地检查当作对端联通成功。重启清除进程证据。
5. 默认关闭；不变更对客权限或已有只读路由白名单。不扩大可公开访问的来源。账单中心由并行 PR #34 负责；当前账单创建/取消/作废/删除/制品下载是独立权限边界，不能仅为显示入口而将整套 /bills API 加入嵌入白名单。

## 验证
覆盖成对配置、部署锁、缺少加密主密钥、HTTPS、安全 Cookie、保存和重启、密钥掩码、Redis NX 探针、禁用。真实跨站签名/浏览器验证仍需实际部署配置。
