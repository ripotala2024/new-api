# P18 Classic 功能承接

用 `git diff 640e3313ee9393ef37eea7d484a0c2408f56bee6 f95abcb3743dcf13b6eb5cfa65e44a5a140b1448 -- web/classic` 核对历史增量，再追踪候选 `db423373bea6f6a545244c088a21dff3a6f2d6db` 中的统一页面、API 调用和现有测试。旧 Classic 的 27 条变更路径均有对应处置。

| 旧路径（相对于 `web/classic/src`） | 统一界面的承接 |
| --- | --- |
| `App.jsx` | `/bills` 保持管理员路由。原 `/console/bill` 增加跳转，保留查询参数和片段。 |
| `components/layout/SiderBar.jsx` | `use-sidebar-data.ts` 有管理员 Bills 项和分类统计项。补齐 `/console/ranking` 书签跳转及 Bills 模块可见性。 |
| `components/table/channels/ChannelsColumnDefs.jsx` | `features/channels/components/data-table-row-actions.tsx` 提供预估 Token 计费启停。缺少旧字段时按开启显示，显式 `false` 关闭。 |
| `components/table/tokens/modals/EditTokenModal.jsx` | `api-keys-mutate-drawer.tsx` 及 `api-key-form.ts` 承接 `trace_disabled`。创建请求、读取旧记录和状态往返已有用例，设置影响后续采集。 |
| `components/table/usage-logs/UsageLogsActions.jsx` | 公共界面设置提供紧凑密度。使用日志的统计查询由 `statsVisible` 控制，默认关闭，主动开启后请求匹配当前视图的统计接口。 |
| `components/table/usage-logs/UsageLogsColumnDefs.jsx` | `TimingMetricsCell` 读取毫秒并转换成秒，流式请求的缺失或非正首 Token 延迟显示 `N/A`。 |
| `components/table/usage-logs/UsageLogsFilters.jsx` | `CommonLogsFilterBar` 承接普通及移动端筛选和重置，补齐管理员 IP 筛选和流异常类型，重置恢复默认一小时窗口。 |
| `components/table/usage-logs/components/UsageLogsDateRangePicker.jsx` | `CompactDateTimeRangePicker` 支持滚动及自然日预设、手动确认、放弃草稿。明确点击搜索后刷新滚动窗口，同次查询的翻页时间固定。 |
| `components/table/usage-logs/index.jsx` | `features/usage-logs` 负责列表、详情及可选汇总。Classic 错误统计下钻由 `SHOW_LOG_STAT=false` 关闭，此入口未迁入统一界面，跨站错误分析按 G7 验收。 |
| `constants/console.constants.js` | `lib/filter.ts` 集中提供全部 13 个预设，含 5 分钟至 30 天的滚动时间及今天、昨天、本周、本月。 |
| `helpers/log.js` | `lib/format.ts` 保留历史上游用量判定规则及测试。详情中的回查证据单独展示，结算字段由后端确定。 |
| `helpers/render.jsx` | Sidebar 的 Bills 项复用 `ReceiptText`，无需旧图标分发。 |
| `hooks/channels/useChannelsData.jsx` | `channel-actions.ts` 通过统一权限检查和 `updateChannel` 修改 `estimate_token_billing`，错误按新版接口处理。 |
| `hooks/common/useSidebar.js` | `use-sidebar-config.ts` 保留管理员全局限制与个人偏好两层判定。缺失的历史 `admin.bill` 用默认开启补齐，已有 `false` 保留。 |
| `hooks/usage-logs/useUsageLogsData.jsx` | 新版列表和流式导出共用 `buildApiParams`。管理员才附加 IP，`stream_error` 映射为消费日志 `type=2` 与 `stream_status=error`。详情的回查用量受管理员显示条件限制。折叠统计区没有自动发起高成本统计及错误下钻。 |
| `i18n/locales/en.json` | 迁至 `en.json` 的英文键。核对账单 ZIP、令牌轨迹、回查、时间预设、渠道与排行语义。界面以文件类型 `Archive` 标记 ZIP，预估计费按钮文案由新的状态和权限定义。 |
| `i18n/locales/fr.json` | 对照法语账单 ZIP 与时间预设，统一文件类型及按钮术语。 |
| `i18n/locales/ja.json` | 对照日语账单 ZIP 与时间预设，统一文件类型及按钮术语。 |
| `i18n/locales/ru.json` | 对照俄语账单 ZIP 与时间预设，统一文件类型及按钮术语。 |
| `i18n/locales/vi.json` | 对照越南语账单 ZIP 与时间预设，统一文件类型及按钮术语。 |
| `i18n/locales/zh-CN.json` | 迁至 `zh.json`。保留预设、账单类型、轨迹、回查和排行榜。余额调整独立使用增量操作及提示。 |
| `i18n/locales/zh-TW.json` | 对照繁中账单 ZIP 与时间预设，维持 `zh-TW` 输出。已有 `本月` 翻译和日期边界测试。 |
| `pages/BillCenter/billExport.check.mjs` | `model.test.ts` 与 `download.test.ts` 验证合法日期、北京时间、任务覆盖边界和下载票据行为。 |
| `pages/BillCenter/billExport.js` | `features/bill-exports/{model,api,download}.ts` 承接日期、任务访问、记录覆盖确认和安全下载。票据与认证会话绑定，大文件直接写盘，部分浏览器的缓冲模式有 16 MiB 上限。 |
| `pages/BillCenter/index.jsx` | `BillExports` 提供任务创建、进度、重试、取消、重新生成、账单数据缺口提示及各文件下载。档案和分卷通过当前任务文件列表展示。 |
| `pages/Setting/Operation/SettingsSidebarModulesAdmin.jsx` | `sidebar-modules-section.tsx` 保持排行模块，补齐账单模块以及存储旧配置和默认值重置的表单处理。 |
| `pages/Setting/Personal/SettingsSidebarModulesUser.jsx` | `SidebarModulesCard` 补齐个人排行偏好与管理员账单偏好。管理员全局关闭的模块从个人可选项隐藏。 |

分类统计页面、公开排行榜、个人排行 PAT 属于不同入口。账单及分类统计旧链接进入各自的认证路由。侧栏开关管理侧栏显示，直接链接继续由路由和 API 权限处理。

使用日志导出沿用统一界面的日期确认弹窗，初始日期取查询窗口，用户可独立调整导出范围。管理端 IP 条件用于列表及导出，统计接口仍遵循现有统计契约。统计的旧错误码与 IP 下钻继续通过现有后端兼容接口及分析站验证。

本地使用 Bun 1.4.4 锁定安装，运行旧路由、全局与个人侧栏设置、日志类型、移动筛选、导出、历史兼容和账单模型与下载共 9 个 Vitest 文件，106 个用例全部通过。范围包含滚动窗口、分页固定、日历边界、流异常筛选、管理员 IP、旧配置和账单下载边界。

独立环境验收需覆盖管理员和普通用户对旧链接的访问差异、历史侧栏配置 `admin.bill=false`、移动端选择滚动预设后刷新及翻页、按流异常或 IP 查询与导出、不同浏览器的普通文件与大文件下载，以及只读角色权限边界。
