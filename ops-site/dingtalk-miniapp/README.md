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
- `OPS_DINGTALK_USER_MAP`
- `OPS_DINGTALK_SESSION_KEY`

服务端配置示例见 `ops-site/.env.example`。

小程序只调用 `POST /api/dingtalk/miniapp/login`，不会保存 AppSecret。

## Web 管理台

复杂配置通过原生 `web-view` 页面进入。小程序先调用 `/api/dingtalk/miniapp/web-session?target=...`，服务端按当前 RBAC 校验并将目标 SPA 页面绑定到一次性短时 handoff code，再建立普通 Web Cookie 后跳转到 `/app/#...`，不会把长期 Bearer Session 放进 Web 地址。

需要在钉钉开放平台安全中心配置：

- ops-site API HTTPS 域名
- Webview 可信域名

## V0.2 页面与权限

- 首页：当前可见的动态入口、报错/延迟预警计数与监控名单余额摘要；经营总览通过分析站 WebView 进入。
- 监控：报错监控、延迟预警、扣费异常，按子功能独立权限展示，支持站点筛选及分页。详情和处置进入对应 Web 工作区。
- 余额：渠道余额（最近采集记录）与用户余额（启用巡检名单最近快照，非全量），无需在首页主动拉取主站全量用户和令牌。
- 渠道：按运营站点查询渠道状态、最近一小时错误数/错误率，支持搜索和分批显示；写操作仍在 Web 中完成。
- 更多：根据新版导航及细粒度权限展示分析站、测试、运维、关联系统等全部已授权入口。
- 底部原生 Tab 固定，未授权 Tab 显示无权限，不请求未授权业务数据。

`bootstrap` 统一使用新版 SPA 导航与有效权限；移动端请求带 `X-Ops-Miniapp: 1`，无效会话返回 JSON 401，不进入 HTML 登录页。客户端对只读请求自动重新免登一次，不重放写请求。Web handoff 一次性有效且目标由服务端授权。

发布前必须先部署兼容 V0.2 的 ops-site 后端。使用真实企业授权码验证钉钉 Android/iOS 免登、账号未映射、角色撤权、续期、受限角色、WebView 跳转、可信域名与 Cookie。K8S 示例 Secret 已预留免登配置；不得提交任何真实凭据或把发布 token 包入小程序运行时资源。现有一次性 Web handoff 保存在单实例进程内；多副本需共享状态或可靠的粘性路由，不在本版本范围内。

`npm run lint` 仅检查 JavaScript 语法；`npm test` 执行 mock SDK 回归，二者均不替代官方 CLI 预览、正式编译或真机验证。

### 企业内部应用免登

V0.2 使用企业内部小程序 `dd.getAuthCode` 免登码；后端先获取并缓存企业应用 accessToken，再调用 `/topapi/v2/user/getuserinfo` 换取企业成员 userid/unionid。`OPS_DINGTALK_USER_MAP` 使用真实 userid 或 unionid 绑定运管账号；两者同时配置时必须指向同一账号。默认 API 地址分别为 `https://api.dingtalk.com` 和 `https://oapi.dingtalk.com`。不将企业应用密钥或 accessToken 下发小程序。真实应用权限、企业授权与设备 SDK 行为必须在预览中验证。
