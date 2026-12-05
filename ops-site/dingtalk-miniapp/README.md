# ops-site DingTalk Miniapp

原生钉钉小程序入口，使用 DingTalk Design CLI 管理。

## CLI

先安装 Node.js 和官方 CLI：

```bash
npm install -g dingtalk-design-cli
ding -v
```

在本目录执行：

```bash
npm run lint
npm test
npm run dev
npm run preview
npm run upload
```

这些脚本从本目录的 `.env` 读取配置。运行期间会为 DingTalk CLI 临时生成其要求的 JSON 文件和运行时 `app.js`，命令结束后自动恢复并清理。项目不提交任何凭据配置 JSON。官方 CLI 提供 `ding init`、`ding dev`、`ding preview`、`ding upload` 和 `ding lint`。本仓库保留 `mini.project.json` 作为 CLI 必需的项目元数据。

## 标准发布技能

仓库内置标准发布技能，包含预检、Lint、预览和上传动作：

```bash
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh check
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh lint
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh preview
bash .claude/skills/ops-site-dingtalk-publish/scripts/publish.sh publish --yes
```

正式上传前会检查源码是否已提交、API 地址是否为 HTTPS、CorpId 是否已配置以及 CLI 凭据是否可用。技能脚本不会输出或提交 AppSecret、API token 和服务端 SK。

## 本地配置

复制环境模板并填写：

```bash
cp .env.example .env
```

`.env` 至少配置：

- `DINGTALK_API_BASE_URL`，可被钉钉客户端访问的 HTTPS ops-site 地址
- `DINGTALK_CORP_ID`，企业 CorpId
- `DINGTALK_MINI_APP_ID`，小程序 miniAppId
- `DINGTALK_API_TOKEN`，DingTalk CLI API token

生产环境的 AppKey、AppSecret 和用户映射只配置在 ops-site Go 服务：

- `OPS_DINGTALK_CLIENT_ID`
- `OPS_DINGTALK_CLIENT_SECRET`
- `OPS_DINGTALK_USER_MAP`（仅首次初始化的历史映射建议，不自动授权）
- `OPS_DINGTALK_SESSION_KEY`（新版托管模式不再使用，服务端在线生成独立密钥）

服务端配置示例见 `ops-site/.env.example`。

小程序只调用 `POST /api/dingtalk/miniapp/login`，不会保存 AppSecret。

## Web 管理台

V0.3 起整个小程序采用唯一原生身份入口 + 持久 H5 WebView。小程序先调用 `/api/dingtalk/miniapp/web-session?target=/miniapp/workspace`，服务端验证绑定、RBAC 和一次性短时 handoff code，建立独立可撤销的 WebView Cookie，默认进入经营总览（无权限时进入更多），不会把长期 Bearer Session 放进 Web 地址。旧版本的指定业务目标 handoff 继续兼容。

需要在钉钉开放平台安全中心配置：

- ops-site API HTTPS 域名
- Webview 可信域名

## V0.3 H5 页面与导航

- 首页：经营总览，不再渲染单独原生工作台。
- 监控：复用 Web 错误监控（报错、延迟预警、扣费异常）。
- 余额：复用 Web 余额监控（渠道余额、用户余额）。
- 日志：复用 Web 日志查询。
- 助手：保留不可点击的暂未开放占位，无路由、无业务请求。
- 更多：真实姓名、运管账号、角色，及其他经后端权限过滤的功能和关联系统。无经营总览权限的员工默认进入更多。

钉钉原生 TabBar 最多 5 项、WebView 自动覆盖页面组件，故不再设置原生 TabBar；在经服务端确认的钉钉 WebView 会话中显示唯一六项 H5 导航，隐藏普通浏览器侧栏、四项底部导航及重复工具栏。复用运管站 teal 设计 token 与已有业务组件，不修改普通 Web 布局。会话过期或撤销后不进入普通密码登录页，尝试通过官方 WebView 消息桥回到原生免登入口；不支持消息桥的客户端可关闭小程序后重新进入。消息仅允许固定重新验证指令，不能传入身份、目标 URL 或授权凭据。

`bootstrap` 统一使用新版 SPA 导航与有效权限；移动端请求带 `X-Ops-Miniapp: 1`，无效会话返回 JSON 401，不进入 HTML 登录页。客户端对只读请求自动重新免登一次，不重放写请求。Web handoff 一次性有效且目标由服务端授权。

发布前必须先部署兼容 V0.3 的 ops-site 后端与 SPA。使用真实企业授权码验证钉钉 Android/iOS 免登、账号未映射、角色撤权、续期、受限角色、WebView 跳转、可信域名与 Cookie。K8S 示例 Secret 已预留免登配置；不得提交任何真实凭据或把发布 token 包入小程序运行时资源。现有一次性 Web handoff 保存在单实例进程内；多副本需共享状态或可靠的粘性路由，不在本版本范围内。

`npm run lint` 仅检查 JavaScript 语法；`npm test` 执行 mock SDK 回归，二者均不替代官方 CLI 预览、正式编译或真机验证。

### 企业内部应用免登

V0.2 使用企业内部小程序 `dd.getAuthCode` 免登码；后端先获取并缓存企业应用 accessToken，再调用 `/topapi/v2/user/getuserinfo` 换取企业成员 userid/unionid。首次免登由服务端验证企业身份后自动生成待审批申请；超级管理员在 Web 运管站「系统与运维 → 钉钉应用管理」选择已启用的运管账号并审批。历史映射仅作为建议，不自动授权。默认 API 地址分别为 `https://api.dingtalk.com` 和 `https://oapi.dingtalk.com`。不将企业应用密钥或 accessToken 下发小程序。真实应用权限、企业授权与设备 SDK 行为必须在预览中验证。

### 在线审批及会话安全

- 管理员在 Web 运管站「系统与运维 → 钉钉应用管理」配置 AppKey / AppSecret、免登开关和 1–24 小时会话有效期。首次启动从旧环境变量导入应用凭据；此后以本地 `data/dingtalk.db` 为准，历史映射只作为审批建议。请备份数据库与现有 `OPS_SECRET_KEY`。独立密钥由服务端安全随机生成，配置及密钥使用由 `OPS_SECRET_KEY` 域隔离派生的 AES-GCM 密钥加密，不返回明文。
- 首次真实钉钉免登验证后创建唯一待审批申请。未审批、拒绝、撤销的用户没有业务 session；管理员可重新开放申请，需再次审批。绑定仅允许有效的普通运管账号，不允许绑定环境变量超级管理员。同一运管账号只允许一个生效绑定。
- 解绑/撤销、账号停用/删除会作废旧绑定世代，原生 Bearer、未消费 handoff 与由其建立的运管站 WebView Cookie 均无法继续访问；恢复账号不会自动恢复钉钉授权。已加载的外部系统独立会话仍遵循各系统自身的会话管理，需要另外撤销。
- 密钥可在线平滑轮换（最多保留一个旧密钥，过渡期不超过 120 分钟）或强制轮换（立即作废旧会话）；不影响普通 Web 账号 Cookie。修改应用配置也会强制换钥，换 AppKey 清空原绑定以重新审批。运管站 WebView 会话受原生会话最大有效期约束，不会通过 keepalive 转成永久普通 Cookie。
- 管理操作及申请事件写入本地事务审计；管理页展示最近 50 条，关键动作同时写入现有运管审计。当前生产部署为单实例；多副本共享状态、企业通讯录离职事件订阅与跨站会话注销另行评估。首次发布前必须完成真实钉钉预览和离职撤权测试。

### GitHub Actions 自动构建

在仓库 Settings → Secrets and variables → Actions 中配置四个独立 Secrets：
`DINGTALK_API_BASE_URL`、`DINGTALK_CORP_ID`、`DINGTALK_MINI_APP_ID`、`DINGTALK_API_TOKEN`。
无需将服务端 AppSecret 或签名密钥配置到 GitHub。

- 合并 main 后，相关代码变更自动触发 **Ops DingTalk release** 预览构建；亦可在 Actions 手动选择 preview。
- 测试确认后，手动选择 main、operation=upload 并勾选 confirm_upload；上传只是生成钉钉开放平台版本，员工正式可见仍由管理员在钉钉后台发布。
- 发布工作流固定 CLI 1.0.10、Node 20，并只在 main 上读取 Secrets。构建使用独立临时目录，复制运行时文件，发布 Token 只通过 CLI 参数传递，不写入小程序源码或配置包；不上传原始 CLI 日志或整个工作目录。
- 预览链接或上传版本号以 Actions Summary 的真实 CLI 成功结果为准；CLI 返回 0 但缺少成功结果时仍判定失败。实际 CLI 兼容性及首次真实发布需要验证。

CI 的发布步骤使用官方 `dingtalk-miniapp-opensdk@1.0.8` 直接调用非交互式 previewBuild / miniUpload，避开旧 CLI 外壳的启动依赖；本地仍支持 `ding`。预览明确检查请求安全域名和 WebView 域名，不关闭安全校验。仅输出经过白名单约束的 SDK 错误类型、平台错误码和 HTTP 状态码，不回显原始响应或凭据。

### 构建失败定位

PR CI 的 `compiler-smoke` 使用固定版本 OpenSDK 下载真实原生编译器并打包隔离后的源码，完全不使用发布 Secrets，也不会创建钉钉版本或上传。另探测官方 SDK 依赖的公开调试服务（仅报告 HTTP 状态与 curl 退出码）。main 发布日志输出白名单阶段：SDK 初始化、官方编译器下载/打包/编译、钉钉 API 获取上传凭证、OSS 上传、预览任务创建及状态；网络事件只显示服务类别和 HTTP 状态。原始 SDK 异常、HTTP 请求内容与发布凭据不回显。源包烟测不等同于真机预览编译。

预览查询按官方 `mpdev.previewbuild.status.get` 结果的 `status`、`finished`、`result_url` 判断，状态 3（失败）或 5（超时）不会因旧 SDK 已 resolve 而误判成功。允许从实际查询结果恢复 SDK 丢失的预览 URI，安全兼容完整 URI 的编码格式；没有有效链接时仍失败，不生成猜测链接。CI 仅输出固定的状态分类 `preview_status`、`preview_finished`、`preview_link`，不输出云端原始响应。此阶段仅验证预览，不自动创建正式版本。

### V0.2.1 自动免登入口与诊断

- V0.2.1 引入统一身份门禁，V0.3 将门禁收敛到唯一原生入口；检查当前钉钉企业、一次性授权码、服务端身份与绑定权限，未通过不显示业务内容。待审批申请自动生成；审批后点击刷新状态，不重复创建申请。企业不匹配时拒绝免登，不自动跨企业使用凭据。
- `dd.getAuthCode` 与 `dd.httpRequest` 错误分阶段显示，包含钉钉 SDK 数字错误码（若有），避免通用「无权调用」。HTTP 安全域名须为应用实际部署域名；修改安全域名后重新构建预览。V3 登录握手对已处理的验证失败返回结构化 state=error（无 session），兼容旧客户端 HTTP 错误处理；业务 API 仍使用原鉴权。
- Web 超管「钉钉应用管理」增加测试钉钉连接（实际获取应用 accessToken，不返回密钥）及最近一次服务端登录诊断。若后者一直为空，说明当前进程未收到登录请求或请求在网关前失败；仅记录最后一次结果，重启后清空。连接测试通过不代表手机免登权限通过。若钉钉拒绝 dd.getAuthCode，核对企业 CorpId、应用类型、测试成员/应用可见范围及安全域名，并查看调试面板的实际 JSAPI 错误码。

### V0.2.2 免登请求编码兼容

真机 V0.2.1 返回 HTTP 400 invalid_auth_code，表明服务端登录请求体解析失败，尚未调用钉钉身份交换接口。新版免登使用钉钉原生 HTTP 文档示例的 `application/x-www-form-urlencoded` + object data，标准化 Content-Type；其他 JSON POST 显式序列化。后端仅接受单字段 `auth_code` 的 JSON 或表单请求体，兼容旧 SDK 将精确表单错误标记为 JSON 的场景；拒绝空体、错误编码、重复字段、URL query 授权码与超限请求。日志仅记录固定失败分类，不记录授权码。需要先更新运管站，再测试 V0.2.2 预览。测试通过不代表实际钉钉身份已验证，仍需真机确认待审批记录。

### V0.3.0 发布验收

先更新 ops-site 镜像（包含新版 SPA 和 WebView handoff），再使用 V0.3 预览包。GitHub Secrets、企业绑定及签名密钥无需调整，不新增数据库表。真机确认：首次/回前台自动免登、待审批阻断、经营总览直接打开、六项导航不重复、站点切换、日志与余额及监控真实 Web 页面、更多真实姓名及角色、无权限项禁用、助手不可访问、会话撤销与重新免登。普通浏览器仍使用原布局。关联分析站的独立 iframe 会话仍沿用现有协议与 RBAC，不扩大本次变更范围。

### V0.3.1 前后台恢复与白屏修复

- 原生会话仍由后台配置 1–24 小时（首次默认 12 小时）；一次性 Web handoff 仍为两分钟且只能兑换一次。热恢复不清除有效 native token；原始 WebView src 被系统重新加载时，仅在已有独立验证通过的 dt Cookie 下跳转工作台，不重新签发 Cookie、不延长有效期。撤权、停用、换钥和账号权限检查保持不变。
- 钉钉 WebView Cookie 增加与服务端签名到期时间一致的 Max-Age，避免客户端时钟差导致过早删除。网络恢复时遇到 SDK error 12 的只读请求可使用官方建议的 impl=dt 单次重试；不重放授权码或写请求。
- 网页会话确需恢复时，原生使用 dd.redirectTo 关闭旧页面并创建新的 WebView，优先复用有效原生会话，避免同一个 native view 的移除/添加竞态。正在检查授权时收到恢复信号会排队而非丢弃；支持消息桥的客户端通过固定 ready 消息确认 H5 已加载。恢复失败有次数限制及原生重试入口，不要求重启整个钉钉。无桥或不支持跳转的客户端仍需真机验证回退表现。
- 先部署新版运管站，再预览 V0.3.1。重点验收短时反复切后台、长时恢复、网页 Cookie 丢失、网络断开恢复、真正过期、绑定撤销及密钥轮换；不得因旧 handoff 重放取得任何新身份或延长会话。普通浏览器及分析站独立会话协议不变。
