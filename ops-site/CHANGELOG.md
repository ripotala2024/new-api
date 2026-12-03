# ops-site CHANGELOG

本文件记录 ops-site 子站的行为变更。格式参考 Keep a Changelog，版本对应 benchmark 式重构阶段。

## [Unreleased] — tokenaggr 管理员调整令牌额度 / datasource 新增 kiro 号池与 tinsura 万数站点类型

### Added
- **报错监控新增「再次告警」阈值（通知设置）**：此前每个事件只推一次钉钉，事件未处置时后续报错持续合并进来却不再通知——例如 10 天前的未处理事件在 10 天后批量复发，钉钉群收不到任何消息。现在可在报错监控页筛选栏「通知设置」里配置「统计窗口 N 分钟 + 新增报错 M 条」：上次提醒后，最近 N 分钟内新合并进该事件的报错达到 M 条即再次推送，文案标题为「报错事件再次告警」并带第几次与新增条数。
  - 计数起点按 `error_log.id` 水位（`alert_state.last_log_id`）而非推送时间，上游落库延迟导致的晚到日志不漏算、已报告过的不重算；只统计窗口内发生的报错，长期零星报错不会被攒到触发。
  - 默认关闭（两项均为 0），保持原「只告警一次」行为；存量收敛记录迁移时补水位为当前最大日志 id，上线首轮不会把历史日志当成新报错。
  - 配置存 errmon 本地库 `errmon_config` 单行表，接口 `GET/PUT /f/errmon/api/config`，轮询每轮重读，保存后下一轮生效无需重启。
- 新增「扣费异常预警」：每分钟只采集数据源中非主站的异常消费记录，经共享钉钉组件通知；支持同步上游、手动录入最终美元金额和输入/缓存读取 token，以及查看处理历史。
- **tokenaggr 支持按当前站点和筛选条件导出全部令牌**：新增 UTF-8 BOM CSV 下载，自动遍历所有分页，导出包含 `TokenRow` 的非敏感字段；Key 仍仅使用主站返回的脱敏值，上游分页失败时不生成半截文件。
- **余额监控新增 `tinsura`（万数）站点类型，查账户级可用余额**（`balance_tinsura.go` 的 `QueryBalanceTinsura`）：Base URL 填 `https://console.tinsura.com`，SK 填 `sk-prov-` 前缀的 Management 管理密钥，鉴权走 `Authorization: Bearer` 头（非 `x-api-key`，与 kiro 不同）。
  - **取 `available_balance_usd` 而非 `balance_usd`**：前者已扣除 `reserved_usd` / `in_flight_usd` / `pending_settlement_usd`，是「还能发多少请求」的真实口径，与余额告警「够不够继续跑」的语义一致。后者是账面值，有大额在途结算时会显著高于可用额，拿它做阈值判断会漏报低余额。`available` 字段缺失时回退 `balance_usd`，避免上游改版后直接采集失败。
  - **余额是字符串而非数字**（实测形如 `"0.000000000"`），用 `float64` 直解会 unmarshal 失败，须 `ParseFloat`——与 teamo 同坑。用 `*string` 而非零值判断区分「字段缺失」与「显式 `"0"`」，后者是账户空仓，属合法业务态。
  - **消耗字段一律留 `nil`**：该站 `/api/v1/usage` 不存在（实测 404），可用的只有 `/api/v1/transactions`（单 Key 维度流水）与 `/api/v1/keys`，都不是账户级消耗口径。与 sub2api/teamo 同样的问题——填进去会让累计消耗断崖，故交由展示层按余额差值推算。
  - 负余额（欠费）照常入库，仅对称限幅拦异常数据（复用 `maxSub2APIBalance` 的 USD 口径）。
  - **此前万数走 RPA 抓取，换账号必须进 browser-rpa 的 noVNC 手动登录**（RPA 类型的 `sk` 存适配器名，真账号是浏览器 profile 里的登录态，改库无效）。改走 Management API 后，key 可在「上游站点登记」页在线编辑，编辑时 SK 留空即保留原密文。
  - 实测连通：`GET /api/v1/balance` 返回 200，「测试连接」与首轮采集均落点成功。

- **余额监控新增 `kiro` 站点类型，查自建 kiro 号池额度**（`balance_kiro.go` 的 `QueryBalanceKiro`）：Base URL 填号池**聚合面板**地址，SK 填面板的 `ADMIN_API_KEY`，鉴权走 `x-api-key` 头。
  - **数据源是聚合面板的 `GET /api/slots/balances`，不是单实例的 `/api/admin/credentials`**：号池是「haproxy + 10 个 kiro-rs 实例」的多实例架构，一个坑位就是一个独立实例。打单实例 admin 接口只会被 haproxy 转到其中某一个实例，拿到单坑视角而非全池——实测北美站走那条路径汇总出 0，而面板实际有 13206.40。聚合面板会并发问全部坑位，口径与面板卡片一致。
  - 响应形如 `{"balances":{"0":null,"2":{"remaining":3254.71,"usageLimit":10000},...}}`，key 为坑位号，value 为 `null` 表示该坑位无可用凭据（面板侧已按「未禁用且失败计数为 0」过滤）或实例不可达。累加非 `null` 坑位的 `remaining` 即全池可用额度。
  - **用 `*kiroSlotBalance` 而非零值判断区分「坑位无可用凭据」与「余额恰为 0」**：后者是额度耗尽，属合法业务态，必须计入累加。
  - **全部坑位皆 `null` 时报错而非返回 0**：号池真的全空与面板连不上后端实例在响应上同形。返回 0 会触发「低余额」告警把人引向充值，而真实问题是号池不可用，报错才能让告警指向正确方向。实测正价号池（6 个凭据全不可用）即此态。
  - **余额单位是额度数（credits）而非货币**，页面沿用 `$` 前缀展示，数值即额度原值，不做换算。消耗字段一律留 `nil`——面板只给额度余额，不给账户级消耗。
  - 四个站实测：自建东京 4933.95、亚太 6874.23、北美 13143.00（与面板卡片吻合）、正价号池按预期报「坑位均无可用凭据」。
- **tokenaggr 新增管理员调整令牌额度功能**：详情滑窗内新增「额度调整」区，管理员可按金额（人民币/美元等）增加/扣减单个令牌额度。
  - **交互单位是金额**：前端输入金额，后端二次换算成 quota（不信任前端算的 quota）。TOKENS 显示模式下金额语义不成立，此时直接按 quota 整数处理，单位标注从「元」改为「quota」。
  - **二次确认 + 权限门**：点击增加/扣减按钮走 `OpsUI.confirm({danger:true})`，文案明示令牌名、增减方向、金额、前后余额。read 级账号前端自动禁用调整按钮（`data-ops-write` + `OpsPerm.applyReadonly`），后端 authz 门自动拦截。
  - **校验规则**：delta ≤ 0 拒绝；无限额度令牌拒绝；扣减导致余额 < 0 拒绝并提示当前余额；金额绝对值上限跟随主站 `1000000000 * QuotaPerUnit`。
  - **细粒度审计**：`ops_audit` 表新增 `detail` 列（nullable TEXT），成功后写入 JSON 详情：`{"token_id":123,"token_name":"...","username":"...","delta_amount":10,"currency":"¥","delta_quota":714285,"before_quota":1000000,"after_quota":1714285,"station":"cn"}`。`/admin/` 审计页新增「详情」列展示金额变更。
  - **已知残余风险（不隐瞒）**：主站写通道复用现有 `PUT /api/token/all` 覆写端点（零主站改动），read-modify-write 路径存在竞态——调整期间令牌若有消费，消费扣减会被覆写抹掉。已采取收窄措施：读到写之间无额外网络往返；审计 detail 同时记录 `before_quota` / `after_quota` 供事后对账。该风险已写入代码注释。

### Changed
- **模型测试自动规范化 OpenAI 兼容地址**：用户填写站点根地址时自动补 `/v1`，已带 `/v1` 的地址不重复拼接，避免把 `/responses` 请求误发到前端页面；GPT 候选同步改为渠道实际可用的后缀型号。
- **渠道健康页移动端改为“排行榜 / 概览 / 告警”分区**：默认进入排行榜，KPI 改为窄屏两列，排行榜行改为上下两层，避免移动端横向挤压。
- **余额告警拆分为渠道余额与用户余额**：渠道余额沿用 datasource 监控目标，用户余额按当前站点读取 watches；两侧请求失败分别显示不可用状态，不伪造正常数量。
- **暂时下线渠道质量与日志降级功能的运行时挂载**：不再出现在导航、路由和后台 job，源码、migration 与历史数据保留以便回滚。
- **upstream 层补齐 6 个可写字段解析**（防覆写打零值）：`TokenRow` 新增 `Groups` / `SmartRouteEnabled` / `CrossGroupRetry` / `ChannelRouteEnabled` / `ChannelRouteID` / `DeptID`，`decodeTokenPage` 补解析。若不补，覆写时会把多分组令牌降级单分组、智能路由关闭、定向渠道路由丢失、令牌脱离部门。
- **upstream 接口新增两个方法**：`TokenGetByID(ctx, id int64) (TokenRow, error)` 按 ID 精确读取单令牌（内部走 `TokenSearch` 翻页定位）；`TokenUpdateQuota(ctx, row TokenRow, newQuota int64) error` 按完整字段构造 PUT body，仅 `remain_quota` 换成 `newQuota`。
- **shell.Deps 新增 `Audit` 审计入口**：`Audit func(featureID, detail string, r *http.Request)`，feature 侧可写带 detail JSON 的细粒度审计。`serve.go` 后置注入闭包（闭包内取当前登录用户 + 写 `authzStore.WriteAudit`）。nil 安全，feature 侧判空后调用。
- **authz 包扩表幂等**：`Migrations()` 尾部追加 `ALTER TABLE ops_audit ADD COLUMN detail TEXT`（`localstore.DB` 已容忍 duplicate column，天然幂等）。`AuditEntry` 加 `Detail string`，`ListAudit` 扫描时用 `sql.NullString` 归一化旧行（旧行 detail 为 NULL）。

### Fixed
- 修复关联站点的登录状态路由与通配 `HEAD` 代理路由冲突导致 ops-site 无法启动的问题。普通 `HEAD` 请求仍可经代理转发。
- **移动端功能页的弹窗和滚动**：同源页面随外层滚动时，表单和确认弹窗仍在当前屏幕内，打开时锁定背景滚动。嵌入页只在正文高度变化时调整尺寸，不再在空闲时逐帧重排。

### Technical Notes
- 碰横切外壳的理由：审计粒度需求要求 feature 能自写带 detail 的审计，故需扩 `shell.Deps`（符合铁律「改外壳要有充分理由」的例外）。
- 核心回归用例（防字段打零值）：`upstream/client_test.go` 的 `TokenUpdateQuota` 必须断言 PUT body 含全部 6 个字段原值 + 正确 `remain_quota`。

## [0.1.44] — 2026-09-09

### Changed
- **钉钉告警收敛从「三报」改为「只发一次」**：四处监控（`datasource` 余额/RPA、`userbalance` 用户与令牌额度、`errmon` 报错事件、`latmon` 延迟预警）此前统一按 `1 报立即 → +5min 第 2 报 → +30min 第 3 报 → 静默` 的节奏推送，同一个持续存在的问题会收到 3 条钉钉消息。现在每个告警只发一次。
  - 判定逻辑收敛：`NextSend` / `alertGate.Allow` 简化为「无收敛记录 → 放行首报；已有记录 → 一律静默」，删除 `alertSecondGapSec` / `alertThirdGapSec` / `alertMaxSends` 三个门槛常量与时间间隔分支。
  - **重置语义不变**：条件消失（`Resolve`）或事件处置时仍删收敛记录，再次触发即视为新一轮首报——所以「只发一次」是「每轮问题一次」，不是「永久只有一条」。恢复后再跌破照常告警。
  - **人工静默（Ack）仍保留**：虽然首报后本就不再重发，Ack 仍用于确保条件持续期内不会因记录被意外重置而重发。
  - 文案同步：`第 N/3 次提醒` → `仅提醒一次，恢复或人工确认前不再重发`；报错/延迟事件的三档尾注合并为 `仅提醒一次，处置或恢复前不再重发`。`seq<=0`（gate 读库失败降级）时仍不加尾注。
  - 前端 `userbalance` 列表页的 `N/3` 计数标签改为 `已提醒` 标记。
  - 数据库 schema 未改：`alert_state` 各表的 `sent_count` / `acked` 列保留，无需迁移。

## [0.1.43] — 2026-08-08

### Added
- **`sub2api` 站点类型改走官方接口查余额**（`balance_job.go` 的 `QueryBalanceSub2API`）：`GET {BaseURL}/v1/usage`，鉴权 `Authorization: Bearer {SK}`。此前 sub2api 站点只能当 `rpa` 类型用 CDP 抓页面，现在不再依赖浏览器。
  - **SK 用站点的网关 API Key（`sk-xxx`）而非面板 JWT**：sub2api 两套凭据不通用，面板 JWT 调 `/v1/usage` 返回 401 `INVALID_TOKEN`。
  - 余额取 `balance`，缺失时回退 `remaining`（订阅模式只有后者）。余额单位为美元原值，不换算。
  - **用 `*float64` 而非零值判断区分「字段缺失」与「余额为 0」**：余额恰为 0 是合法业务态（额度用完），不能当缺失回退到另一个字段。负余额（欠费）照常入库，只做对称限幅（10 亿美元）。
  - `isValid=false` 表示 Key 已失效，此时余额不可信，记失败历史。
  - **消耗字段（今日/近7天/本月/累计）一律留 `nil`，由余额差值推算**：响应里的 `usage.*` 是「本 API Key」维度（上游 `GatewayHandler.Usage` 按 `apiKey.ID` 过滤），只有 `balance` 是账户级。实测 onebool 账户级累计消耗 3466.99，而新建 key 的 `usage.total.actual_cost` 仅 0.06，直接填入会让累计消耗曲线断崖归零。
  - **`/v1/usage` 实测忽略查询参数**：上游 handler 源码支持 `days` / `start_date` / `end_date`，但 onebool 实例对 5 组不同参数返回字节级相同响应，`daily_usage` 恒为 `[]`。接新站点时勿依赖日粒度数据。

### Changed
- **OneBool 站点从 `rpa` 迁到 `sub2api`**：`site_type` 改 `sub2api`、`base_url` 由 `https://onebool.com/dashboard` 改为站点根 `https://onebool.com`（需拼 `/v1/usage`）、SK 由 RPA 适配器名 `onebool` 换成网关 API Key。已实测余额 `411.18284165 USD`，与迁移前最后一个 RPA 成功采集点 `411.182842` 连续。
  - 迁移动因：该站 RPA 链路近 7 天 883 个采集点仅成功 181 个（成功率 20.5%），且连续采集点数值逐位相同，疑似读到页面缓存而非实时值。
  - 代价：失去页面直抓的近 7 天 / 本月精确值（241.83），换取余额采集不再依赖浏览器与前端 `localStorage` token。历史消耗数据保留不变，迁移后新数据点转为推算值。
  - `rpa_adapter.go` 的 `onebool` 适配器保留未删，便于回退。

### Docs
- 新增 `docs/sub2api-balance-integration.md`：接入配置、SK 选择、接口契约、消耗口径差异与 RPA 迁移步骤。
- `docs/balance-monitoring.md` 校正站点类型清单（原写 `new-api / sub2api / custom`，实际为 `new-api / sub2api / rpa / kimi`），并按类型挂各自取数方式与货币口径索引。

## [0.1.42] — 2026-08-08

### Fixed
- **Neko 余额抓取修复**：站点 axios 拦截器强制 `X-Timestamp` / `X-Nonce` / `X-Sign` 签名头后，旧适配器只带 cookie 时接口仍 200 但 body 是 `{success:false,message:"未登录"}`，落到 `no-balance`。新抽取 JS 按前端协议补签：`SHA256(ts+nonce+"/usage/summary"+"nekoneko").hex[:16]`，`success:false` 映射 `auth-expired`。已连真实容器实测：`balance=3991.019563`、`month=853.76475`。

## [0.1.41] — 2026-08-08

### Added
- **新增 UniAIX RPA 适配器**（`rpa_adapter.go` 的 `uniaix`）：UniAIX 已从 `www.uniaix.com` 迁到 `www.uniaix.ai`，前端换成 Vue3 自研站，不再是 new-api，原有采集方式失效。新适配器走两个 console 接口，余额与今日/近 7 天/本月/累计四个窗口齐全。
  - 余额 `GET /api/console/wallet`，消耗 `GET /api/console/call-logs/statistics?start_time&end_time`（不传参即累计），鉴权 `Authorization: Bearer localStorage.token`。
  - **消耗优先取 `total_cost_original`**（放大 1e9 的整数原值），仅在其缺失时退到两位小数的 `total_cost`，避免精度丢失。
  - **双币种择一**：`wallet` 同时返回 `rmb_balance` 与 `usd_balance`，而 `rpa_currency` 是单值，故抽取 JS 自行选主用币种（余额非零优先，皆零则看累计消耗非零者，默认 usd），选中结果写入 `raw` 便于与配置比对。
  - **日界显式按 UTC+8 计算**：RPA 容器时区为 `Etc/UTC`，若用浏览器本地时区，「今日」会错开 8 小时。
  - 站点配置：`site_type=rpa`、`sk=uniaix`、`rpa_currency=USD`、`base_url=https://www.uniaix.ai/console/dashboard`。已连真实容器实测，四窗数值与页面一致。

## [0.1.40] — 2026-08-07

### Added
- **渠道余额监控行内单站刷新**：监控列表每行「配置」前增加「刷新」，复用 `test-connection` 实时查余额，成功后回写当前余额 / 状态 / 最近检查，无需扫全表。

## [Unreleased] — 修复报错监控页面整体失效

### Fixed
- **`errmon/ui/app.js` 语法错误导致页面所有脚本静默失效**：上一版移除手动回溯时删掉了函数体却漏删收尾的 `}`，留下孤立括号，整个文件解析失败。表现是站点筛选下拉只有「全部」、事件列表与统计区均不加载，但浏览器控制台外无任何提示。
  - **新增括号配平守卫测试** `TestUIScriptsHaveBalancedBraces`：遍历内嵌的 `app.js`/`detail.js`，剔除字符串、模板串与注释后校验大括号配平，报出具体行号。已反向验证——注入孤立 `}` 后测试确实失败并指向第 286 行（即本次真实故障行）。
  - 原有静态资源测试只断言文件内容含某些字符串、不解析 JS，故这类破损能在 Go 侧测试全绿的情况下溜过去。

## [Unreleased] — 用户额度监控：排除禁用令牌，默认聚焦待处置对象

### Changed
- **已禁用令牌（`status=2`）不再参与采集**（`collect.go` 的 `fetchAllTokens`）：令牌被禁用后调用已被拒绝，余额高低与临期都不再是需要处置的事，留在列表里只会淹没真正要看的对象。在采集层过滤，使列表、汇总计数与告警三处口径一致。
  - **仅令牌如此，用户不做同等处理**：被禁用的用户仍可能欠费需要跟进。
  - **已过期（3）/已耗尽（4）令牌仍保留**：前者要提醒运维延期，后者正是余额告警的对象。
  - 名单里的令牌被禁用后，`pollStation` 走「未参与采集」分支只记一条 warn，不告警、不 panic（原日志文案「名单对象在主站不存在」已不准确，改为「已删除或令牌已禁用」）。
- **列表页新增「状态」筛选，默认「启用」**：复用既有的服务端 `status` 过滤参数（`handler.go` 的 `filterItems`，本次未改动后端）。选「全部」时不发 `status=` 空参数，避免无意义的查询噪音。
- **「类型」筛选默认值由「用户 + 令牌」改为「仅用户」**：令牌数量远多于用户，混在一起看不清谁欠费；要看令牌显式切换。

## [Unreleased] — 报错监控与事件归集（errmon）

### Added
- **新增「报错监控」功能页**（`/f/errmon/`，导航「监控」组，本地库 `data/errmon.db`）：定时拉业务站报错日志本地化，按合并键归集为「报错事件」供客服处置。设计文档见 `docs/superpowers/specs/2026-08-04-errmon-event-aggregation-design.md`。
  - **只落业务站报错**（站点注册表中 `IsMain == false` 的站点）：业务站报错代表客户已感知失败，是需要处置的信号；主站/上游的中间态报错（渠道 A 失败降级 B 成功，客户无感）不入库，避免噪音工单。
  - **拉取任务 `errmon.poll`** 走 `Feature.Jobs()`，默认 60s 一轮（`OPS_ERRMON_POLL_SEC` 可调），只拉 `type=5`。单站失败只记 log 并继续其他站，不中断调度。窗口右边界回退 10s 留上游落库缓冲；左边界取该站已入库最大 `created_at` 作游标且**不加 1 秒偏移**（同秒重复由 `(station_id, src_log_id)` 唯一索引兜住，加偏移会漏同秒日志）；单轮回溯上限 1 小时，防停机后一轮拉爆上游。
  - **事件合并键分两档**：`status_code >= 500` 走公共故障档 `public|{station}|{channel_id}|{model}|{status}`（**故意剔除用户维度**，使一个渠道故障下所有受影响用户落进同一事件，「影响 N 个用户」才有非 1 的值）；其余走用户侧档 `user|{station}|{username}|{token_id}|{status}`（Token 失效/余额不足/风控天然只影响一人，聚合无价值）。`status_code` 缺失按用户档处理，不误并入公共故障。
  - **一期错误特征只用 `status_code`**：上游 `LogRow` 无 `error_code`/`error_type` 字段，`content` 原文完整存 `error_log.content` 供二期归一化。代价是同状态码下不同成因会合并，可接受（处置动作通常相同）。
  - **事件三态（未处理/已处理/不需要处理），只有未处理接收新日志**：靠部分唯一索引 `uq_event_open ON error_event(merge_key) WHERE status='unhandled'` 从数据层保证，不在应用层加锁。事件处置后自动脱离索引，同类问题再发生即新建独立事件，不带入历史处理结论。「改回未处理」遇同键已有未处理事件时返回 409 提示先处置那一个，避免两个并行未处理事件抢同一批日志；改回不迁回已进入其他事件的日志。
  - **去重统计实时聚合不落列**：影响用户/令牌/IP/调用数查询时 `COUNT(DISTINCT ...)`，因为去重计数无法简单增量维护（同一用户报错 10 次不能加 10）。空 `ip`/`token_id` 不计入，不把「无数据」算成受影响对象。`log_count` 可直接累加故落列。
  - **跨站链路复用日志归集能力**：不新建接口，前端拿日志的 `station_id` + `request_id` + `src_log_id` 调 `/f/logaggr/api/trace`，主站数据实时查、不落库；查不到显示占位提示而非报错。
  - **站点筛选只列业务站**（`GET /f/errmon/api/stations`）：不复用外壳的 `/api/stations`（返回全部站点且不含 `is_main`），因为报错只从业务站采集，把主站列进筛选器会得到永远为空的结果。
  - **不提供手动回溯**：开发期曾有 `POST /api/backfill?days=N`，上线前按需求方要求移除 —— 线上只需「从现在开始监控」，补历史会把早已过去、无人处置的报错灌成一堆未处理事件并触发钉钉告警。代价是停机超过 1 小时期间的报错永久丢失，有意接受（历史查询走日志归集）。
  - 拉取走 `up.LogList(Type=5)` 而非 `ErrorLogList` —— 后者只解析 8 个字段，丢掉了合并键与链路追溯必需的 `TokenID`/`TokenName`/`IP`/`RequestID`/`UpstreamRequestID`。
  - **监测到未处理事件时推钉钉告警**（本地表 `alert_state`）：每轮拉取结束后扫未处理事件，经收敛门控后推送。文案含数据站名、公共故障/用户侧档位、令牌、模型、渠道、报错内容（状态码 + 原文，超 120 字截断）与「快速处理」直达详情页的链接。
    - **收敛节奏与 `userbalance` 完全一致**（首报立即 → 第 2 报距上次 ≥5min → 第 3 报 ≥30min → 静默），门槛常量同值：两处推同一个钉钉群，节奏不统一会让接收方无法形成稳定预期。
    - **处置后不再发**：扫描范围限定 `status='unhandled'`，由过滤条件本身保证；同时「处置」与「改回未处理」都在同事务内删掉该事件的 `alert_state`，避免残留的已发满 3 报静默态让事件改回后不再告警。
    - **告警链接需配 `OPS_SITE_BASE_URL`**（ops-site 自身的站外访问基址）。未配置时告警照发，链接退化为相对路径（钉钉里不可点，仅作页面提示）。
    - **推送失败不影响采集**：只记 warn 日志，不回滚本轮入库与归集（对齐 `userbalance`：网络抖动不该挂掉采集）。未配 `OPS_DINGTALK_WEBHOOK` 时 sender 为 `notify.Noop`，门控照走但不实际发送。
    - 单轮扫描上限 200 个未处理事件，防事件长期积压时一轮做上千次查询与推送。

### Changed
- **`station.Registry` 新增 `BusinessStations()`**：返回未标记为主站的站点子集（`MainStations()` 的补集），保持注册序。纯读方法，不改变任何既有行为；报错监控据此确定拉取范围。
- **`alert` 包新增 `ErrorEventMarkdown`**：报错事件告警模板，与既有余额/临期/降级模板同风格（末尾渲染收敛次序）。既有模板与文案未改动。

## [Unreleased] — RPA 余额采集失败重试

### Changed
- **RPA 类型渠道余额采集失败时自动重试最多 3 次**（`pollTarget` → 新增 `queryBalanceWithRetry`）：网络抖动导致的瞬时失败先重试（首次 + 最多 2 次，间隔 500ms），三次仍失败才写 `ok=false` history 并走既有钉钉告警 + 收敛逻辑。解决 RPA 站点余额刷新"报错频繁但易自愈"的体验问题，减少无谓告警。
  - **仅作用于 RPA 类型**（`SiteType == "rpa"`）：HTTP API 类型站点保持首次失败即返回的原逻辑，不重试。
  - **重试对上层完全透明**：`pollTarget` 的成功/失败语义、history 写入、告警分流（验证码 / 鉴权失效 / 通用失败）均不变；auth-expired、验证码等错误在重试耗尽后仍按原类型触发对应保护告警。
  - **ctx 取消即中止**：重试等待期间响应 `ctx.Done()`，不阻塞外壳 job 调度。
  - 每次重试记 warn 日志（含 attempt/max/err），重试后成功记 info 日志，便于排障区分"一次成功"与"重试后自愈"。

## [Unreleased] — 渠道别名与余额监控页脱敏

### Added
- **上游站点新增「渠道别名」参数**（`ds_upstream_targets.alias`，增量 ADD COLUMN，默认空串）：设了别名后，「余额监控」页（`/f/datasource/monitor`）的列表、展开面板、监控配置弹窗标题、趋势接口一律只显示别名，钉钉告警文案（余额跌破/采集失败/验证码/鉴权失效）同样用别名，避免把真实供应商身份暴露给非登记场景。未设别名时全部回退真实站点名，存量库升级后行为不变。
  - **别名的写语义用指针区分三态**（`*string`）：请求体缺省该字段 → 保留原别名（列表页只切启用开关等局部更新走此路径，不会误清）；显式空串 → 清除别名；非空 → 覆盖。store 层用 `alias=COALESCE(?, alias)` 表达，nil 绑定 SQL NULL 即保留。
  - **「上游站点」登记页仍显示真实站点名**，名称下方加蓝色「别名：xxx」副标，编辑弹窗新增别名输入框（留空即清除）。登记与展示两套口径分离：运维在登记页核对真身，监控页只看代号。
  - **导出 xlsx 新增独立「渠道别名」列**（在「站点名称」之后），真实站点名仍在首列，可直接回导。
  - **导入按「表头是否有该列」决定别名是否参与更新**：老模板（无此列）回导时保留已设别名不动；带该列时按单元格值覆盖，留空即清除。导入预览表格新增「别名」列，明示「不变 / 清除 / 新值」三种结果，避免误清。

### Changed
- **RPA 类渠道的余额页全路径在「余额监控」页改为打码显示**：`List` 接口新增 `view=monitor` 视图，该视图下 RPA 站点的 `base_url` 与其他类型一样走 `maskBaseURL`（只留 scheme + `***.tld`），页面任何位置都不再出现真实主机名与路径。登记页视图保持明文以便编辑核对；适配器名（存于 SK 字段，不敏感）两处均明文。采集与鉴权逻辑完全不变，纯展示层脱敏。
- 本地日志仍记录真实站点名（`"target", t.Name`），便于排障；脱敏只作用于页面与外发的钉钉文案。

### Fixed
- **表单模态高度封顶 + body 独立滚动**（`.ops-modal`，全站公共样式）：此前 `max-height` 仅在移动端断点设置，桌面小视口下字段较多的弹窗（如加了别名字段后的上游站点编辑框，高 902px）会把 footer 的「取消/保存」顶出视口导致点不到。现全断点默认 `max-height: calc(100vh - 48px)` 且 body 可滚动；内容不超高时形态与之前完全一致。`OpsUI.confirm` 用的 `.ops-confirm` 是独立类名，不受影响。

## [Unreleased] — 用户余额监控（跨站用户/令牌额度与过期）

### Added
- **新增「用户余额监控」功能页**（`/f/userbalance/`，侧栏「监控」组）：跨**全部运营站点**采集主站用户额度与令牌额度/过期时间。与既有「余额监控」(`/f/datasource/monitor`，监控 ops 在**上游供应商**的账户余额) 数据源、告警对象、配置表完全不相交，故独立成 feature 而非扩展 datasource。
  - **全量看板 + 名单告警**：列表展示全部站点所有用户/令牌（可排序筛选），但只对显式「加入监控」的对象推钉钉，避免主站上千用户造成告警风暴，同时保留全局可见性。
  - **阈值两级**：站点级默认（用户档 / 令牌档 / 令牌临期天数）+ 单对象覆盖；对象覆盖优先，均未配则该项不告警。
  - **额度显示口径对齐业务站**：页面与告警里的金额，按各站 `GET /api/status` 的 `quota_display_type`/`usd_exchange_rate`/`custom_currency_*` 换算，规则完全照搬主站前端 `currency.ts`（USD→$、CNY→¥×汇率、CUSTOM→自定义符号×汇率、TOKENS→原始 quota），与用户在业务站看到的金额一致。换算集中在 `upstream.CurrencyConfig.DisplayScale/QuotaToDisplay/DisplayToQuota` 单一入口。
  - **阈值按显示货币填、按 quota 判定**：用户在页面按显示货币填阈值（如 ¥70），后端 `DisplayToQuota` 转成 quota 整数存储与比较——判定用整数精确且不受汇率漂移影响，回显再 `QuotaToDisplay` 反算。`unlimited_quota=true` 的令牌不参与余额告警，但仍参与临期告警。
  - **令牌临期/已过期告警**：剩余天数进入窗口发「即将过期」，已过期发「已过期」，`soon → expired` 视为新事件再发一次。用户侧无过期概念（主站 `User` 模型只有 `status`/`created_at`/`last_login_at`，无过期字段），故用户行「过期时间」列显示 `—`，只展示状态与最后登录时间。
  - **告警收敛对齐 datasource**：复用同一套节奏（第 1 报立即 → 第 2 报 ≥5min → 第 3 报 ≥30min → 静默），由本包 `alertGate` 实现，规则与门槛常量同 datasource，仅键不同（那边是单个 `target_id`，这里是 `(station_id, kind, object_id)`）。两处推同一个钉钉群，节奏不统一会让接收方无法判断告警之后还会不会再来。文案尾部统一渲染「第 N/3 次提醒」。
  - 「无记录 = 首报」同时承担原边沿检测职责：条件消失时 `Resolve` 删记录，再次触发即新一轮首报；这也让「刚加入名单且已欠费」的对象立刻拿到第一条告警。余额与过期是两类独立告警（`alert_type`），各走各的三报，互不覆盖。
  - **人工静默**：页面行内「🔕」按钮（`POST /api/ack/{id}`）提前停止后续提醒，条件恢复后自动重置；与 datasource 监控页语义一致。行内另显示「N/3」收敛进度徽标。
- **新增本地库命名空间** `data/userbalance.db`（铁律 4，不与他人共库）：`ub_station_config` / `ub_watch` / `ub_alert_state` / `ub_check` 四表。`UNIQUE(station_id, kind, object_id)` 让同一 object_id 在不同站点互不冲突。`ub_check` 与收敛状态解耦——收敛记录会在条件消失时被删，但页面仍需展示最近检查时间。**移出名单时在同一事务连带清除收敛状态与采集记录**——只删名单会让重新加入时读到残留 `sent_count=3`，被判为已发满三报而永久静默，且无任何报错。
- **新增周期任务** `userbalance.poll`（interval-only，铁律 3；默认 5 分钟，`OPS_USERBALANCE_POLL_SEC` 可调，非法/0/负值回落默认避免 ticker panic）：跳过无名单站点以免无谓全量拉取；单站采集失败只记 warn 不中断整轮；钉钉发送失败仍写回状态，避免下轮重复告警。
- `internal/shell/upstream`：新增 `UserList` / `UserSearch`（官方 REST `GET /api/user/`、`GET /api/user/search`）与 `UserRow` / `UserFilter`，遵守 API 优先原则不走 `SQLExec`；抽出 `normalizePage` 统一 `TokenList`/`TokenSearch`/`UserList`/`UserSearch` 的分页收敛。**`UserSearch` 在 role/status 为 0 时省略参数**——主站用 `c.Query("role") != ""` 判断是否过滤，传 `role=0` 会被当成「角色 0」而查空。
- `internal/feature/alert`：新增 `UserBalanceMarkdown` / `TokenBalanceMarkdown` / `TokenExpiryMarkdown` 三个模板，复用既有钉钉 webhook 通道，告警均带站点名（多站部署下缺站点名无法定位）。
- 设计文档 `docs/superpowers/specs/2026-07-29-user-balance-monitor-design.md`。

### Fixed
- `userbalance.Feature.Mount` 在 `deps.LocalDB` 为 nil 时裸调导致 panic（注释写着「不 panic」但代码先崩）。已加判空；生产 `serve.go` 总会注入 `LocalDB` 故线上不触发，但任何不带完整 deps 挂载的路径都会崩。新增 `mount_test.go` 用真 `ServeMux` 覆盖该降级路径。

### Notes
- **`/api/overview` 局部降级**：某站采集失败时其余站数据照常返回，失败信息进 `errors` 字段、HTTP 仍 200，一个坏站不会让整个看板不可用。
- **前端验证**：`qa/userbalance-ui/smoke.mjs` 用 jsdom 真实渲染页面 + 桩后端驱动交互，断言渲染结果与请求体、检查无 `undefined`/`NaN` 泄漏。属可选手工执行，不进 CI（ops-site 零前端构建链约定，不引入 node_modules 依赖），运行方式见同目录 README。
- **上线需手动补权限**：`authz.NewStore` 只在首次建库（`ops_role` 为空）时播种 feature 权限，存量部署不会自动补 `userbalance`。需在「系统管理 → 用户与角色」为相关角色显式添加该权限，否则侧栏不可见。此为既有机制，本次未改动。
- **主站压力**：每轮 job = 站点数 × 2 类型 × 页数次 REST 调用；单站单类型分页上限 50 页（5000 对象），触上限时页面卡片显示「数据可能不完整」而非静默截断。若某站用户上万，建议把 `OPS_USERBALANCE_POLL_SEC` 调到 900。
## [Unreleased] — RPA 余额采集：kimi 改版适配 + SPA 占位 0 重试

### Fixed
- **kimi 余额采集失效（`no-balance`）**：kimi 开放平台账户页改版，DOM 结构变更导致旧抽取脚本双重落空——① 标签文字由 `余额（￥）`/`总消费（￥）` 改为 `可用余额`/`今日消费`/`总消费`（去掉 `（￥）` 后缀），精确匹配落空；② 金额与货币符号合并进同一叶子节点（形如 `￥ 28613`），旧脚本按「纯数字叶子」匹配也失败。重写为按新标签向上找容器内首个 `￥数字` 叶子取值，容忍货币符号/空格/千分位。真机验证 `value=28613, today=138, total=1401`，并新增拿到 `today`（今日消费）；旧版依赖的「本月已用」标签已被 kimi 移除，month 维度不再提供。
- **DOM 型 SPA 骨架期占位 0 被当真余额**：`reloadAndWait` 仅保证 `readyState=complete`，但 SPA 余额是异步拉接口后再渲染，骨架期会短暂显示 `￥ 0`。旧重试逻辑抽到 `ok:true` 即返回，可能把占位 0 当真实余额入库。现对 DOM 型 `ok:true && value==0` 视为未确定继续重试等真实值渲染（重试用尽仍为 0 才接受，真实 0 余额值得后续告警）；API 型真实 0 余额仍立即接受。判定抽为纯函数 `isDefinitiveExtract` 并加 8 例表驱动回归测试。

## [Unreleased] — 余额监控：负余额显示 + 报警收敛

### Fixed
- **欠费站点负余额不再报错**：`QueryBalance` 此前把负 quota 当异常拒绝（`invalid response: negative quota`），欠费站点每轮采集都失败，余额监控页只能看到「采集失败」看不到欠了多少。现负 quota 照常换算入库（-5000000 → -$10.00），仅保留对称限幅拦异常数据（|quota| > 1e9 USD 等价值）。监控页/上游站点页的余额、趋势曲线、日聚合全链路支持负值。
- **监控页 $0.00 显示为 '—' 的瑕疵**：`money`/`m` 两个格式化函数的 falsy 判断把 0 和负数都渲染成 '—'，改为仅 null 显示 '—'。

### Added
- **四类告警统一收敛（1 → +5m → +30m → 静默）**：余额跌破阈值 / 采集失败 / RPA 验证码 / RPA 登录失效，按 (站点, 告警类型) 维度收敛：第 1 条立即发，第 2 条距上次 ≥5 分钟，第 3 条距上次 ≥30 分钟，之后静默。此前失败类告警每 5 分钟无限发（欠费站点即钉钉轰炸源头）。收敛状态持久化在 datasource 命名空间 SQLite `alert_state` 表，重启不丢。告警文案尾部标注「第 N/3 次提醒」。
- **条件消失自动重置**：采集恢复成功 → 三类失败告警计数清零；余额回到阈值上方 → 余额告警计数清零。下次再触发重新走三报。
- **监控页「🔕 静默」按钮**：行上有未确认活跃告警时可人工确认静默（`POST /api/monitor/ack/{id}`，OpsUI 二次确认），提前停止后续提醒；已确认显示灰标。ack 状态持久化，条件恢复后自动重置。
- **欠费跑道**：展开面板余额 ≤ 0 时显示「已欠费 · 请尽快充值」红色状态，不再计算剩余天数。

### Changed
- **余额告警语义**：从「ok→below 边沿只报 1 次」改为「below 持续期最多报 3 次」；新站点首采即低于阈值也会立即告警（此前因无历史记录不报）。`ShouldAlert` 函数删除，边沿检测由收敛门控的「无记录=首报」承担。

## [Unreleased] — 关联系统：全局顶栏入口 + 承载页全量保活

### Added
- **顶栏常驻关联系统入口**：有 `datasource` 权限的账号在任意 feature 页顶栏都能看到各关联站点按钮并直接点进，不必先进关联系统承载页。顶栏左侧改三态——关联承载页仅 TAB（该页 title 本就是站点名）；其它 feature 页 title + 分隔线 + TAB（不高亮任何站点，点击整页跳 `/f/datasource/view?id=<id>`）；无权限或运维系统承载页仅 title。权限判据复用 `OpsPerm.level("datasource")`，零后端改动、不新建权限实体。只渲染 `category=linked`（`ops` 类承载页是卡片网格语义，混排会糊掉分类）。
- **站点列表本地长效缓存**：`shell-nav.js` 新增 `OpsPortalSites`（`readCache`/`writeCache`/`clearCache`/`fetch`/`visible`），无 TTL，仅由顶栏刷新按钮显式清除。缓存损坏、结构不符、`localStorage` 不可用一律静默降级为 `fetch` 兜底。

### Fixed
- **站点数超 5 时切站重复加载**：`view.html` 的 `MAX_KEEPALIVE` 固定为 5，小于 `linked` 站点数 9，切到第 6 个即 LRU 淘汰最旧者、转回去必重载（表现为「不是每个系统都生效」）。改为拿到列表后按可见站点数抬高上限。这不是预加载——`createFrame` 仍只在首次点击该站点时调用，未点过的站点不占内存。实测 9 站点全点开后 9 个 iframe 并存（改前 5 个），回切前 3 个站点 `load` 事件计数全为 0。

### Changed
- **承载页首帧不再等 API**：原流程 `fetch → 拿列表 → createFrame` 串行，iframe 的 `src` 必须等一个 await；改为命中长效缓存则同步建 frame，后台再 `fetch` 校准。校准只更新列表与池上限，不重建 frame——正在浏览的站点不因后台校准而重载。上游站点 TTFB 实测 1.6~2.4s，提早发起即净收益。
- **顶栏刷新按钮补清站点列表缓存**：刷新意图包含「站点配置可能变了」，故清列表缓存并重拉。仍只刷当前站点、不清整池——清整池会把其它站点的登录态与滚动位置一并冲掉。
- **关联站点反代按请求类型协商压缩**：`linked_proxy.go` 原先无条件删除出站 `Accept-Encoding`（使 `http.Transport` 接管压缩并透明解压，让 `rewriteHTML` 拿到明文）。现仅对 `Accept` 含 `text/html` 的请求这样做，静态资源透传客户端原始 `Accept-Encoding`，压缩体原样回程由浏览器解压，省掉 ops-site 解压后再以明文回传的带宽。实测一个 12000 字节的 JS 由明文回传变为 97 字节 gzip 透传。
- **`rewriteHTML` 增加压缩响应防线**：`Content-Encoding` 非空即原样放行。压缩透传后，`Accept` 不含 `text/html` 却拿到 HTML 的请求会带回压缩体，对其做正则改写会产出既非合法压缩流也非合法 HTML 的垃圾（浏览器白屏）。

### 已知限制
- 离开关联系统承载页前往其它 feature 页、再返回，iframe 仍会重新加载。ops-site 是多页应用，iframe 保活池是承载页文档内的 JS 对象，整页跳转即文档销毁、池全灭；这是架构的物理约束，HTTP 缓存层无法绕过。根治需外壳 SPA 化（常驻 shell + 内容区 iframe），见 `docs/superpowers/specs/2026-07-27-linked-sites-global-tabs-and-keepalive-design.md` 第 3 部分，待本次改动实际使用后另行评估立项。

## [Unreleased] — 关联站点：刷新按钮改为清缓存强刷

### Fixed
- **顶栏「刷新」不清缓存、目标站点更新后仍显旧内容**：旧实现刷新只做 `iframe.src = iframe.src`（等价普通导航），会命中浏览器 HTTP 强缓存，站点发版后内嵌页仍是旧版；平时 TAB 切换又走保活池纯显隐不重载，导致除刷新外无任何重新拉取时机。
  - `view.html`：新增 `bustCacheURL()`，刷新时给 iframe URL 挂一次性 `?_r=<时间戳>`，浏览器视为新 URL 必然回源、绕过强缓存；`OPS_REFRESH_ACTIVE` 从 `src=src` 改为基于干净 `baseSrc` 重挂时间戳，`createFrame` 存 `baseSrc` 避免 `_r` 逐次累积（首次加载仍用干净地址）。
  - `shell-nav.js`：单 iframe 承载页的回退刷新分支同步改为 cache-bust，保持一致。
  - 附带修复 hash 路由站点（如 `https://x/#/console`）旧实现 `src=src` 连导航都不触发、刷新彻底无效的问题；`_r` 作为未知 query 透传上游被忽略，不影响反代路由匹配。

## [Unreleased] — 关联站点：图标自动生成 + 上下线开关

### Added
- **关联站点图标为空时自动生成**：保存关联站点若未填图标，后端按名称/URL 关键词启发映射一个 emoji（地域优先于业务类型，如「新加坡号池」→ 🇸🇬；全不命中取名称首字符大写，空名兜底 `•`），已填图标不覆盖。
  - 后端 `datasource` 新增 `guessIcon(name, url)`（`linked_icon.go`），`linkedHandler` 的 Create/Update 在图标为空时调用；前端 `shell-nav.js` 同步 `LINKED_ICON_RULES` + `guessIconJS`，与后端规则保持一致，保证顶栏 TAB 永不缺图标。
- **关联站点上下线开关**：`ds_linked_sites` 增量加 `enabled` 列（默认 1=上线，旧数据迁移后统一视为上线）；编辑表单加「状态」开关，列表新增「状态」列可一键切换。
  - 顶栏 TAB（`shell-nav.js`）与承载页默认选站（`view.html`）只展示上线站点；下线站点不出现在导航，但带 id 的旧链接仍可精确访问（含下线站点），兼容历史书签。
  - `LinkedSite` 结构、Store 读写 SQL、迁移逻辑（`migrate_linked.go`）均补齐 `enabled` 字段。

## [Unreleased] — 外壳骨架占位（消除切页闪屏）

### Fixed
- **点击菜单/按钮切页闪屏**：ops-site 为 MPA，每次跳转整页重载；服务端 HTML 的 body 仅含 `<main>`，侧栏/顶栏由 `shell-nav.js` 拉完 `/api/nav` 才注入，注入前 `.ops-main` 已按 `margin-left/top` 定位绘制，左侧/顶部留白瞬间闪现（实测 FCP 216ms 时裸内容已绘制、壳 227ms 后才注入，真实网络下更明显）。
  - `shell.css`：给 `body.ops-shell:not(.ops-embed):not(.ops-shell-ready)` 加 `::before`（侧栏占位）+ `::after`（顶栏占位），用真壳同款白底+边框提前铺出轮廓；窄屏（≤768px）隐藏侧栏骨架、顶栏骨架贴左。
  - `shell-nav.js`：真壳 `prepend` 后给 body 加 `ops-shell-ready`，骨架自动隐藏、真壳无缝盖上。embed 子页（`ops-embed`）不渲染壳，已排除在外。

## [Unreleased] — 日志降级实时失败率规则

### Added
- **实时失败率降级**：按站点 + 渠道白名单评估短窗口失败率与错误码突发，支持全局可配扫描间隔、每规则自动恢复及降级/恢复事件审计；旧规则保持兼容。

## [Unreleased] — 数据源站点：主站 SQL 执行开关

### Added
- **数据源站点页 SQL 执行能力检测 + 开关**：站点列表新增「SQL 执行」列，管理员可按需检测每个上游主站的 SQL 执行能力当前状态（已开启 / 已关闭 / 已开但 IP 白名单为空 / 权限不可用），并手动切换主站 `SqlExecEnabled` 总开关。
  - 后端 `Upstream` 接口新增 `GetSqlExecStatus`（读 `SqlExecEnabled` + `SqlExecGlobalAllowedIPs`，走官方 `GET /api/option/`）与 `SetSqlExecEnabled`（改总开关，走 `PUT /api/option/`）；两者均需上游 root 权限令牌。
  - station 新增 `GET /api/sql-exec?id=`（读状态）与 `POST /api/sql-exec`（切换）两个 endpoint。
  - 仅切换总开关，不触碰 IP 白名单；白名单为空时 UI 明确提示「实际仍不可用，需在主站配置 SqlExecGlobalAllowedIPs」。开关切换走 `OpsUI.confirm`，关闭走 danger 确认。
- **SQL 执行 IP 白名单编辑**：「SQL 执行」列新增「白名单」按钮，管理员可直接在页面编辑主站全局 IP 白名单 `SqlExecGlobalAllowedIPs`，免去手改数据库。
  - 后端 `Upstream` 接口新增 `SetSqlExecWhitelist`（走 `PUT /api/option/`）；`GetSqlExecStatus` 额外回带白名单原始值供编辑回显；`SqlExecStatus` 结构加 `Whitelist` 字段。
  - station 新增 `POST /api/sql-exec/whitelist` endpoint；后端 `normalizeCSVList` 对输入按逗号切分、逐项 trim、丢弃空项后落库。
  - 模态编辑框预填当前值，支持逗号分隔 CIDR/裸 IP；提供「填入本机回环 127.0.0.1,::1」快捷按钮（去重合并，不覆盖已填内容）；保存后按最新状态提示是否仍不可用（白名单空 / 总开关未开）。

## [Unreleased] — API 优先改造（主站读操作优先走官方 REST）

### Changed
- 确立「API 优先原则」：主站访问优先走官方 REST API，`SQLExec`/`SQLQuery` 仅用于官方 REST 无对应端点的场景（聚合统计、多维排行、趋势序列、部门消费、quota 清理等）。铁律 10 同步更新。
- **渠道列表**：`channels_list_all` 模板 → 官方 `GET /api/channel/`（`channel` 列表、`dashboard` 补名、`dashboard` 健康快照三处）。官方 `page_size` 硬性上限 100，`Upstream.ChannelList` 内部循环翻页抹平，渠道数 >100 也不再丢失（原 `page_size=2000` 会被静默截断——已修复的真 bug）。
- **错误日志**：`report.error_logs_recent` 模板 → 官方 `GET /api/log/?type=5`（`chquality` 渠道日志、`report` 报错大屏、`logdegrade` 降级 job 三处）。`Upstream.ErrorLogList` 按 `created_at DESC` 返回并分页抹平到 limit。
- **渠道页错误数**：`report.error_count_by_channel` 模板 → 官方 `GET /api/log/?type=5`（`ErrorLogList`），后端拉时间窗内全站错误日志按 `channel_id` 计数。sql-exec 禁用时错误数照常可用，不再降级为 0。
- **日志清理**：`maintenance.purge_old_logs` 模板 → 官方 `DELETE /api/log/?target_timestamp=`。`purge_old_quota_data`（官方无对应端点）保留 SQLExec。
- **渠道页 UI**：进页默认过滤「启用中」（原「全部」）；筛选栏拆两行（状态 tab 一行，类型 tab + 错误窗口一行）；新增按渠道类型（Anthropic/Gemini/OpenAI…）筛选的 tab，选项由当前站点渠道 `type_name` 动态生成、随站点切换重建。
- **全局**：各页主区域移除与顶栏重复的 `ops-page-title`（页标题已由外壳顶栏渲染），保留副标题 `ops-page-sub`。涉及 12 个 feature 页。

### Fixed
- 远程站点即使 sql-exec 全禁，渠道页 / 渠道名 / 健康快照 / 错误日志 / 日志清理仍可用，只要 admin 令牌有效。此前 sql-exec 被禁会导致渠道页整页 502 打不开。

### Contract
- `Upstream` 接口新增 REST 具名方法 `DeleteLogs`、`ErrorLogList`，`ChannelList` 改走官方 REST；新增 `LogRow`，`ChannelRow` 扩展 `Type/BaseURL/Models/Priority`。详见 `docs/superpowers/plans/_shared-contract.md` §3、§6。

## [Unreleased] — 9 项体验迭代（Plan A/B/C，2026-06-16）

### Added
- 菜单分组（Plan A）：左侧导航按「监控 / 运维 / 工具」分组，外壳统一注入。
- 退出按钮：外壳顶部新增退出登录入口，清 HMAC cookie。
- modeltest 模板可编辑：测试模板体（name/category/prompt/params/expect，不含凭证）入 modeltest 本地库，支持增改删。
- modeltest 模板导入：批量导入测试模板。
- alert webhook 调试：告警页新增 webhook 输入框 + 调试发送。
- benchmark 集成：旧独立 benchmark 工具移植为 ops-site feature（`/f/benchmark/`），依赖独立 `OPS_BENCH_SK`（铁律7 例外）。
- 共享表格组件 `shell-table.js`：以 channel 页为基线统一各页表格风格。
- 主站只读 SQL 直发：sqltpl 页新增只读查询控制台，经 `Deps.Upstream(station).SQLQuery` 直发主站 `POST /api/sql/query`（受 `SqlQueryPassthroughEnabled` 开关 + SELECT 护栏 + 行数上限 + `sql_exec_logs` 审计四重约束，prod 默认关）；exec 类仍走 `sql_template` 登记。

### Changed
- 全量页面视觉纠偏：有 mockup 的页（balance/channel/dashboard/logdegrade/modeltest）对齐 `docs/superpowers/specs/mockups/`，无 mockup 的页统一向 channel + `shell-table.js` 基线看齐。

### Removed
- 删除仓库根旧 `benchmark/` 独立工具目录（57 文件），功能已集成为 ops-site feature。

### Security
- 主站新增受护栏约束的只读端点 `/api/sql/query`：强制单语句 SELECT、拒写关键字/多语句、行数上限、全量审计入 `sql_exec_logs`；独立开关 `SqlQueryPassthroughEnabled` prod 默认关。

## [Unreleased] — benchmark 式主站工具集重构（P0-P4，2026-06-16）

### Changed
- 架构由「单主站 React SPA + 12 表大库 + 重基建」重构为「轻量 Go 外壳 + 自包含功能页」：独立 module、`net/http.ServeMux`、vanilla 内嵌 UI、零前端构建链。
- 鉴权由「委托主站登录」改为外壳统一 `.env`（admin/password → HMAC 签名 cookie），与主站 session 解耦。
- 主站寻址由单一 URL 改为 `stations.yaml` 多 station 注册表，按 `?station=` 切目标主站（不跨站合并）。
- 主站调用统一经 `Deps.Upstream(stationID)`（模板化 SQL + adminREST）；周期任务改 `Feature.Jobs()` interval-only 调度。
- 渠道降级由「主动探活」改为「读主站错误日志驱动」+ 自动禁用 + 钉钉通知 + 人工恢复。
- 告警由 SMTP 改为钉钉 webhook 共享组件。
- 本地存储按功能命名空间分库（`balance` / `logdegrade` / `dashboard`），不再用 12 表单库；各库 DDL 由对应 `Feature.Migrations()` 内联返回、首次开库幂等执行。

### Removed
- 删除 `internal/_legacy/`（P0 迁移对照用的旧单体源码）。
- 删除废弃前端 `web/`（React 19 + Rsbuild SPA）。
- 删除 token 令牌管理、主动探活 probe、审计页、cron 任务状态页等功能。
- 删除 `internal/secret`（secret store / AES）、`internal/audit`（auditor）、`internal/schemaassert`（大库已废，断言失对象）等横切包。
- 删除顶层 `migrations/`（指向已不存在的 `internal/repo/opsdb/migrations/` 的悬空索引；迁移机制已改为 `Feature.Migrations()` 内联 DDL）。
- 删除 `prototypes/`（旧视觉原型，含 gen1.py 深色早期迭代）；新架构视觉真值统一为 `docs/superpowers/specs/mockups/`。

### Fixed
- 告警测试页 webhook 无法在线配置 + 加签 BOT 测不通：①UI 原本无 webhook 输入框，只能靠 `.env` 静态配置；现支持 webhook + 加签 Secret 在线临时 override（不持久化），并新增 `/api/webhook-hint` 带出 env 默认（打码）。②`notify.Webhook` 不支持加签，启用「加签」安全设置的 BOT 调用返回 `310000 签名不匹配`；新增 `NewWebhookWithSecret`（HMAC-SHA256 拼 `timestamp`+`sign`）+ env `OPS_DINGTALK_SECRET`。override URL 限定 `https://oapi.dingtalk.com` 域防 SSRF。
- sqltpl 模板管理 client 补 `New-Api-User` header：自建 `templateAdminClient` 漏设该头导致主站 `/api/sql/templates` 返回 401、SQL 模板管理页整页不可用。
- 渠道页错误数模板缺失时降级而非整页 502：`channels_list_all`（核心列表）与 `report.error_count_by_channel`（辅助错误数）合并查询时，辅助查询失败不再阻断列表返回；改为错误数归零 + 响应头 `X-Ops-Degraded=error_count` 供前端提示。

### Security
- SK 权限收敛：常规 station SK 仅需「读日志 + 管渠道」，移除 relay/真实调用权限，压缩令牌爆炸半径。
- modeltest 零持久化：临时 url+sk 测完即丢，不入库任何凭据。

### Preserved
- `new-api` / `QuantumNous` 品牌标识、go module 路径 `github.com/QuantumNous/new-api/ops-site` 按根 CLAUDE.md Rule 5 原样保留。
