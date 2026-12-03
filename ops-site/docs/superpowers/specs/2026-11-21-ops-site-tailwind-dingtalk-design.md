# ops-site 全面前端与钉钉原生小程序改造设计

> 日期：2026-11-21
> 状态：实施中（Web 与钉钉小程序第一阶段已落地）
> 范围：new-api/ops-site 前端、移动端体验、菜单导航、钉钉原生小程序
> 关联仓库：ripotala2024/new-api

> 当前 PR 范围：实施 Web 端 SPA、Tailwind 构建嵌入 Go、两类闪屏治理、旧 Feature 兼容承载和原生钉钉小程序首版。

当前 PR 已完成 Web SPA 入口、Tailwind 生产构建、Go embed 静态资源承载、根路径切换、iframe 兼容承载、原生钉钉小程序首版和相关回归测试调整。现有 Feature 页面、管理页、登录页和 benchmark 控制台的页面样式已集中到带页面作用域的 Tailwind 源码，公共卡片、按钮、表格、表单、弹窗和移动端布局由同一套产物提供。小程序已接入原生 AXML/ACSS/JavaScript 页面、钉钉 authCode 登录、本地 Bearer Session、启动聚合接口和高频 Tab 页面。页面特有的 Web 业务 DOM 与脚本继续保留，后续只替换业务交互层。


## 1. 决策摘要

本次改造采用以下目标方案：

1. ops-site Web 端整体迁移到 React + TypeScript + Tailwind CSS 的 SPA 架构。
2. Node/Bun 只负责前端构建，构建产物复制到 Go embed 静态目录，最终仍由 Go 单二进制运行并打包 Docker 镜像。
3. 菜单切换使用持久化 SPA 外壳和客户端路由，解决整页重载造成的闪屏。
4. 页面异步加载使用 Skeleton、查询缓存和旧数据保留，解决内容区空白闪屏。
5. 钉钉采用原生小程序，不采用 H5 微应用。
6. 原生小程序使用独立的 AXML、ACSS、JavaScript 页面，通过 ops-site Go API 工作。
7. Web 端和钉钉小程序共享设计 Token、图标规范、API 契约、权限语义和业务状态色。
8. Go 后端、station、upstream、authz、SQLite 命名空间和后台任务体系继续作为统一服务底座。

原有 vanilla 内嵌页面作为迁移期兼容入口保留。所有页面迁移完成并通过回归后，再评估删除旧页面。

## 2. 当前基线

### 2.1 Web 端

当前 ops-site 是独立 Go module，使用 net/http、Go embed 和 vanilla HTML/CSS/JavaScript。

公共前端文件主要位于：

- internal/shell/server/static/shell.css
- internal/shell/server/static/shell-nav.js
- internal/shell/server/static/shell-table.js

各 Feature 页面仍然包含较多内嵌样式和页面脚本。

当前 main 已经具备部分移动端能力：

- 768px 移动端断点
- 汉堡菜单和侧栏抽屉
- 移动端底部 Tab
- mhome 移动首页
- shell-table.js 卡片模式
- 移动端弹窗、筛选栏和触控尺寸适配
- 关联站点 iframe 页面

这些能力作为迁移期间的行为参考。页面级布局、查询状态、表格和表单将统一迁移到新的前端组件体系。

### 2.2 当前闪屏问题

当前 main 已经加入 ops-shell-ready 和外壳骨架占位，用于减少外壳异步注入造成的 FOUC。

菜单仍然使用整页导航。点击菜单后会重新加载 HTML、重新请求导航、重新初始化外壳和重新加载页面数据。当前机制无法保证外壳和内容区持续存在。

本次改造需要同时解决两类问题：

- 外壳闪屏。侧栏、顶栏和底部导航不能因为路由切换重新创建。
- 内容闪屏。页面请求期间不能清空内容区并显示空白区域。

### 2.3 当前构建问题

ops-site/CLAUDE.md 和 ops-site/README.md 仍把 vanilla 内嵌 UI、零前端构建链作为当前架构描述。

ops-site/scripts/build.sh 已经存在前端构建假设，但当前 Dockerfile 主要执行 Go 编译，两个构建入口需要在实施阶段统一。

本设计批准后，前端构建链、README 和 ops-site/CLAUDE.md 需要同步更新。

### 2.4 当前钉钉接入基础

当前 ops-site 已有钉钉 webhook 通知能力，本 PR 新增原生小程序客户端身份接入。

当前认证使用：

- 用户名密码
- ops_session HMAC Cookie
- authz 本地用户、角色和 Feature 权限
- 12 小时会话有效期

钉钉小程序使用 `dd.getAuthCode` 获取一次性授权码，Go 服务调用钉钉 v1.0 OAuth API 换取用户身份，再通过 `OPS_DINGTALK_USER_MAP` 映射现有 ops 用户并复用 RBAC。

## 3. 目标架构

~~~text
                    ┌──────────────────────────┐
                    │       ops-site Go        │
                    │ API / Auth / RBAC / Jobs │
                    └────────────┬─────────────┘
                                 │
              ┌──────────────────┴──────────────────┐
              │                                     │
     ┌────────▼────────┐                   ┌────────▼────────┐
     │ Web SPA          │                   │ DingTalk MiniApp │
     │ React + Tailwind │                   │ AXML + ACSS + JS │
     └────────┬────────┘                   └────────┬────────┘
              │                                     │
              └──────────────┬──────────────────────┘
                             │
                 统一 API 契约、权限和业务状态
~~~

### 3.1 Web 构建链

~~~text
ops-site/web source
        ↓
Node/Bun build
        ↓
ops-site/web/dist
        ↓
copy to internal/shell/server/static/app
        ↓
Go //go:embed
        ↓
ops-site binary
        ↓
final Docker image
~~~

Node/Bun 不进入最终运行镜像。最终镜像继续运行 Go 程序，前端资源成为 Go 二进制的一部分。

### 3.2 钉钉小程序构建链

~~~text
ops-site/dingtalk-miniapp source
        ↓
DingTalk miniapp build
        ↓
upload and publish in DingTalk platform
        ↓
miniapp calls ops-site HTTPS API
~~~

钉钉小程序不嵌入 Go 二进制。其源代码可以放在同一个 Git 仓库中，但发布物由钉钉开放平台管理。

## 4. Web SPA 设计

### 4.1 技术栈

- React
- TypeScript
- Tailwind CSS
- TanStack Router
- TanStack Query
- Zod 或等价运行时数据校验
- 现有 Go JSON API
- 现有 ops-site authz 权限语义
- 现有 OpsUI 交互规范的 React 版本

依赖版本应优先复用仓库 Web 端已经验证过的版本，避免 ops-site 单独引入另一套不兼容版本。

### 4.2 目标目录

~~~text
ops-site/
├── web/
│   ├── src/
│   │   ├── app/
│   │   ├── components/
│   │   ├── features/
│   │   ├── layouts/
│   │   ├── lib/
│   │   ├── routes/
│   │   ├── stores/
│   │   └── styles/
│   ├── package.json
│   ├── tsconfig.json
│   ├── vite.config.ts
│   └── dist/
├── dingtalk-miniapp/
│   ├── app.json
│   ├── app.js
│   ├── app.acss
│   ├── pages/
│   ├── components/
│   ├── services/
│   └── styles/
└── internal/
    └── shell/
        └── server/
            └── static/
                └── app/
~~~

本 PR 提交 `static/app` 中的生产产物，保证直接执行 Go build 时 embed 目录完整；Docker 和 `scripts/build.sh` 仍会在 Go 编译前重新生成并同步产物。无论采用哪种构建入口，Go build 前必须确保静态产物已经生成。

### 4.3 SPA 外壳

SPA 外壳负责：

- 侧栏
- 顶栏
- 关联站点 Tab
- 移动端底部 Tab
- 用户和权限状态
- 全局 Toast
- 全局 Dialog
- 页面级错误边界
- 页面级 Skeleton
- 外部站点 iframe 容器

外壳只初始化一次。路由切换只改变内容区。

权限和导航数据进入 Query Cache。导航数据加载失败时保留外壳结构，内容区显示明确的错误状态和重试操作。

### 4.4 路由策略

路由使用客户端路由，保留 Go 服务作为最终回退入口。

目标行为：

- 点击菜单使用客户端导航。
- 浏览器前进后退恢复对应页面。
- 刷新深链可以由 Go 服务返回 SPA 入口。
- 未迁移 Feature 通过兼容入口打开旧页面。
- 关联站点仍可使用 iframe 方案。
- 页面路由变化不重新创建侧栏和顶栏。

### 4.5 数据加载策略

每个页面使用统一的请求状态：

- 初次加载显示 Skeleton
- 已有缓存时保留旧数据并显示轻量刷新状态
- 请求失败显示可重试错误状态
- 空数据显示业务空状态
- 写操作期间保留按钮状态和操作反馈
- 401 自动进入小程序或 Web 对应的重新认证流程
- 403 显示权限状态，不跳转到空白页面

页面切换不得通过清空根节点制造加载空白。

## 5. Web 设计系统

### 5.1 Token 单一来源

建立独立 Token 文件，供 Web 和钉钉小程序生成各自的样式变量：

~~~text
ops-site/design/
├── tokens.json
├── icons/
├── status-map.json
└── interaction-rules.md
~~~

Token 至少包含：

- 背景色
- 表面色
- 边框色
- 主色
- 成功、警告、危险和未知状态色
- 文字颜色
- 圆角
- 阴影
- 间距
- 字体字号
- 移动端触控尺寸
- 顶栏和底部 Tab 高度

Tailwind 主题、Web CSS 变量和小程序 ACSS 变量都从该定义映射。

### 5.2 公共组件

第一批公共组件：

- AppShell
- Sidebar
- Topbar
- MobileTabbar
- PageHeader
- StatCard
- FilterBar
- DataTable
- MobileCardList
- Pagination
- Drawer
- Dialog
- ConfirmDialog
- Toast
- EmptyState
- ErrorState
- LoadingSkeleton
- StatusBadge
- StationPicker

页面不再各自实现按钮、状态徽章、表格、弹窗和加载状态。

### 5.3 Tailwind 使用约束

- Tailwind 用于布局、间距、颜色、响应式和状态样式。
- 复杂业务组件使用 React 组件封装。
- 动态状态使用完整 class 映射。
- 用户输入的颜色和运行时数值使用 CSS 变量或内联样式。
- 不在生产环境使用 Tailwind CDN。
- 不把 Tailwind class 拼接逻辑散落在页面中。
- 迁移期间需要明确 Preflight 对现有旧页面的影响。

## 6. Web 移动端体验

### 6.1 移动端布局

目标尺寸：

- 375px
- 390px
- 768px

目标行为：

- 侧栏变为抽屉
- 高频功能进入底部 Tab
- 表格优先转换为卡片
- 表单变为单列
- 筛选条件按优先级分层
- 弹窗支持内部滚动
- 触控目标不小于 40px
- 固定底部导航预留安全区
- 页面主体不产生无意义横向滚动

### 6.2 移动端高频页面

第一批优先迁移：

- 首页
- 报错监控
- 延迟预警
- 渠道余额
- 用户余额
- 渠道状态
- 关联系统

每个页面需要先确定移动端信息结构，再编写响应式样式。

### 6.3 Web 闪屏验收

必须验证：

- 首次进入页面没有裸内容闪现
- 菜单切换不重建外壳
- 菜单切换不出现整页白屏
- 路由加载期间显示 Skeleton
- 前进后退没有重复初始化外壳
- 站点 Tab 切换不丢失已有页面状态
- 刷新深链可以恢复
- 375px、390px、768px 和桌面宽度均无布局跳变

## 7. 钉钉原生小程序设计

### 7.1 页面定位

小程序用于移动端高频查看和处置，使用原生小程序页面，不采用 H5 微应用。

首批页面：

- 首页
- 告警
- 余额
- 渠道
- 系统

当前第一阶段已落地上述高频查看页面。报错详情、写操作和低频配置继续作为下一阶段页面，通过安全的 Web 深链进入 Web 运管平台。复杂低频配置是否纳入原生页面，按真实使用频率评估。

### 7.2 小程序底部导航

建议使用：

- 首页
- 告警
- 余额
- 渠道
- 系统

Tab 页面只承载高频任务。长列表进入详情页，危险操作使用明确确认和结果反馈。

### 7.3 小程序登录

~~~text
小程序启动
    ↓
dd.getAuthCode
    ↓
POST /api/dingtalk/miniapp/login
    ↓
Go 服务调用钉钉身份接口
    ↓
得到 DingTalk userid
    ↓
查询 ops 用户 dingtalk_userid 映射
    ↓
复用现有 RBAC
    ↓
返回小程序 Bearer Session
~~~

认证要求：

- AppKey 和 AppSecret 只保存在 Go 服务环境变量。
- 小程序不持有 AppSecret。
- 授权码只使用一次并立即换取身份。
- Bearer Session 使用短有效期。
- 401 时自动重新获取授权码。
- 未映射用户进入明确的无权限页面。
- 登录接口增加速率限制。
- 所有写操作继续走现有 RBAC 和审计逻辑。

### 7.4 小程序 API

本 PR 已实现 `POST /api/dingtalk/miniapp/login`、`GET /api/dingtalk/miniapp/bootstrap` 和 `GET /api/dingtalk/miniapp/web-session`。小程序登录返回短期 Bearer Session，后续请求可以直接复用已有 Feature API，服务端继续经过同一套 RBAC。复杂配置通过一次性 Web handoff code 建立普通 Web Cookie，避免把长期 Bearer Session 放进 Web URL。

优先复用已有 Feature API。需要聚合多个接口的页面增加移动端聚合接口，减少启动请求数量。

建议增加一个启动接口：

~~~text
GET /api/dingtalk/miniapp/bootstrap
~~~

返回：

- 当前用户
- 权限摘要
- 可见功能
- 告警概览
- 余额概览
- 渠道概览
- 站点列表
- 应用配置版本

写操作继续使用现有业务接口，服务端根据 Bearer Session 对应的用户执行权限判断。

### 7.5 小程序加载体验

- 启动阶段显示品牌化启动 Skeleton。
- 身份、权限和首页概览尽量并行加载。
- Tab 页面缓存最近一次结果。
- 页面返回时增量刷新。
- 网络失败保留上次成功数据。
- 所有操作显示进行中、成功或失败状态。
- 不用空白页面作为加载状态。
- 危险写操作必须显式确认。

### 7.6 Web 与小程序共享内容

共享：

- Token
- 图标语义
- 状态颜色
- API 字段语义
- 权限级别
- 错误码
- 空状态和错误状态文案
- 操作确认规则

不直接共享：

- React 组件
- Tailwind class
- 小程序 AXML 页面
- Web DOM 结构

## 8. 构建和部署

### 8.1 Web 构建

Docker 构建分为：

1. Node/Bun 前端构建阶段。
2. Go 编译阶段。
3. 只包含 Go 二进制和运行依赖的最终阶段。

Go build 前必须完成：

- Web dist 构建
- dist 复制到 Go embed 静态目录
- 静态资源存在性检查
- 资源版本信息生成

### 8.2 小程序发布

仓库使用官方 `dingtalk-design-cli`，安装和常用命令如下：

~~~text
npm install -g dingtalk-design-cli

# 新项目初始化时使用
ding init -o dingtalk-miniapp

# 本仓库已有脚手架，进入目录后使用
cd ops-site/dingtalk-miniapp
npm run dev
npm run lint
npm run preview
npm run upload
~~~

项目内标准发布技能位于 `.claude/skills/ops-site-dingtalk-publish/`。持久化发布配置统一使用 `ops-site/dingtalk-miniapp/.env`，DingTalk CLI 强制要求的 JSON 元数据只在脚本运行期间临时生成并清理。

小程序使用独立发布流程：

- 开发环境预览
- 钉钉真机测试
- Android 测试
- iOS 测试
- 企业内部灰度
- 正式发布

小程序构建产物不放入 Go Docker 镜像。

### 8.3 域名和网络

实施前确认：

- ops-site 有可被钉钉客户端访问的 HTTPS 域名。
- WAF、反向代理和 API 路由允许小程序请求。
- 小程序请求域名和 Webview 可信域名已经配置。
- 钉钉 OpenAPI 出站访问可用。
- 生产环境不把 AppSecret、Bearer Token 或站点 SK 写入前端。

## 9. 安全和权限边界

- Web 和小程序都只能通过 ops-site API 访问数据。
- 小程序 WebView 只允许加载配置过的 HTTPS Webview 可信域名。
- 小程序不直接访问主站数据库。
- 小程序不直接持有 station SK。
- Go 服务继续通过 Deps.Upstream 访问目标主站。
- 现有 authz Feature read/write 语义保持一致。
- 所有写操作继续审计。
- Bearer Session 与 Web Cookie 分开管理。
- 认证失败、权限失败和业务失败使用不同错误状态。
- 站点和钉钉身份映射修改必须有管理员权限。
- 外部链接和 iframe 继续遵守现有网络和安全约束。

## 10. 实施阶段

### P0 设计和构建地基

- 建立 Web 前端工程
- 建立 Token 定义
- 明确 Go embed 产物目录
- 统一 Docker 和本地构建入口
- 同步 README 和 ops-site/CLAUDE.md

### P1 Web 外壳

- SPA 外壳
- 客户端路由
- 权限上下文
- Skeleton 和错误边界
- 菜单切换无整页刷新
- 关联站点 Tab 保留

### P2 Web 公共组件和页面迁移

- Tailwind 主题
- 公共组件
- 首页
- 告警
- 余额
- 渠道
- 系统
- 其余 Feature 页面

### P3 钉钉认证和 API

- dingtalk_userid 映射
- 小程序登录接口
- Bearer Session
- bootstrap 接口
- API 权限复用
- 认证过期和重试

### P4 原生小程序

- 首页
- 告警
- 余额
- 渠道
- 系统
- 详情和写操作
- 缓存、Skeleton 和错误恢复

### P5 质量和发布

- Web 全量回归
- 小程序 Android/iOS 真机验证
- 多尺寸移动端验证
- Docker 构建验证
- 权限和安全测试
- 灰度发布

## 11. 验收标准

### Web

- Node/Bun 构建成功。
- Go build 可以嵌入完整前端资源。
- 最终 Docker 运行镜像不包含 Node/Bun。
- Web 桌面端功能保持完整。
- 375px、390px、768px 移动端无主要横向溢出。
- 菜单切换不整页刷新。
- 菜单切换没有外壳闪屏和内容白屏。
- 页面加载、空状态、错误状态和重试状态统一。
- 现有 Go API、RBAC 和写操作审计保持有效。

### 小程序

- 钉钉 Android 和 iOS 均可完成免登。
- 授权码失效后可以重新认证。
- 未映射用户不会获得权限。
- read/write 权限与 Web 端一致。
- 告警、余额、渠道和系统页面可以正常查看。
- 复杂配置可以通过一次性 Web handoff 打开 Web 运管台。
- 写操作有确认、执行中和结果反馈。
- 网络错误不会导致页面白屏。
- 小程序不会暴露 AppSecret、SK 或内部数据库信息。

### 构建和部署

- Go 单元测试通过。
- Web 类型检查、Lint 和生产构建通过。
- 小程序构建和真机预览通过。
- Docker 镜像构建和启动通过。
- WAF、HTTPS、API 路由和钉钉域名配置完成。

## 12. 后续需要确认

实施前还需要确认：

1. 下一阶段是否把报错详情和高频写操作继续下沉到原生页面。
2. 钉钉企业 AppKey、AppSecret、CorpId 和可见范围。
3. ops-site 当前对钉钉可访问的 HTTPS 域名，以及 Webview 可信域名。
4. Web 端是否继续保留旧 vanilla 页面作为完整回退入口，直到 SPA 全量迁移完成。

## 13. 参考资料

- Tailwind CLI  
  https://tailwindcss.com/docs/installation/tailwind-cli
- Tailwind 源码扫描  
  https://tailwindcss.com/docs/detecting-classes-in-source-files
- 钉钉小程序 getAuthCode  
  https://open.dingtalk.com/tools/explorer/jsapi?id=10295
- 钉钉小程序页面跳转  
  https://open.dingtalk.com/tools/explorer/jsapi?id=10033
