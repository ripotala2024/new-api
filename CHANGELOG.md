# Changelog

## [Unreleased]

### Added
- 用量回查现在会带回上游日志的流结束状态。自动回查拿到可用用量但上游明确记录流异常时，消费日志记为 `warning`，并在 `other.admin_info.usage_backfill` 中保存上游流状态和结束原因；最近一分钟异常查询同时返回 `failed`、`skipped`、`warning`。旧上游不返回流状态时仍按未知处理，不把它当成正常。
- 新增管理员接口 `POST /api/log/usage_adjustment`：按请求 ID、最终美元金额、输入 token 和缓存读取 token 调整历史消费。它按差额更新用户、令牌、部门和渠道账，并覆盖对应日志字段；同一请求只允许一次财务修正。
- cctest-probe 人工智力测试截图：管理员可给任一「档位 × 模型」挂一张人工实测截图
  （含一句结论与实测日期），与机器检测分数并列展示在看板上。机器检测只回答「模型是不是
  被换了」，不回答「它到底聪不聪明」——有些掺假只表现为答题质量下滑，也有客户不信分数、
  要看具体题目的实际作答，这两种情况都得人去测再截图。
  - **不参与机器评分**：不进总分、不进趋势、不改判定标签，是并列的第二个证据来源。
  - 粒度是档位 × 模型，每条独立的对外开关，**新建默认关**（草稿图上公开面不可逆，
    多拨一次开关是可逆的）。只保留最新一张，重传即替换。
  - 没配过的组合**卡片与之前逐像素一致**，不留占位——几百个组合里只有几条会配。
  - 机器测不了的模型（Bedrock 组、图片模型、已停检分组）**允许**配人工实测，那恰恰是最
    需要人测的地方；这与「立即深测」的拒绝规则故意不一致，不要顺手统一。
  - 不受 `public.retention_days` 约束：90 天窗口防的是「拿很旧的自动记录当现状」，
    而人工实测是人主动放上去的一张名片，何时下架是人的判断。
  - 图片端点有**两道**可见性闸门（条目开关 + 该组合是否对访客可见），任一不过回 404。
    第二道不可省：文件名是 `sha256(档位+模型)` 的确定值，知道组合名就能算出来，
    只判条目开关的话 `public_hidden` 分组的截图仍会对外可取。
  - ⚠️ **挂卷里从此有两类数据要一起备份**：`data/probe.db` 与 `data/manual-tests/`。
    只恢复前者会让所有人工实测变成「图片文件缺失」（页面降级显示并给删除入口，
    不自动删记录——结论与日期是人写的，可能只是挂卷没挂上来）。截图目录位置由
    `CCP_DB_PATH` 推导而非单独给变量：两个独立路径几乎一定会被配到两个卷上。
  - 上传限制：PNG / JPEG / WebP（按**内容**嗅探，不看文件名与声称的 Content-Type）、
    单张 ≤ 5 MiB、结论 ≤ 120 字、实测日期不得晚于今天。
- 视频渠道（Kling / Vidu / 豆包视频 / Sora / 即梦）的内置模型列表填充，管理界面模型
  下拉不再为空、无需手敲模型名。缺陷链是：`ChannelType2APIType` 未注册 50/52/54/55
  这四个纯视频渠道（它们没有对应的同步 relay APIType），`controller/model.go` 的
  `channelId2Models` 构造循环在 `!success` 时 `continue`，于是这四个键完全不存在，
  而前端 `getChannelModels(type)` 查不到就返回 `[]` 且无兜底。即梦(51) 是另一种形态：
  它注册了 APIType，但那条路径取到的是图像适配器的列表，视频模型 `jimeng_vgfm_t2v_l20` 缺失。
  填充范围严格限定为「APIType 未注册」+ 即梦，**不对全部非 nil 的 TaskAdaptor 无条件并集** ——
  多个任务渠道与同步 relay 渠道共用编号（OpenAI/Sora、Gemini/Vertex/veo、Ali/wan、
  MiniMax/hailuo、VolcEngine/豆包视频），无条件并集会把视频模型灌进这些主力渠道的下拉。
  刻意不改 `common/api_type.go`：给视频渠道编造 APIType 会污染 `relay.GetAdaptor` 的分发，
  并让按 `APITypeDummy` 遍历的 `openAIModels` 构造循环把视频模型混进 `/v1/models`。
  三条护栏测试在填充改动前后都为绿，其中两条的断言选材有坑：`sora-2` / `veo-*` /
  `doubao-seedance-1-0-pro-250528` 本来就在对应渠道的**同步** `ModelList` 里，
  拿它们做 `NotContains` 在改动前就会 FAIL、护栏形同虚设，所以改用仅存在于 TaskAdaptor
  的模型名，三个同名重合的渠道则改断言「列表与同步 `ModelList` 全等」。
- xAI Grok Imagine 视频接入：`grok-imagine-video`、`grok-imagine-video-1.5`、
  `grok-imagine-video-1.5-lite`。此前是「广告了但不能用」—— 模型名只登记在
  `relay/channel/xai/constants.go`，`relay/channel/task/` 下无 xai 目录、
  `GetTaskAdaptor` 无 `ChannelTypeXai` 分支，一调用就报 `invalid api platform: 48`
  （对应上游 issue #6358、#7352）。渠道号沿用 48，使其成为双适配器共用渠道
  （同步文本走 `APITypeXai`，视频走 TaskAdaptor），与 Gemini(24)/VolcEngine(45) 同构。
  计费走「预扣按秒数 × 分辨率倍率估算，完成时用上游 `usage.cost_in_usd_ticks`
  换算的真实额度覆盖」，好处是不依赖第三方分辨率分档价做最终结算、自动跟随 xAI 调价、
  自动处理「实际秒数 ≠ 请求秒数」与审核拦截时 xAI 仍收费的情况。
  实现吸收上游 PR #4217 的结构但逐条修掉其 6 个缺陷：不发官方明确不支持的
  `seed`/`fps`/`n`（DTO 里根本不声明）、图片提取函数不接受 `*RelayInfo` 以消除
  `EstimateBilling` 的 nil 解引用 panic、分辨率按**短边**选档（原实现 `854x480` 误判
  720p、480p 档永不命中）、`duration` 用 `*int` 保留显式零值。

### Fixed
- grok 的 tick 换算率按实测修正为 `1 USD = 1e10 ticks`。原先依据的第三方标注
  「`500000000` ticks = $0.50」把 480p 的 1 秒单价误当成了 $0.50，按 `1e9` 结算
  **每笔会超收 10 倍**。实测 6 组数据（`grok-imagine-video` 的 1s/6s 480p 与 1s 720p、
  `-1.5` 的 1s 480p、`-1.5-lite` 的 1s 480p/720p）按 `1e10` 折算后与官方头条价
  （480p $0.05 / $0.08，720p $0.07）全部吻合到分位，且 480p 的 1s/6s 严格线性、
  720p/480p = 1.4 与代码倍率表逐位一致。
- 豆包视频渠道的 `duration` 字段被静默忽略。`TaskSubmitReq` 定义了 `Duration int` +
  `json:"duration,omitempty"`，但 `convertToRequestPayload` 此前只读 `req.Seconds`，
  客户端按文档传 `duration` 时该值被丢弃、上游回退默认时长。改为优先 `duration`、
  回退 `seconds`。注意 `TaskSubmitReq.Duration` 是非指针 `int`，客户端不传即为 `0`，
  必须用 `<= 0` 判断而非 `!= 0`，否则 `seconds` 回退路径会失效。
  该修复对全部现有 seedance 模型生效，与模型清单和定价无关。
- 异步任务差额结算与退款后 `tasks.quota` 不落库。`RecalculateTaskQuota` 把
  `task.Quota` 改成实际结算额度、`RefundTaskQuota` 退款后本应清零，但两处赋值都没有
  写库 —— 任务状态的落库（`updateVideoSingleTask` 的 `UpdateWithStatus`）发生在结算
  之前，结算时的赋值没有第二次写入机会。用户余额、令牌额度、`logs` 表此前都是对的
  （资金调整走 `taskAdjustFunding` / `taskAdjustTokenQuota`，与该字段无关），
  错的只有任务列表/详情显示的扣费金额：按量计费的视频任务预扣只占实际额度的一小部分
  （如 grok 1 秒 720p 预扣 $0.0175、实际 $0.07，偏差 4 倍），退款路径更明显 ——
  全额退还后该字段仍是原值，看起来像「失败了还扣了钱」。
  新增 `Task.PersistQuota` 只更新 `quota` 一列：带上 `status` 会绕过
  `UpdateWithStatus` 的 CAS 保护、把并发进程已推进的状态覆盖回去；用单列 `Update`
  而非 `Updates(struct)` 使退款清零不被 GORM 零值省略规则跳过。
  历史数据不回填（可从 `logs` 表的 `pre_consumed_quota` / `actual_quota` 还原）。
- Gemini veo 响应补 `generatedSamples` 字段。`GenerateVideoResponse` 此前只声明了
  SDK 风格的 `generatedVideos`，而 Gemini REST 实际返回 `generatedSamples`，导致
  `ParseTaskResult` 的 `RemoteUrl` 恒为空、那段提取代码不可达。
  **用户可见行为此前不受影响** —— 取视频有三层兜底且每层读的都是 `generatedSamples`
  （`task.Data` 存的是原始 operation、`extractGeminiVideoURLFromTaskData` 与
  `extractGeminiVideoURLFromPayload` 都读它），所以这是死字段清理而非功能修复。
  清理价值是让 `video_proxy_gemini.go` 的 `RemoteUrl` 快路径真正生效（此前恒落空、
  每次都退到第 3 层兜底多发一次请求）。两个字段并存互为回退。

### 视频模型部署注意事项
- **不得把 `grok-imagine-video*` 加入 `TaskPricePatches` 环境变量**
  （`constant/env.go`）。该变量会让 `controller/relay.go` 给任务打上
  `PerCallBilling` 标记，而 `settleTaskBillingOnComplete`
  （`service/task_polling.go`）的 `PerCallBilling` 判定在**第 0 档、早于一切结算逻辑**，
  命中即 `return`。后果是 grok 的按实际花费结算失效，不管生成 4 秒还是 30 秒、
  480p 还是 1080p 都收同一个价。同理 grok 的定价必须配在 `defaultModelRatio`（按量）
  而非 `defaultModelPrice`（按次）—— `sora-2`/`veo-*` 在按次表里，照抄会踩同一个坑，
  有护栏测试断言 `GetModelPrice` 查不到。
  这条约束对任何「靠 `AdjustBillingOnComplete` 或 token 重算决定最终额度」的
  provider 都成立，接新渠道时需留意。
- grok 审核拦截（`respect_moderation == false`）的任务在平台记为**成功但无可用视频**，
  计费按上游实际花费、不退款。这偏离了 spec 原文的「失败态 + 仍按 cost 结算」，
  理由是本仓库的 `TaskStatusFailure` 分支无条件 `shouldRefund = true` 走全额退款，
  且 `settleTaskBillingOnComplete` 只在 SUCCESS 分支被调用 —— 返回 FAILURE 会让
  `AdjustBillingOnComplete` 根本不执行，变成「xAI 已收费而平台退款」的净亏。
  该处置**尚无实测支撑**（未能触发到真实的审核拦截响应），若实际形态与假设不符需修正。
- **seedance 的计费仍是未修复状态。** `defaultModelRatio` 无任何 seedance 条目，
  而 seedance 上游返回 `usage.completion_tokens` 走按量口径：预扣按 `GetModelRatio`
  的兜底值 `37.5/2` 扣一笔，完成后 `RecalculateTaskQuotaByTokens`
  （`service/task_billing.go`）因 `hasRatioSetting == false` 直接 `return`，
  **那笔错误的预扣永久保留且无任何日志** —— 不是不扣钱，是扣错钱且无声。
  本次曾补过基准价与两个新模型（2.5 / 2.0-mini），但因该能力改由其他方案实现而撤回，
  见下方开放项。使用 seedance 前需先在「系统设置 → 分组与模型定价设置」中
  为用到的模型配置 `ModelRatio`（按量口径，**不要**配进 `ModelPrice`）。

### 视频模型开放项
- **seedance（本次撤回，另案处理）**：基准价缺失导致的静默错扣未修；
  2.5 与 2.0-mini 两个模型未纳入 `ModelList`；两个 lite 模型
  （`doubao-seedance-1-0-lite-t2v` / `-i2v`）已被官方关停（模型下线公告 2025，
  处置动作为「关停」，替换模型指向 `doubao-Seedance-1.0-pro-250528`）但仍列在
  `ModelList` 中、且本仓库写法不带 `-250428` 日期后缀与官方 ID 不一致；
  `resolution` 缺省时按基准档计费而上游实际分辨率不回修（`AdjustBillingOnSubmit`
  返回 nil 且未覆写），上游若实际产出 1080p 平台会少收差额；含视频输入的最低 token
  用量下限、1.5-pro 的有声/无声 2 倍差价、Draft 折算系数均未实现。
  这些结论来自本次调研（单价已对火山方舟官方刊例价核实 16/16 一致），
  留给接手方案参考。
- **grok**：`/v1/videos/edits` 与 `/v1/videos/extensions` 未实现（需路由层新增端点、
  源视频输入处理、以及读 MP4 文件头确定输出分辨率 —— xAI 对这两个模式既不在请求也不在
  响应里报告分辨率，约 400-600 行）；Files API（`file_id` 输入形式）未实现；
  `grok-imagine-image*` 图像模型同样只登记未实现，其中 `grok-imagine-image-pro`
  的官方性存疑（不在官方 SDK 的 Literal 列表，实测的中转站 `/models` 也没有它，
  该站列出的是 `grok-imagine-image` / `-2.0` / `-quality` 三个，与官方 SDK 一致）；
  `grok-imagine-video-1.5` 的 1080p 与 3.125 倍率未经实测（实测用的中转站对 1080p
  有本地校验拦截）。
- **veo**：计费口径分歧未决 —— `VeoResolutionRatio` 只区分「4k / 非 4k」，1080p 与
  720p 同价且 4K 倍率取 Vertex 口径，而 ai.google.dev 口径认为 1080p 应独立档、
  fast 基准价应从 0.15 降到 0.10。这是官方价目口径分歧（Vertex AI 定价 vs
  Gemini API 定价），不是实现 bug —— 渠道 24（Gemini）与 41（Vertex）共用同一套倍率表
  而两家官方价目本身不同，是否分别配价需决策。另 `generate_audio` 计费维度缺失
  （上游 vertex-ai 插件有有/无音频分档，本仓库 `EstimateBilling` 只返回
  `seconds` + `resolution` 两维）。
- **公共**：上游视频链路的 8 个加固提交未吸收。其中两个高优先级项已核对结论 ——
  `d6b5ce99d`（HTTP/2 流重置后透明重试）的核心 `req.GetBody` 本仓库
  `relay/channel/api_request.go` 已存在，无需吸收；`df087b022`（SSRF 防护）本仓库
  已有基础层（`common/ssrf_protection.go` 355 行、`video_proxy.go` 的请求前 URL 校验、
  `checkRedirect` 的重定向校验），上游该提交加的是拨号时逐 IP 校验的进阶层
  （新增 `service/protected_fetch_client.go` 239 行 + 测试 317 行，另改 7 个文件），
  范围超出视频改动、应单独立项评审，本次未应用。

### Added
- 令牌管理新增「调整余额」入口，按增量（`mode=add|subtract` + 正数 `value`）调整
  令牌余额，支持可选备注。两个视图均可用，接口按权限分离：
  - 「我的令牌」→ `POST /api/token/:id/quota`（`UserAuth`），归属校验走
    `GetTokenByIds(id, userId)` 强制带 `user_id` 条件，越权改他人令牌查不到记录。
  - 「所有令牌」→ `POST /api/token/all/:id/quota`（`AdminAuth`），可跨用户。
  放开给普通用户的依据：令牌额度不是钱，而是用户给自己设的消费上限。真正的门槛是
  账户额度（`users.quota`，每次消费都查、用户改不了），两者是独立计数器——
  `service.PostConsumeQuota` 一次消费各扣一笔，无划转关系；创建令牌也不扣账户额度。
  用户建令牌时本就能任意填写额度甚至直接勾「无限额度」取消闸门，故编辑时不让调
  只是不一致，没有安全收益。刻意不加「不超过账户额度」校验：它是伪约束（勾无限额度
  即绕过），且账户额度随消费变动会造成「昨天能调今天不能调」。
  刻意不提供「改为某个值」模式——该语义必须先读后写，而读到的值在填写期间可能已被
  扣费改变，覆盖写会抹掉这笔扣费。无限额度令牌入口置灰；加额仍受单令牌最大值与
  部门额度上限约束（与编辑路径同源校验），避免新接口成为绕过限额的后门。
  审计按操作者分流：用户调自己的令牌走 `recordUserSecurityAudit`（不写
  `admin_info`，否则会凭空造出一个管理员身份），管理员代操作走
  `recordManageAuditFor` 留下操作者身份；两者都落 `logs` 表且归属令牌所有者。
- 新增门户首页静态页面，覆盖 new-api 默认首页，无需改代码或重建镜像：
  - `docs/prd/portal-lingmiao-prod.html`（灵妙站）与 `docs/prd/portal-zhiyuan-prod.html`（智源站），
    两站仅域名与品牌文案不同，其余结构一致。
  - 定位为「自投运网关的对外门户」：new-api 作为后端基础设施不在页面出现，
    三大入口分别指向用户服务中心（`/console`）、令牌服务中心与文档服务中心。
  - 样式全部收敛在 `.lmg-portal` 作用域内，按钮盒模型写成行内样式，
    避免与宿主站点全局 CSS 互相污染；顶栏与页脚交由 new-api 框架渲染，页面不重复出现。
  - 供应商展示按境内 / 海外分组，两条反向跑马灯并带边缘渐隐遮罩，
    并遵循 `prefers-reduced-motion` 关闭动画。
  - 部署方式：把 HTML 放到可公网访问的静态地址，后台「首页内容」填入该 URL
    （该字段按 Markdown 渲染，直接粘贴 HTML 源码会被转义成纯文本）。
- 新增门户首页原型 `docs/prototypes/portal-home.html` 及配置样例
  （`portal.config.example.json` / `portal.env.example`），全站文案与入口由
  `window.__PORTAL_CONFIG__` 注入，未注入时回落内置默认以便静态直开。

### Added
- 旧版 UI「分组相关设置 → 分组管理」的删除与取消勾选「用户可选」补上影响预警与级联清理。
  此前这两个操作只在前端改本地表格、再整体覆盖 `GroupRatio` / `UserUsableGroups` 两个配置项，
  `tokens.group` / `tokens.groups` 的残留分组名无人清理，之后编辑令牌即报
  「无权将令牌分配到分组 X」，relay 侧则报「分组 X 已被弃用」或「无权访问 X 分组」。
  - 新增 `GET /api/group/impact`、`GET /api/group/delete/preview`、`POST /api/group/delete`
    （均限管理员）。删除在事务内摘掉令牌的分组引用、`users.group` 回落 `default`、
    清理 8 个相关配置项，提交后回写内存配置并失效缓存。
  - 删除令牌引用后由 `NormalizeGroups` 重建「`groups[0] == group`」不变式，
    剩余分组自动顶替首位，令牌继续可用；唯一分组被删时置空，
    退化为与新建令牌一致的无分组态（跟随所属用户默认分组，计费倍率可能变化，已在预览中提示）。
  - 预览按后果分桶而非只给总数：删除分「仍有其他分组 / 将无分组」，
    取消勾选分「仍有其他分组 / 主分组失效令牌不可用」，后者可展开查看令牌名与所属用户。
  - 取消勾选只预警不级联：该操作可逆（重新勾选即恢复），级联清理会把可逆操作变成不可逆。
    其影响按令牌所有者逐个求值，因标签可用分组、特殊可用分组 `+:` 规则、
    用户自身所属分组三条豁免路径会让部分用户不受影响。
  - `default` / `auto` 补上删除守卫（前端按钮禁用 + 后端校验）。此前仅重命名按钮做了保留分组
    判断，删除按钮可直接删掉 `default`。
  - 渠道与 abilities 的分组引用刻意不清理：分组从 `GroupRatio` 消失后流量已被拦截，
    残留组名不构成故障源，保留则重建同名分组即可恢复。
- cctest-probe 两个检测的目标站改由环境变量给出，不再写死在进仓的 `probe.yaml` 里：
  - `CCP_TARGET_URL` 对应 `target_url`（质量/智力检测，cctest 用各档 sk 打它，产生真实计费），
    `CCP_AVAIL_BASE_URL` 对应 `availability.base_url`（可用性检测，探针用分组 sk 直连）。
    **两者是不同的站**，故用两个独立变量；可用性侧刻意不回落质量侧地址——回落会把一次
    配置遗漏变成「对着错误的站点报告可用率」，而那种错误在看板上看不出来。
  - 复用既有的 `${VAR}` 占位符机制（原先只作用于 sk 与 cctest key），字面量写法仍然支持，
    本地调试可直接在 yaml 里写 `https://...`。展开后照样过 URL 校验，env 里填错当场启动失败。
  - 两个地址都不是凭据，`.env` 与 k8s ConfigMap 皆可放，不必进 Secret；放 Secret 会让
    「换个联调站」也要走密钥变更流程。
  - `availability.enabled: false` 时容许 `CCP_AVAIL_BASE_URL` 缺失（关掉可用性后 env 变量
    常一并回收），此时置空而非留下字面占位符；从配置页重新打开开关会在那一刻被校验拦住，
    而不是等第一轮探针打到一个空地址。
  - 配置页两处「目标站」仍是只读展示，help 文案改为指向对应环境变量；`ccp-dev.sh` 把两个
    变量加入启动前必填校验，漏配时直接点名而非等 Go 侧报错。
- cctest-probe 可用性检测的后台配置页支持停用与清除单条线路（分组）：
  - **停用**（`availability.groups[].disabled`，可在配置页热改）：不再派发探针，
    客户侧看板整个不下发这条线路，管理员侧灰显并标「已停用」，下次探测时刻归零。
    模型清单原样保留，随时可开回来——这与「把模型清单清空」是两件事，后者会丢掉清单。
    停用后手工探测回 409 而非静默成功；候选清单也不再为它打上游。
  - **清除历史数据**（`POST /api/availability/group-purge`，仅管理员）：在同一事务里
    删除该分组的 `availability_probes` 与 `availability_state`。不可逆，前端二次确认，
    立即生效且与「保存」无关。不碰付费产生的质量检测历史（`probe_runs`）。
  - 停用中的分组容许 sk 缺失（线路下线后 env 变量通常一并回收）；重新启用时若 sk
    没补回来，保存会在校验阶段被拒并给出提示，而不是等探针换来一串 401。
  - 分组的存在性与 sk 仍是 probe.yaml + 环境变量的唯一真相，页面上无法新增或永久
    删除分组——「删除」在产品上落为停用 + 清历史。

### Fixed
- 修复分组重命名后令牌残留旧分组名：`renameTokenGroups` 只改写 `tokens.groups`
  数组而未同步 `tokens.group` 单值列，`NormalizeGroups` 规则 1（`group` 非空且不在
  `groups` 中则插入首位）随后把旧名当成「漏填的首位」塞回数组——`["X","A"]` 改名
  X→Y 得到 `["X","Y","A"]`，新名加进去了、旧名没删掉。残留的失效分组名使之后编辑
  该令牌报「无权将令牌分配到分组 X」，relay 侧则被 `middleware/auth.go` 拒绝。
  仅影响把被改名分组排在 `groups` 首位的令牌（非首位时 `group` 已在数组中、规则 1
  不触发），这是该问题长期未暴露的原因。
- 启动时清理令牌中已不存在的分组名（`migrateCleanupTokenGroupResidue`）。
  残留来源不限一种：上述改名缺陷、早期版本删除分组时未级联、以及直接改库等旁路写入。
  清理后由 `NormalizeGroups` 重建「`group == groups[0]`」不变式，剩余分组顶替首位；
  全部失效时置空，退化为与新建令牌一致的无分组态（跟随所属用户默认分组，
  令牌列表页会亮起「请设置可用分组」提示）。
  - 分组全集从 `option` 表直读 `GroupRatio`，**不能**用 `ratio_setting.ContainsGroupRatio`：
    迁移运行在 `InitDB` 阶段，而 `InitOptionMap()` 在 `main.go` 中位于其后，此刻内存配置
    仍是代码内置默认值（仅 `default` / `vip`），据此判定会把所有自定义分组误判为失效并清空。
  - `GroupRatio` 缺失、为空或 JSON 损坏时整体跳过，绝不按「全部失效」处理。
- 修正分组重命名预览的受影响令牌数：此前预览只统计 `tokens.group` 单值列，
  而执行时是「`groups` JSON 数组扫描 + `group` 单值扫描」两者相加，导致
  `groups=["A","X"]` 这类把目标分组排在非首位的令牌预览数不到、执行时却会被改写，
  同时命中两列的令牌又被重复计数。现统一走按 `token.id` 去重的单一扫描函数。

### Changed
- cctest-probe 质量检测在「未测到（检测平台不可用）」时自动重发：30 秒起指数退避
  （30s → 60s → 120s），最多 3 次重试。此前整次检测一旦收尾为 `platform_error`
  就停在那里，看板上留一个数据空洞直到下一个 cron 周期。
  - 判据是失败分类而非「失败了就重试」。`target_error`（cctest 跑完并报告目标站有
    问题）不重发——那是要发现的结论，重发等于为已知答案反复付费，还会把一次真实
    异常在历史上刷成多条；`timeout` 与配置错误同样不重发。
  - 与既有的 `cctest.max_retries` 是两层不同的重试：后者只覆盖「发起这一个 HTTP
    调用」（退避 1s/2s），新增的这层覆盖「整次检测都没跑成」，含发起耗尽、拿到
    taskID 后轮询连续失败、以及 taskID 在 cctest 侧已不存在三种。
  - 每次尝试各落一行记录：一次尝试就是一个独立 cctest 任务（独立 taskID、独立
    扣费），复用同一行会让失败次数在历史上消失，已扣费的尝试也会在账上无痕。
  - 轮询失败与 404 这两类在 `StartCheck` 成功时已扣 credit，重发是再花一次钱，
    单个组合最坏 4 次付费（约 $1.2 + 4 credit）。沿用「不做预算熔断」的既有决策，
    未加熔断保护。重试参数为代码常量，不开放配置——避免与 `max_retries` 语义混淆。
  - 重启恢复路径（`Resume`）刻意不重发：credit 已扣，那里只负责把结果取回来，
    取不回就按平台失败收尾等下个周期，否则启动时每条在途任务都要叠一轮退避。
  - 副作用：管理员手工单测按钮最坏要等 3.5 分钟才返回（该调用是同步的）。浏览器
    可能先放弃，但检测仍会在后台跑完落库，刷新即可见。
- 使用日志 CSV 导出新增「渠道」列（位于「时间」之后），格式为 `渠道名(ID)`。
  数据层 `GetAllLogsForExport` 原本已回填 `channel_name`，只是导出表头从未包含该列。
  渠道已删除导致取不到名字时退化为纯 ID；`channel_id` 为 0 的充值/管理/系统日志留空，
  不写 0 以免被当成真实渠道 ID。该列只反映实际计费的渠道，重试链路
  （`other.admin_info.use_channel`）不展开。
- 会话轨迹 OSS 路径分层从「令牌 + 月」细化到「令牌 + 月 + 日」：
  `traces/{令牌名称}_{token_id}/{YYYYMM}/{DD}/session_{session_id}.jsonl`。
  日期取该批记录中最早的时间戳（会话开始那天），按天下载只需列举一个日目录。
  - 查询侧在时间区间足够窄时（约 1-2 天，即「下载今天/昨天」这类高频场景）
    把 ListObjects 前缀收敛到具体日目录；更宽的区间退回原有的 token 级递归列举。
    日前缀会向更早方向补 7 天，覆盖「路径日期是会话开始日、归档发生在数日后」的错位。
  - 三种布局共存且全部可查：日粒度（当前写入）、月粒度（`…/{YYYYMM}/session_*.jsonl`）、
    最早的无分层格式（`traces/{token_id}/session_*.jsonl`）。历史对象无需迁移。
  - 会话跨天后，后续批次落进新的日目录，同一 `session_id` 因此可能对应多个对象，
    各自内容不同，查询与列表都会完整列出，不会被去重折叠。
  - `/api/traces/files` 响应新增 `date_partition` 字段（对象路径解析出的归属日），
    旧版 UI 轨迹页据此按天分组展示并显示归属日标签。它与 `created_at`（对象最后
    修改时间）语义不同：跨零点归档的会话两者会差一天。
- 旧版 UI 令牌管理页「可用分组」弹窗的分组改为必填，不再允许保存空分组：确定按钮在列表为空时置灰、`handleSave` 前置判空、拒绝移除最后一项分组、移除 `Select` 的 `showClear` 一键清空入口，空列表另有红色 Banner 提示。原「未选择时使用账号默认分组」的降级路径与对应文案随之移除。存量空分组令牌与后端校验语义未改动，此弹窗打开时若为空列表需先选一个分组才能保存。

### Fixed
- 修复令牌余额编辑覆盖并发扣费导致少扣费的问题。原因：`Token.Update()` 的字段白名单
  含 `remain_quota`，编辑令牌是「整个表单整值覆盖」语义，而表单里的余额是打开弹窗那
  一刻的旧快照——管理员填写期间发生的扣费会被这次覆盖写抹掉。修复分三处：
  - `Token.Update()` 白名单移除 `remain_quota`，编辑接口不再写该列；其 Redis 回写也
    改为先读 DB 权威额度再入缓存（原先用内存旧快照整值覆盖 hash，缓存侧有同样的竞态），
    读不到时删除缓存让下次鉴权回源自愈。
  - 新增 `model.AdjustTokenQuota`，用 `remain_quota = remain_quota + ?` 的 SQL 表达式
    做原子增量，与并发扣费不冲突；扣减附加 `remain_quota >= -delta` 条件，余额不足时
    影响 0 行并报错，不会把余额改成负数。刻意只动 `remain_quota` 不动 `used_quota`：
    管理员调额是外部注资而非消费，复用计费路径的 `Increase/DecreaseTokenQuota` 会反向
    改「已用额度」致统计失真。
  - 前端编辑弹窗的余额输入框在编辑态改为只读并提示改用「调整余额」，提交时不再发送
    `remain_quota`；原先编辑态的 `remain_quota <= 0` 校验同时被移除，余额耗尽的令牌
    此前连改名都会被拦住。
- 新增令牌余额调整的操作审计：调额落 `logs` 表（`type=LogTypeManage`，action
  `token.quota_add` / `token.quota_subtract`），在使用日志菜单可见，记录令牌名/ID、
  调整量、调整前后余额与可选备注；日志归属令牌所有者，管理员代操作时另把操作者身份
  写入 `Other.admin_info`。此前改余额没有任何记录。
- 修复管理员「所有令牌」按分组查询只能命中优先级 1 分组的问题；查询现可精确匹配令牌 `groups` 中任一分组，同时避免相似名称误命中。
- 修复多分组令牌的错误日志仍显示主分组：错误落库现优先使用渠道选择实际写入的 `auto_group`，与成功日志的 `relayInfo.UsingGroup` 口径一致；未发生跨分组选路时仍回退原 `group`。
- 修复编辑令牌会清空多分组配置的数据破坏：`EditTokenModal` 的 field 白名单不含 `groups`/`smart_route_enabled`，每次编辑令牌（改名、限额、过期时间等）都会把这两个字段吞成空串/false。现用 `passthroughRef` 在 `loadToken` 时捕获原值，`submit` 时展开进请求体透传。
- 修复管理员编辑令牌会丢失智能路由开关：`UpdateTokenAdmin` 遗漏 `cleanToken.SmartRouteEnabled` 赋值（`UpdateToken` 已有此行），现已补齐。
- 修复令牌 `group` 与 `groups` 字段语义不一致导致的路由缺失：建立不变式 `group == groups[0]`，写侧归一化（`NormalizeGroups()`）+ 启动迁移补齐存量，确保默认分组恒在候选队列首位。修复前 `groups` 不含 `group`，多分组路由只按 `TokenGroups` 构造候选（`channel_select.go:130`），`group` 指向的分组从不被尝试。
- 修复 Task 3 迁移后 playground 分组选择器失效：迁移让全量令牌进入多分组分支（`groups` 全量非空），该分支只看 `TokenGroups` 不看 `usingGroup`，而 playground 选组正是靠改写 `usingGroup`。现在 playground 显式指定分组时清空 `ContextKeyTokenGroups`，令路由退回单组分支。
- 修复管理员升级/降级用户角色（或禁用用户）后，权限需目标用户退出重登才生效的问题
  - 后端：`authHelper` 鉴权时不再只信任 gin session 中登录时写入的 role/status/group，
    改为按 `GetUserCache`（配合 `ManageUser` 已有的缓存失效）校准最新值；缓存读失败时
    严格回退到 session 旧值，绝不误判无权限。`UserBase` 新增 `Role` 字段随缓存重建。
    顺带修复"禁用用户后仍可在 TTL 内发起请求"的同源问题。
  - 前端：`_authenticated` 路由守卫由"整会话只复验一次"改为 30s TTL 复验，角色变更后
    目标用户无需重登，导航即可让"所有令牌"等依赖 role 的 UI 及时刷新。

### Added (Story 7.1)
- 90 天滚动归档 cron `archive_rotate`：每月 1 日 00:00 UTC 触发，把 5 张历史表
  （`probe_history` / `error_aggregation` / `balance_history` / `alert_history` /
  `cron_run_history`）90 天前数据滚到 `ops-site-archive-YYYYMM.db`，主库随之清理。
- `audit_log` / `secret_store` 永不归档（C5 强约束）。
- 幂等保证：`INSERT OR IGNORE` + 5 表 `id` 主键去重，崩溃后下月重跑安全。
- 新增 `OPS_SITE_ARCHIVE_DAYS` 配置（默认 90）。
- 新增 `internal/repo/opsdb/migrations/archive_schema.go` 共享 schema 常量，
  与 baseline.sql 一致性由 archive_schema_test.go 锁定。

### Added (Story 7.2)
- R5 月度自检 cron `selfcheck`：每月 1 日 01:00 UTC 触发（避开 `archive_rotate`），
  验证 4 项关键路径：主站 PG 连通 / admin API 连通 / 告警通道连通 / 归档完整性。
- 三态分级：healthy（全 OK）/ degraded（部分 channel 失败，audit_log 记录）/
  critical（PG/AdminAPI/Archive 任一失败 OR 全 channel 失败，触发兜底邮件）。
- 兜底邮件独立 SMTP 配置（`OPS_SITE_FALLBACK_SMTP_*`），启动期缺失仅告警不阻断；
  月度自检 critical 失败时降级到通用 alert dispatcher（单一例外路径）。
- 新增 `internal/alert/fallbackmail` 包：net/smtp 标准库，自动识别 SSL(465) / STARTTLS(587/25)。
- 新增 `internal/service/selfcheck` 包：4 个独立 Check 函数 + Runner 编排。

### Added
- 新增 `benchmark/` 独立子模块：OpenAI Chat Completions 兼容后端的 token 压测工具
  - 多模型并行 worker pool + 单模型 QPS 限速 + UI 启停
  - 真实大 prompt（内置 article/qa/code/dialog 题库 + 语料填充到目标 token 数）
  - 兼容流式（SSE）与非流式，自动捕获 `usage` 字段（含 cache/reasoning tokens）
  - 实时指标：成功率、p50/p95/p99 延迟（tdigest）、token 累计、错误分类、5 分钟时序
  - SQLite (WAL) 持久化 + 批量入库 + 按天清理
  - 单文件嵌入式 Web UI，`benchmark run --auto-start` 一键开跑
- 提供 `benchmark/benchmark.sh` 启停脚本（start/stop/restart/status/logs/build），自动 build + 后台运行 + 健康检查 + 端口冲突自检
- 配置文件 `benchmark/config.yaml` 跟随仓库提交，`benchmark run --config` 支持指向其他路径覆盖默认
  - 独立 `cobra` CLI（`./benchmark/cmd/benchmark`），与主进程完全解耦
- 新增管理 SQL 模板执行接口（`POST /api/sql/exec`、`/api/sql/templates/*`、`/api/sql/exec_logs`）
  - 命名 SQL 模板 + 命名参数 (`@name`) + GORM `sql.Named()`，三库（SQLite/MySQL/PostgreSQL）兼容
  - 模板存数据库（`sql_templates`），内存缓存，Redis pub/sub 热更新，无 Redis 时 60s 兜底 reload
  - 全局 IP 白名单（system option `SqlExecGlobalAllowedIPs`） + 模板级 IP 白名单
  - 模板级最低角色（默认 admin=10，可设 root=100）
  - SQL 静态校验：首关键字白名单 + DDL/DCL/文件 IO 黑名单 + 多语句 + 注释拒绝
  - 独立审计表 `sql_exec_logs`，敏感参数自动脱敏，默认保留 90 天（`SqlExecLogRetentionDays`）
  - 默认 `SqlExecEnabled=false` fail-closed，新部署需 root 主动开启
  - 首发预置 7 条模板（5 报表 query + 2 维护 exec）
