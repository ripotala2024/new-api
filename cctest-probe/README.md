# cctest-probe — 模型探测监控

定时通过 [cctest.ai](https://cctest.ai) 探测本站各档位对外交付的模型是否被上游**掺假或降智**，结果留痕到 SQLite，并以 Portal 形式展示趋势。

这不是一次性测试工具——单次检测 cctest 官网就能跑。本服务的价值在于**持续留痕的证据链**：对内做质量预警（掉分能定位到何时开始、哪一维扣分、哪一轮倍率异常），对外让客户自己看检测历史而不是只听口头承诺。

## 当前分组配置（2026-10-27）

当前 `probe.yaml` 已启用 `quality_by_group: true`。质量与可用性看板都按
**档位 → 分组 → 模型** 展示，统一维护 `availability.groups`：23 个分组，
302 个分组与模型组合（一档 12 组 / 134 个，二档 7 组 / 110 个，三档 4 组 / 58 个）。
下面部分早期说明仍描述旧的档位抽查模式；实际初值以 `probe.yaml` 为准。

- `group_quality_target_url` 显式使用 `${CCP_AVAIL_BASE_URL}`，匹配本次提供的分组令牌。
  旧 `target_url` / `CCP_SK_TIER*` 仅用于 `quality_by_group: false` 的旧模式。
- 质量检测沿用所属档位的 cron，各分组使用自己的 SK；同模型在不同分组的评分与历史独立。
  旧档位历史保留，新分组不会继承旧档位的评分。现有数据库列 `probe_runs.tier_id`
  在分组模式下保存唯一分组 ID，API 同时提供所属档位信息。
- `testing_disabled: true`：关闭检测，保留两个看板的分组及模型展示。
  AWS 直连 `tier1-g2` 默认关闭。与已有的 `disabled: true`（线路下线、公开页隐藏）不同。
- `excluded_models`：保留模型展示，但跳过定时、一键全测及手动检测。
  当前列表中所有名称含 `image` 的图片模型均默认排除。
- `public_hidden: true`：分组仅管理员可见，仍按原有节奏检测。
- `hidden_models`：仅对访客隐藏指定模型；模型、历史记录和检测设置均保留。
  公开看板和历史查询接口都按此过滤，管理员可查看隐藏模型的 cctest 结果。
- 在「检测配置 → 质量检测 / 可用性检测 → 各分组」中设置分组的「公开显示」与「启用检测」，
  或在「模型开关」中逐个调整。两个开关独立，可只检测、不公开；两个看板共用设置，保存后同步生效。
  分组开关优先于模型开关，`disabled: true` 仍表示整条线路停用。
- 模型质量右上角「刷新」仅管理员可见。确认后立即返回 `202`，检测由服务后台执行。
  并发保持 `schedule.concurrency`（默认 8），其余组合在 FIFO 队列等待；刷新或关闭浏览器不会取消。
  再次提交返回 `409`，不会打断或重复创建检测。页面重新打开后通过管理员专用
  `GET /api/probe-all` 恢复进度，展示已完成、运行中和排队中的数量。
  有全量任务时，定时派发和单卡检测不会额外提交重复的一轮；已有单卡或定时任务时全量提交也会拒绝。
  未登录用户与页面自动刷新仅读取结果，不会发起检测。
  队列及批次进度属于当前服务进程；Pod 重启后，已持久化的上游 taskId 沿用原有恢复逻辑，
  尚未提交的内存排队项不会跨 Pod 重启保留。恢复期间拒绝新检测，避免重复付费。
  页面设置仍优先于 YAML 初值；已有部署如需采用新清单，应核对已有覆盖项。
- cctest 仅支持能解析为 Claude/Codex 的文本模型。全部分组与模型仍在质量看板展示，
  未启用、被排除或不支持检测的项目统一标注「暂不支持质量检测」，检测时跳过。
  `client_profile` 仅用于可用性探针的请求特征，不再阻止质量检测；质量检测按目标站实际返回结果记录。
- 候选模型仅用于输入提示，不会自动加入检测。启用质量检测会产生 cctest credit 与目标站真实调用。

本地 `.env` 不入仓，Docker 构建上下文也排除它。运行前仍需设置
`CCP_ADMIN_PASSWORD` 和 `CCP_CCTEST_KEY`。

容器测试：

```bash
docker build --target test -t cctest-probe:groups-test .
docker build -t cctest-probe:groups .
```

## 它解决什么问题

我们自己的日志只能证明"请求成功了"，证明不了"返回的真是 Opus"。cctest 用黑盒方式打我们的站，通过数字指纹归因、签名校验、流/非流结构、知识库探测等维度判定响应到底来自哪里，并可审计 token 用量倍率。

## 快速开始

```bash
cp .env.example .env     # 填入密钥
vim .env
./ccp-dev.sh up          # 起前后端
```

前端 <http://localhost:5273>，后端 <http://localhost:3100>。

**不要手工 `go build` + 拼环境变量**：`ccp-dev.sh` 会校验必填项、建数据目录、起前后端。手工起容易漏变量，失败信息还很难看懂。

其他子命令：`./ccp-dev.sh down | logs | status`。

## 配置

分三处，边界清晰：

| 来源 | 管什么 | 进仓 |
|------|--------|------|
| `probe.yaml` | 档位骨架、模型清单、cron、检测深度的**初值** | ✅ 进仓，**不得含密钥** |
| `.env` | cctest key、各档 sk、管理密码、两个检测的目标站 | ❌ 不进仓 |
| 配置页（`/settings`） | 节奏、模型清单、保留天数、公开开关的**运行时覆盖** | 存 SQLite |

多行结构（模型列表、cron）塞进环境变量会退化成逗号串，难读难 review；而密钥进仓是硬伤。所以拆开各管一段。

`probe.yaml` 里的 `sk` 支持两种写法：直接内联（本地调试），或 `${CCP_SK_TIER1}` 从 env 取（生产）。

### 两个目标站

质量（智力）检测与可用性检测打的是**两个不同的站**，各由一个环境变量给出：

| 变量 | 对应 yaml | 谁在打 |
|------|-----------|--------|
| `CCP_TARGET_URL` | `target_url` | cctest 用各档 sk 打它，产生真实计费 |
| `CCP_AVAIL_BASE_URL` | `availability.base_url` | 探针用分组 sk 直连，不花 credit |

走 env 而非写死在 yaml 里，是为了让同一份镜像能打生产站与联调站——写死会让换站变成改代码提交。两者都不是凭据，`.env` 与 k8s ConfigMap 都可以放，不必进 Secret。字面量写法仍然支持，本地调试直接在 yaml 里写 `https://...` 也行。

**不要把两个变量填成同一个站。** 可用性侧刻意不回落质量侧的地址：回落会把一次配置遗漏变成"对着错误的站点报告可用率"，而那种错误在看板上看不出来。变量缺失时启动直接失败并点名是哪个。例外是 `availability.enabled: false`——关掉可用性后 env 变量常一并回收，此时容许 `CCP_AVAIL_BASE_URL` 缺失；想从配置页再打开，得先把变量补回来并重启。

两个地址都是配置页上的**只读**项：它们是探针与候选源的构造参数，热改要重新装配，故改完必须重启。

### yaml 与配置页的优先级

**库里的覆盖赢。** `probe.yaml` 给的是初值，管理员在配置页改过的项以库为准，改完即时生效、不必重启。

这类设计最容易踩的坑是运维改了 yaml、重启、没反应、查不出原因。两个措施挡它：配置页上每个被覆盖的项都并排显示 yaml 初值；启动日志打的是生效值并带 `settings_revision`（0 为纯 yaml）。

**档位 id 与 sk 只能来自 yaml 与环境变量**，配置页改不了，也不能新增档位。sk 是凭据，不入库也不过浏览器。引用了 yaml 里不存在的档位的覆盖会被拒——留着它只会在真发起检测时才炸，而页面上看着一切正常。

若 yaml 改动后与已存的覆盖冲突（例如删掉了被覆盖引用的档位），服务**仍按 yaml 初值正常启动**，并在配置页顶部红条标明覆盖未生效。不这么做的话，一次 yaml 手改就能让服务起不来，而这个服务的价值恰在于持续运行。

### 当前配置

两档 × 四模型（2026-10-19 确认）：

| 档位 | 模型 |
|------|------|
| `tier1`（1 档） | claude-opus-5-5、claude-sonnet-5-5、gpt-6.1-sol、gpt-6-astra |
| `tier2`（2 档） | 同上 |

模型提在 `default_models`，某档要测不同集合时在该档用 `models` 覆盖。

### 环境变量

全部以 `CCP_` 为前缀，见 `.env.example`。必填：`CCP_ADMIN_PASSWORD`、`CCP_CCTEST_KEY`、`CCP_SK_TIER1`、`CCP_SK_TIER2`、`CCP_TARGET_URL`、`CCP_AVAIL_BASE_URL`（后者在可用性停用时可省）。

## 两档节奏与成本

| 节奏 | cctest 参数 | 轮次 | 默认 cron | 得到什么 |
|------|-------------|------|-----------|----------|
| 浅测 | `attributionOnly` | 3 | `0 */4 * * *`（每天 6 次） | 判定 + 指纹归因 + 概率分布 |
| 深测 | `checkTokenUsage` | 11 | `0 3 * * *`（每天 1 次） | 11 维评分 + tokenAudit 倍率 |

**检测会花真钱。** 每次调用扣 1 个 cctest credit，同时因为是拿我们自己的 sk 打自己的站，还会在主站产生真实计费。

当前配置（2 档 × 4 模型 = 8 个组合）的量级：

- 浅测 8 × 6 = 48 次/天，深测 8 × 1 = 8 次/天
- 合计约 **56 credit/天 ≈ 1680/月**
- 自有 token 约 **$6.2/天 ≈ $186/月**（深测 ~$0.30、浅测 ~$0.08 每次）

嫌贵就把 `schedule.shallow.cron` 调稀，配置文件改一行的事。

本服务**不做成本汇总也不做预算熔断**（有意的取舍）。这意味着 credit 耗尽只能通过检测开始持续失败被动发现——届时页面会把这些记录标为"未测到"而非"服务异常"。

## 权限

只有两种角色，没有中间态：

| | 普通用户（未登录） | 管理员（登录） |
|---|---|---|
| 可见页面 | 主看板 + 详情页 | 全部 |
| 检测历史页 | ❌ | ✅ |
| 手工触发检测 | ❌ | ✅ |
| 判定 / 总分 / 趋势 | ✅ 全量照实 | ✅ |
| 归因结论（预测模型、概率、是否被换） | ✅ | ✅ |
| 11 维明细 / tokenAudit / 错因 / 原始 JSON | ❌ | ✅ |
| 人工实测截图 | 仅该条开关打开时 | ✅ 全部 |
| 上传 / 删除人工实测 | ❌ | ✅ |

**异常结果对外全量照实**，不筛不美化。只公开好结果的话，客户一对比 cctest 公共数据就发现不一致，信任反而崩塌。

登录用独立管理密码（`CCP_ADMIN_PASSWORD`），不复用主站令牌。

## 人工智力测试截图

机器检测回答的是「这个模型是不是被换掉了」，不回答「它到底聪不聪明」。有些掺假不表现为指纹异常，只表现为答题质量下滑；也有客户不信机器分数、要看具体题目的实际作答。这两种情况都要人去实测然后截图。

这个功能就是把那张截图放到看板上，和机器分数并列展示。

- **粒度是「档位 × 模型」**，每条独立开关。绝大多数模型不会配——人工实测要花人的时间，而几百个组合里只有几条配过，所以**没配过的卡片与之前逐像素一致**，不留占位。
- **只保留最新一张**，重传即替换，不做历史版本。一个组合一张图，要展示多道题就自己拼成长图。
- **不参与机器评分**：不进总分、不进趋势折线、不改判定标签。它是并列的第二个证据来源。
- **不受 `public.retention_days` 约束**：机器检测是自动产生的连续流，90 天窗口防的是「拿很旧的自动记录当现状」；人工实测是人主动放上去的一张名片，何时下架是人的判断。
- 机器测不了的模型（Bedrock 组、图片模型、已停检分组）**允许**配人工实测——那恰恰是最需要人测的地方。这与「立即深测」的规则故意不一致，不要「顺手统一」。

管理入口两处：看板卡片上就地上传（图标在雷电按钮旁），以及 `检测配置 → 人工实测` 的总览表格（可一眼看出哪些配了、哪些没开、哪些图丢了）。该表格的改动**立即生效**，不走统一保存。

端点：

| 端点 | 权限 | 说明 |
|---|---|---|
| `GET /api/manual-tests/image?tier=&model=&v=` | 公开（双重闸门） | 吐截图。非管理员须同时满足「该条开关打开」**且**「该组合对访客可见」，任一不过回 404 |
| `GET /api/manual-tests` | 仅管理员 | 总览，含 `image_missing` / `orphan` 标记 |
| `POST /api/manual-tests` | 仅管理员 | 创建或更新（multipart；省略 `image` 即只改结论、日期与开关） |
| `DELETE /api/manual-tests?tier=&model=` | 仅管理员 | 删记录与截图，幂等 |

图片端点的第二道闸门不可省：文件名是 `sha256(档位+模型)` 的确定值，知道组合名就能算出来。只判条目开关的话，一个 `public_hidden` 分组的截图仍会对外可取。

上传限制：PNG / JPEG / WebP（按**内容**嗅探，不看文件名与声称的 Content-Type），单张 ≤ 5 MiB，结论 ≤ 120 字（按字符计，不是字节），实测日期不得晚于今天。新建时对外开关**默认关**——草稿图直接上公开面不可逆，多拨一次开关是可逆的。

## 三条实测结论（照官方文档写会错）

调研时用真实 key 打过 cctest 的 API，发现三处与官方文档不一致。改动相关代码前务必先看这里，设计文档 `docs/superpowers/specs/2026-10-19-cctest-probe-portal-design.md` §3 有完整记录。

### 1. `provider` 必须显式传，只能是 `claude` 或 `codex`

文档说它选填、"不传则自动探测"。实测：**不传时默认按 claude 处理，不看模型名**。对 `gpt-6-astra` 不传 provider，响应里 `provider` 仍是 `claude`——整条 GPT 检测静默走错流程，cctest 不报错，结果全部失真。

合法值只有两个，传 `openai` 会被拒：`400 {"error":"provider must be \"claude\" or \"codex\""}`。注意内部键名是 `codex` 而非 `chatgpt`，尽管官网 UI 显示的是 ChatGPT。

本服务按模型名前缀自动归类（`claude-*` → claude，`gpt-*`/`codex-*` → codex），命名不规则时可在配置里写 `模型名@codex` 显式覆盖。

### 2. 浅测与深测是两套不可比的体系

浅测（`attributionOnly`）返回的**不是** 11 维评分的子集，而是一套独立结构：

- `mode: "attribution"`
- `verdictKey` 是 `attr_match` / `attr_uncertain`——**不在文档记载的五个取值里**
- `scores` 只有 `model_attribution` 一维，`total` = 该维 × 10
- 带一个完整的 `attribution` 对象（预测模型、概率、`top[]` 分布、`swapSuspected`、`reason`）
- 没有 `tokenAudit`

所以**浅测的 100 和深测的 100 含义完全不同**：前者只代表归因一维满分，后者是 11 维全过。两者不能画在同一条趋势线上——详情页为此分成两张图，查询层也强制要求指定深度。

浅测的回报比预期高：`swapSuspected` 是明确的布尔结论，驱动"是否被换"的判断比用分数靠谱。

两套响应的字段差异（2026-10-19 用真实 key 对打确认）：

| 字段 | 浅测 | 深测 |
|------|------|------|
| `mode` | `"attribution"` | **不存在** |
| `provider` | `"claude"` / `"codex"` | **不存在** |
| `latencyMs` / 任何延迟字段 | **不存在** | ✅ |
| `streamChannel` / `nonStreamChannel` | **不存在** | ✅ |
| `tokenAudit` / `tokenBaseline` | **不存在** | ✅ |
| `infoChecks` / `hasVertex` / `metrics` | 不存在 | ✅（文档未提） |
| `scores` 维数 | 1 | 11 |

两处连带影响：`IsDeep()` 靠"深测无 mode"成立（空串归深测）；浅测记录的延迟列永远为空，详情页标注了"仅深测提供"以免被当成故障。

### 3. `/api/v1/status` 不是文档说的那个

文档称它返回账号级检测聚合（totalChecks、avgScore、successRate…）。实测它返回的是**上游厂商状态镜像**（OpenAI / Claude / Gemini 的 status 页），而且**不需要鉴权**——不带 key、带错误 key 都返回 200 同样内容。

推测的 `/api/v1/credits`、`/me`、`/account`、`/monitors`、`/checks` 全部 404。所以 **credit 余额无法在页面上显示**，只能去 cctest 控制台人工看。

原设计里"镜像 cctest 监控数据"那条辅助数据源因此从 v1 移除。

## 架构

```
cmd/cctest-probe/     装配：.env → config → store → scheduler → http
internal/config/      probe.yaml 解析、env 占位符展开、启动校验、provider 归类、覆盖叠加
internal/settings/    yaml 基线 + 库内覆盖 → 当前生效配置快照（热更新单一出口）
internal/cron/        5 字段 cron 解析与触发判定（独立成包避免循环依赖）
internal/cctest/      cctest.ai API client（仅标准库）
internal/store/       SQLite schema、迁移、读写
internal/scheduler/   两档节奏触发、并发闸门、任务状态机、重启恢复
internal/manualimg/   人工实测截图的文件存储（哈希文件名、类型嗅探、原子替换）
internal/httpapi/     REST 端点、鉴权、统一脱敏出口
internal/web/         go:embed 前端产物
web/                  React 19 + antd 5 + Vite 前端
data/                 SQLite 文件 + manual-tests/ 截图目录（挂卷）
```

### ⚠️ 挂卷里现在有两类数据，必须一起备份

```
data/probe.db          检测记录、配置版本、人工实测元数据
data/manual-tests/     人工实测截图文件（库里只存文件名）
```

只恢复 `probe.db` 会让所有人工实测变成「图片文件缺失」——库里有记录、文件不在。页面会降级显示并给删除入口（不会显示破图，也不会自动删记录，因为结论与日期是人写的，可能只是挂卷没挂上来），但截图本身找不回来。

截图目录的位置由 `CCP_DB_PATH` 推导（同级的 `manual-tests/`），**刻意不单独给环境变量**：两个独立路径配置几乎一定会被配到两个卷上，而那正是上面这种不一致的来源。

注：本仓库目前没有自动备份流程（k8s 用 hostPath，CI 只管构建推镜像）。这是本功能第一次让挂卷里出现第二类需要备份的东西。

与主站**零代码耦合**：不 import 主站任何包，不读它的数据库。检测请求由 cctest 用我们提供的 sk 发起。

依赖策略对齐同仓 `ops-site`（有 `go.sum` 和 `data/` 卷），视觉规范对齐 `token-portal`。注意 token-portal 的"Go 侧零依赖 + 无状态不落盘"两条铁律**不适用**于本服务——需求本身就是持久化。

### 几个有意的设计取舍

**档位骨架留在 yaml，可调项入库**。sk 必须来自环境变量，故档位的存在性只能由 yaml 定义；而节奏与模型清单是运维要反复调的东西，锁在文件里意味着每次调整都得改文件再重启。于是只让后者入库，前者仍是单一来源，不必维护"库里的档位"与"文件里的档位"的一致性。

代价是多了一层优先级关系要解释，用配置页上并排显示 yaml 初值来摊平。

**失败分三类**，这是 UI 正确性的基础：

| 类型 | 触发条件 | 含义 | 页面呈现 |
|------|----------|------|----------|
| `platform_error` | cctest 5xx / 网络不通 / 401 / 额度耗尽 | 我们的**监控**失效 | 未测到（灰色） |
| `target_error` | cctest 跑完并报告目标站错误 | 我们的**服务**有问题 | 异常（红色） |
| `timeout` | 超过 `task_timeout` | 未测到 | 未测到（灰色） |

把前者显示成"异常"会凭空抹黑自己，把后者显示成"数据缺失"则掩盖本该被看见的问题。

**重启恢复只轮询不重发**：credit 在发起时就扣了，重新发起等于白花一次钱，而结果本来能取回。

**`verdict_key` 列不加 CHECK 约束**：两套取值域共存，且 cctest 可能新增判定。加约束会让未知判定写入失败——那恰恰是最该留痕的结果。

## 部署

### CNB 构建

仓库根目录的 `.cnb.yml` 已配置独立构建流水线。先提交并推送包含该配置的代码，再在仓库根目录推送版本标签：

```bash
git tag cctest-probe-v0.1.0
git push origin cctest-probe-v0.1.0
```

CNB 使用 `cctest-probe/` 作为构建上下文，通过现有 Dockerfile 构建前端并嵌入 Go 二进制，发布 `linux/amd64` 和 `linux/arm64` 镜像到当前仓库的 Docker 制品库：

```text
${CNB_DOCKER_REGISTRY}/${CNB_REPO_SLUG_LOWERCASE}/cctest-probe:0.1.0
```

镜像只发布对应版本标签。部署时将 `deploy/k8s/30-deployment.yaml` 中的 `image` 替换为实际制品地址和版本。构建使用 CNB 内置凭据，运行所需的 `CCP_*` 密钥通过部署环境注入。

### 本地构建

在 `cctest-probe/` 目录下执行：

```bash
docker build -t cctest-probe:latest .
docker run -d \
  -p 3100:3100 \
  -v /srv/cctest-probe/data:/app/data \
  --env-file .env \
  cctest-probe:latest
```

`/app/data` **必须挂卷**，否则容器重建丢掉全部检测历史——而历史趋势正是这个服务的核心价值。

### ⚠️ 部署前安全核查

这个服务默认把一部分数据公开到公网（`public.enabled: true`）。上线前**务必**不带任何 cookie 逐个打这些端点核一遍：

```bash
B=https://your-host

# 这四个应当 200，且响应全文不含 sk- / cct- / scores / token_audit / error_message
for ep in /api/overview '/api/detail?tier=tier1&model=claude-opus-5-5' \
          '/api/runs?tier=tier1&model=claude-opus-5-5' /api/config; do
  curl -s "$B$ep" | grep -cE 'sk-|cct-|scores|token_audit|error_message'
done

# 这些必须 401
# /api/settings 的 GET 也要挡：它回传档位节奏、模型清单与变更历史。
# /api/manual-tests 的 GET 也要挡：它回传孤儿条目与文件缺失标记。
for ep in /api/history /api/runs/1/raw /api/settings /api/manual-tests; do
  curl -s -o /dev/null -w '%{http_code}\n' "$B$ep"
done
for ep in /api/probe /api/settings /api/manual-tests; do
  curl -s -o /dev/null -w '%{http_code}\n' -X POST "$B$ep"
done
curl -s -o /dev/null -w '%{http_code}\n' -X DELETE "$B/api/manual-tests?tier=t&model=m"

# 人工实测截图：把一个**开关关着**的组合填进去，必须 404（不是 403，也不是 200）。
# 这条核的是条目开关与分组可见性两道闸门都在生效——文件名是
# sha256(档位+模型) 的确定值，闸门漏了就等于截图裸奔。
curl -s -o /dev/null -w '%{http_code}\n' \
  "$B/api/manual-tests/image?tier=<关着的档位>&model=<模型>"
```

脱敏在服务端执行（`internal/httpapi/sanitize.go` 是唯一允许产出对外记录的出口），单测也覆盖了端点级遍历。但装配环节——中间件顺序、路由注册——正是单测照不到而最容易出错的地方，所以这一步要在真实镜像上做。

反代层还需要：HTTPS、公开端点限速（防爬）。

## 测试

```bash
go test ./...                      # 后端，270 个用例
cd web && bun run typecheck        # 前端类型检查
cd web && bun run build            # 前端构建
```

测试重点守五件事：失败三分类正确（直接决定 UI 正确性）、脱敏不漏（用键存在性断言而非零值比较）、重启不重发已付费任务、cron 边界（月末、闰日、周日 0/7 双形式）、配置覆盖的热生效与隔离（校验失败不留版本、非法覆盖不拖垮启动、调度器读到的是新节奏）。
