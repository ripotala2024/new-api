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

复杂配置通过原生 `web-view` 页面进入。小程序先调用 `/api/dingtalk/miniapp/web-session`，服务端签发一次性短时 handoff code，再建立普通 Web Cookie 后跳转到 `/app/`，不会把长期 Bearer Session 放进 Web 地址。

需要在钉钉开放平台安全中心配置：

- ops-site API HTTPS 域名
- Webview 可信域名

## 页面

- 首页，用户、权限、站点和待处理告警摘要
- 告警，报错事件列表和详情入口
- 余额，用户余额监控摘要
- 渠道，站点与高频运维入口
- 系统，当前身份、权限和 Web 管理台入口
