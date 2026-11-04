# 视频模型接入公共基础技术规格

- **文档类型**：技术规格（SPEC）— 公共篇
- **日期**：2026-11-02
- **基线**：`main` @ `cd5f6f204`
- **Tier**：2
- **系列**：本文为三份视频 SPEC 的共同前提，另两份为
  - `2026-11-02-video-01-seedance-spec.md`（豆包 seedance）
  - `2026-11-02-video-02-grok-spec.md`（xAI Grok Imagine）
  - veo 另有核实中的独立评估，见 § 6

> 本文承载三份 SPEC 共用的架构结论与一处跨 provider 的缺口修复。两份 provider SPEC 不重复这些内容，直接引用本文章节号。

---

## 1. 背景与架构决策

### 1.1 已核实的现状

视频能力在本仓库**已经打通**，不是从零开始：

| 层 | 现状 | 位置 |
|---|---|---|
| 任务适配器注册 | 11 个平台（ali/kling/jimeng/vertex/vidu/doubao/sora/gemini/minimax/suno） | `relay/channel/task/`，注册于 `relay/relay_adaptor.go:138` |
| 路由 | OpenAI 兼容 + Kling 原生 + 即梦官方 | `router/video-router.go` |
| 轮询与结算 | 异步任务轮询、差额结算 | `service/task_polling.go`、`controller/task_video.go` |
| 视频代理 | 上游内容代理、Gemini 专项 URL 提取 | `controller/video_proxy.go`、`video_proxy_gemini.go` |
| 老版 UI 展示 | 侧边栏 `/console/task`、任务表、视频预览弹窗 | `web/classic/src/{pages/Task,components/table/task-logs}` |

默认前端主题为 `classic`（`common/constants.go:25` `themeValue.Store("classic")`），双 UI 通过 `ThemeAwareFS` 运行时切换，非编译期二选一。

### 1.2 上游已不可直接跟随

- **插件化分水岭**：上游 `eb48396d5`（2026-08-29, PR #7076）将全部内置 Go task adaptor 替换为沙箱 JS 插件系统。`relay/channel/task/<provider>/` 已从上游 `main` 删除，各 provider 迁入 `plugins/tasks/<provider>/plugin.js`。该提交 300+ 文件、`+52,290 / -6,326`，并新增 `pkg/jsplugin/`、`plugins/tasks/`。
- **老版 UI 删除边界**：上游 `31d70fca3`（2026-07-20, PR #6329）`+17,410 / -147,812`，178 个删除文件中 175 个位于 `web/classic/`；同一提交将 `web/default/` 上提为 `web/`。该提交同时引入 dashboard stateless token/session control，不能视作单纯目录删除。
- **本地定制集中在 classic**：自上次同步上游（2026-07-04，上游 `722d0366b`）以来，`web/classic/` 有 73 个本地提交，`web/default/` 仅 17 个，双 UI 同改仅 8 个。classic 承载 trace 会话轨迹、排行导出、令牌多分组、分组级联清理、余额调整等业务功能。

**架构决策：守住当前 Go adaptor 分叉点。** `eb48396d5` 之后的上游后端提交几乎全部作用于 `pkg/jsplugin/`、`plugins/tasks/*.js`、插件化重写后的 `relay/channel/task/{jsplugin,taskcommon}`，这些路径在本仓库不存在，cherry-pick 失效。三份 SPEC 均在 Go adaptor 架构上实施，不吸收插件系统。

将来若迁入插件系统，三份 SPEC 的改动会被插件实现覆盖，属预期内的沉没成本。

### 1.3 与既往双轨计划的关系

`docs/plans/2026-08-27-upstream-rc21-rc26-two-track-plan.md` 已确立双轨策略（目标 A 保留双 UI 升到 rc.21；目标 B 另起新 UI 分支），与本次调研互证同一共同祖先 `722d0366b` 与同一 classic 删除边界 `31d70fca3`。该计划**从未执行**（无 `upgrade/*` 分支，`VERSION` 仍为 `1.0.0-rc.4-client-info-fix`）。

三份 SPEC **不依赖也不触发**该计划。

---

## 2. 三条计费口径（关键背景）

本仓库视频任务的计费有三种口径，混淆会直接导致金额错算。理解这一节是读另两份 SPEC 的前提。

```
relay/relay_task.go:181  ModelPriceHelperPerCall
  ├─ GetModelPrice(模型) 命中 → 按次：quota = 价格 × QuotaPerUnit × 分组倍率
  │                              并打上 PerCallBilling 标记
  └─ 未命中 → GetModelRatio(模型) → 按量：quota = ratio/2 × QuotaPerUnit × 分组倍率
                                     （预扣一半，完成后按真实用量重算）
```

完成时 `service/task_polling.go:633` 的 `settleTaskBillingOnComplete` 分三档：

1. `PerCallBilling` 为真 → **直接跳过差额结算**
2. `adaptor.AdjustBillingOnComplete` 返回正数 → 用该额度
3. `taskResult.TotalTokens > 0` → `RecalculateTaskQuotaByTokens` 按 `totalTokens × modelRatio × groupRatio × otherMultiplier` 重算
4. 都不满足 → 保持预扣额度

| 口径 | 适用 provider | 配置位置 |
|---|---|---|
| **按次固定价** | sora-2(0.3)、sora-2-pro(0.5)、veo-3.0/3.1(0.4/0.15) | `defaultModelPrice`（`model_ratio.go:268` 起，美元/次） |
| **按量（token）** | seedance | `defaultModelRatio`（`1 ratio = $0.002/1K tokens = $2/1M tokens`） |
| **按秒 × 分辨率** | xAI Grok Imagine | 上游与本仓库均无内置条目；按 grok SPEC § 4.4，**必须走 `defaultModelRatio`** 才能用上游回报的实际花费结算 |

**按次与按量的差额结算行为不同，这是选表的决定因素。** 两者在预扣阶段都会乘 `OtherRatios`（`relay_task.go:196`），但：

`PerCallBilling` 的赋值（`controller/relay.go:640`）为
```go
PerCallBilling: common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
```
其中 `UsePrice` 为真**正是"命中了 `ModelPrice`"**。而 `settleTaskBillingOnComplete` 的 `PerCallBilling` 判定在**第 0 档，早于 adaptor 钩子**（`service/task_polling.go:634-637`）——命中即 `return`，后面的 `AdjustBillingOnComplete` 与 token 重算**都不会执行**。

两条推论：

1. **按次计价的 provider 必须在提交前把全部计费维度估准**，没有第二次机会。veo 就是这么做的：`seconds` × `resolution` 在预扣时全部乘入。
2. **想用 `AdjustBillingOnComplete` 做完成后结算的 provider，绝不能配进 `ModelPrice`。** 另注意 `constant.TaskPricePatches` 是环境变量驱动的模型名列表（`constant/env.go:23`），把模型名加进去会产生同样效果——部署配置需留意。

**一个静默失败路径**（两份 provider SPEC 都会引用）：`RecalculateTaskQuotaByTokens`（`service/task_billing.go:271`）开头是

```go
modelRatio, hasRatioSetting, _ := ratio_setting.GetModelRatio(modelName)
if !hasRatioSetting || modelRatio <= 0 {
    return   // 静默返回，不重算、不报错
}
```

若按量计价的模型没有 `ModelRatio` 配置：预扣按 `GetModelRatio` 兜底值 `37.5/2` 扣一笔，完成后 `hasRatioSetting == false` 直接 return，**那笔错误的预扣永久保留且无任何日志**。不是不扣钱，是扣错钱且无声。

---

## 3. 变更 C：修复视频渠道内置模型列表为空

本地发现的缺口，上游亦未修（上游在插件化时以另一套构造绕过）。**本变更影响全部视频渠道，不属于任何单一 provider，故置于公共篇。**

### 3.1 缺陷链

1. `common/api_type.go` 的 `ChannelType2APIType` 未注册 `ChannelTypeKling`(50)、`ChannelTypeVidu`(52)、`ChannelTypeDoubaoVideo`(54)、`ChannelTypeSora`(55)，对这些渠道返回 `(APITypeOpenAI, false)`。
2. `controller/model.go:97` 在 `success == false` 时 `continue`，于是 `channelId2Models` 不含这些渠道。
3. `DashboardListModels`（`controller/model.go:325`）将该 map 作为 `/api/models` 响应返回。
4. 前端 `web/classic/src/helpers/api.js:424` 的 `getChannelModels(type)` 查不到 type 时返回 `[]`，无兜底。
5. **结果**：管理员在渠道编辑页选择「豆包视频」后模型下拉为空，模型名必须手工输入。

即梦（51）虽注册了 `APITypeJimeng`（因其图像走 `relay/channel/jimeng/`、视频走 `relay/channel/task/jimeng/` 的双适配器结构），但 `channelId2Models[51]` 取自图像适配器的 `ModelList`（仅 `jimeng_high_aes_general_v21_L`），其视频模型 `jimeng_vgfm_t2v_l20`（`relay/channel/task/jimeng/adaptor.go:263`）同样缺失。缺口是系统性的，覆盖全部纯视频渠道。

### 3.2 修复方案

在 `controller/model.go` 的 `init()` 中，于现有 `channelId2Models` 构造循环之后，补一轮基于 `relay.GetTaskAdaptor` 的填充。

**填充范围必须受限。** `GetTaskAdaptor`（`relay/relay_adaptor.go:138`）的 switch 中有多个渠道类型与同步 relay 渠道共用编号，对全部返回非 `nil` 的渠道无条件并集会污染主力渠道的模型下拉：

| 渠道 | 号 | 无条件并集会灌入 |
|---|---|---|
| `ChannelTypeOpenAI` | 1 | `sora-2`、`sora-2-pro`（与 Sora 共用 sora TaskAdaptor） |
| `ChannelTypeGemini` | 24 | `veo-3.0/3.1-*` |
| `ChannelTypeVertexAi` | 41 | `veo-3.0/3.1-*` |
| `ChannelTypeAli` | 17 | `wan*` / `wanx*` / `happyhorse-*` |
| `ChannelTypeMiniMax` | 35 | hailuo 视频模型 |
| `ChannelTypeVolcEngine` | 45 | 全部 seedance（与 DoubaoVideo 共用 doubao TaskAdaptor） |

这些渠道已通过 `ChannelType2APIType` 正常进入 `channelId2Models`，不在本变更范围。只填充因未注册 APIType 而完全缺键的纯视频渠道：50、52、54、55，外加需要图像+视频并集的即梦 51。

**判定行为**：仅当某渠道在 `ChannelType2APIType` 中未注册（`success == false`），或该渠道为即梦，才取其 TaskAdaptor 模型列表合并。这样清单由运行时行为推导，不是硬编码渠道号表，避免与 `GetTaskAdaptor` 两处漂移。

**不得修改 `common/api_type.go` 的 `ChannelType2APIType`**。该函数语义是「渠道 → 同步 relay APIType」；给视频渠道编造 APIType 会污染 `relay.GetAdaptor` 的分发语义，并让 `controller/model.go:35` 那个按 `APITypeDummy` 遍历的 `openAIModels` 构造循环把视频模型混入 `/v1/models` 同步模型列表。

对已有条目的渠道（即梦）取**并集并去重**，不得覆盖。本变更只填充 `channelId2Models`，**不得向 `openAIModels` 追加任何条目**。

注意 `controller/model.go` 当前**未 import `strconv`**（已有 `relay` 与 `samber/lo`），构造 `constant.TaskPlatform` 的十进制字符串需补该 import。

### 3.3 测试规格

新建 `controller/video_task_models_test.go`。另开新文件而非扩充既有 `controller/model_list_test.go`：后者是带 SQLite fixture 的 HTTP handler 测试（`setupModelListControllerTestDB`），本节测的是 `init()` 填充的包级 map，不需要 DB。

| 用例 | 预期 |
|---|---|
| `channelId2Models[54]` | 非空且含 `doubao-seedance-1-0-pro-250528` |
| `channelId2Models[55]` / `[50]` / `[52]` | 非空（Sora / Kling / Vidu） |
| `channelId2Models[51]` | 同时含 `jimeng_high_aes_general_v21_L` 与 `jimeng_vgfm_t2v_l20` |
| 各渠道列表内部 | 无重复模型名 |
| `channelId2Models[1]` / `[24]` / `[41]` / `[45]` / `[17]` | **不含** 对应视频模型（共用 TaskAdaptor 的主力渠道未被污染） |
| `openAIModels` | **不含** 视频任务模型（同步模型列表未被污染） |

最后两条是关键回归护栏：防止实现者对全部任务渠道无条件并集，以及防止未来有人改用 `ChannelType2APIType` 方案。这两组护栏在改动前后都必须为绿。

断言用"包含"而非"长度相等"，使 seedance SPEC 新增模型后本测试仍成立。

---

## 4. 变更 D：吸收上游视频链路加固提交

限定条件：位于上游插件化分水岭 `eb48396d5` 之前、不含 `web/` 改动、且作用于本仓库仍存在的 Go 路径。按依赖顺序：

| 序 | sha | 日期 | 内容 | 优先级 |
|---|---|---|---|---|
| 1 | `d0bd8aac7` | 07-06 | billing quantity 参数校验 + quota 计算加固 | 中 |
| 2 | `c9943d37a` | 07-06 | 将 quantity 校验与饱和转换扩展到其余路径 | 中（依赖 1） |
| 3 | `043720f9b` | 07-06 | 任务差额结算 quota + 阿里视频时长优化（#5923） | 中 |
| 4 | `df087b022` | 07-06 | HTTP 客户端与校验函数的 SSRF 防护，含 `controller/video_proxy.go` | **高** |
| 5 | `e0d515611` | 07-20 | suno 任务重复退款 CAS 状态更新修复（#6074） | 中 |
| 6 | `bc14c18f6` | 07-26 | task refund 逻辑重构，移除遗留处理 | 低（与 5 可能重叠，需顺序核对） |
| 7 | `d6b5ce99d` | 08-06 | 设置 `Request.GetBody` 使 HTTP/2 在上游流重置后可透明重试（#6249） | **高** |
| 8 | `0034b2491` | 10-24 | 任务超时放宽至 72 小时，仅动 `service/task_polling.go` | 中 |

序 4 与序 7 对视频这类长耗时上游请求价值最高。序 8 虽在 `eb48396d5` 之后，但只触及 `service/task_polling.go`，需逐个核对是否引用本仓库不存在的符号。

**明确排除**：`86ac0f774`（抽出 `relaykit/` 独立模块）与其依赖项 `ea4f02101`。大型重构，不属视频范围，单独评估。

**前置障碍**：本仓库 `origin` 指向 cnb.cool，无 github upstream remote，且本机 `github.com` 主站不可达（仅 `api.github.com` 通）。cherry-pick 前需确认取 patch 的可行路径；若无法 fetch，改为按 `api.github.com` 的 commit files 接口取 patch 手工应用，或跳过并声明。

---

## 5. 环境前置（阻塞全部三份 SPEC）

**本机当前无 Go 工具链**（`go` 命令不存在；`bun 1.4.4` / `node v22.23.4` 可用）。三份 SPEC 的全部自动化验收在当前环境**无法执行**。

开工前必须先装 Go 1.22+（按 `AGENTS.md` 技术栈要求），否则后端改动只能交付代码而无法履行「报告前先验证」约束。若环境问题无法解决，须在交付时显式声明「未编译、未测试」，不得默认通过。

数据库调试按 `CLAUDE.md` 约定：PG 部署在本机 docker，经 `docker ps` 定位容器后执行 SQL。

---

## 6. veo（Gemini / Vertex）现状 —— 本次无变更

经本地核实，veo **已完整接入且计费自洽**，不需要独立 SPEC：

| 项 | 现状 |
|---|---|
| 适配器 | `relay/channel/task/gemini/` 与 `task/vertex/` 双路径 |
| 模型 | `veo-3.0-generate-001`、`veo-3.0-fast-generate-001`、`veo-3.1-generate-preview`、`veo-3.1-fast-generate-preview`（两边一致）。另 `relay/channel/gemini/constant.go:29` 列了 `veo-2.0-generate-001`，但 task adaptor 的 `GetModelList` 未含 |
| 定价 | `defaultModelPrice` 已有 4 条：generate 各 `0.4`、fast 各 `0.15`（按次） |
| 计费实现 | `task/gemini/billing.go` 的 `VeoResolutionRatio` 按 Google 官方价推导 4K 倍率并写明依据（3.1-generate `$0.60/$0.40=1.5`、3.1-fast `$0.35/$0.15≈2.333`、3.0 不支持 4K 返回 1.0）；`EstimateBilling` 返回 `seconds` + `resolution` 两维度 |
| 计费自洽性 | 按次基价 × 两个倍率在 `relay_task.go:196` 预扣阶段乘入；`PerCallBilling` 跳过差额结算，对按次计价是正确行为 |
| 视频 URL | `controller/video_proxy_gemini.go` 专门处理 Gemini/Vertex 的 URL 提取 |
| 渠道 24/41 | 已注册 APIType，不受 § 3 缺口影响 |

### 6.1 上游 4 个 OPEN veo PR 的核实结论

4 个 PR 的 diff 与适用性已核实完毕：**全部无法 cherry-pick**（base 均在分水岭 `eb48396d5` 之后，核心改动落在 `plugins/tasks/{google,vertex-ai}/plugin.js`，本仓库无 `plugins/` 目录）。更关键的是——**其中 3 个修的 bug 在本仓库根本不存在**，因为 Go adaptor 当初就写对了。

| PR | 上游修什么 | 本仓库情况 | 判定 |
|---|---|---|---|
| #7311 | 插件发 `numberOfVideos`，Google 拒绝未知参数 → 提交必现 400。改为 `sampleCount` | `task/gemini/dto.go:20` 已是 `SampleCount int json:"sampleCount"`；`adaptor.go:100` `params.SampleCount = 1`；vertex `adaptor.go:174` 同 | **无需吸收**，bug 不存在 |
| #7428 | 插件用 `image.inlineData`，Google 返回 400 `inlineData isn't supported`。改为 `bytesBase64Encoded` | `task/gemini/image.go` 的三条路径（`ExtractMultipartImage`:49、`ParseImageInput`:72、`parseDataURI`:97）全部返回 `VeoImageInput{BytesBase64Encoded, MimeType}`；vertex 复用同一函数 | **无需吸收**，bug 不存在 |
| #7314 | Gemini REST 实际返回 `generatedSamples`（非 SDK 的 `generatedVideos`）→ 任务 SUCCESS 但取不到 URL、`/content` 410 | **部分存在，但用户不可见**，见 § 6.2 | **可选清理，低优先** |
| #7280 | 新增 Veo 3.1 GA/Lite 共 4 个模型；分辨率阶梯计费；fast 基准价 0.15→0.10 | 计费部分**不可用**，见 § 6.3 | **需大幅改造，不建议** |

四个 PR 均 `state=open`、零人类 review，唯一评论来自 coderabbit bot。`mergeable_state`：#7314/#7428/#7280 为 `dirty`（与 main 冲突），#7311 为 `unstable`（CI 未过）。`plugins/tasks/google/plugin.js` 在这些 PR 之后被 `99974a814`、`f196934ce`、`c59f6fd55` 连续重写（版本 1.0.2 → 1.2.0），典型的"被插件演进绕过 + 无人 review 放置过期"。

一个反讽的附带事实：**#7311 与 #7428 修的 bug 在上游 main 至今未修**——`plugins/tasks/google/plugin.js` 仍是 `numberOfVideos` 与 `inlineData`，而 `vertex-ai/plugin.js` 已用 `sampleCount` 与 `bytesBase64Encoded`，上游两个插件自相矛盾。本仓库的 Go 实现反而是对的。

### 6.2 `generatedSamples` 死字段（可选清理，不影响用户）

本地已核实：

- `relay/channel/task/gemini/dto.go:62-66` 的 `GenerateVideoResponse` **只有 `GeneratedVideos`（tag `generatedVideos`），没有 `generatedSamples`**
- 因此 `adaptor.go:237-241` 的 `if len(...GeneratedVideos) > 0 { ti.RemoteUrl = uri }` 永远匹配不上 Gemini REST 的实际响应，`ti.RemoteUrl` **恒为空**，是一段不可达代码

**但用户可见行为不受影响**，有三层兜底：

1. `service/task_polling.go` 落库用的是 `taskResult.Url`（Gemini adaptor 从不设置），`task.PrivateData.ResultURL` 一律是 `taskcommon.BuildProxyURL(task.TaskID)`，不走 `RemoteUrl`
2. 取视频时 `controller/video_proxy_gemini.go:20` 先走 `extractGeminiVideoURLFromTaskData(task)` → `extractGeminiVideoURLFromGeneratedSamples`（第 130-146 行，**读的正是 `generatedSamples`**），而 `task.Data` 存的是带 `generatedSamples` 的原始 operation
3. 即使 `task.Data` 为空走 `FetchTask`，还有 `extractGeminiVideoURLFromPayload(body)` 同样读 `generatedSamples` 兜住

所以这是"dto 字段名错 + 一段死代码"，不是功能缺陷。清理价值是消除死字段（在 `dto.go` 加 `GeneratedSamples` 并优先读取），**不紧急**。若要做，并入本篇 § 4 的加固提交批次即可，无需独立 SPEC。

### 6.3 #7280 的计费部分在本仓库不可用

该 PR 的计费依赖两样本仓库**没有**的东西（已本地核实）：

- `setting/billing_setting/builtin_billing.go` —— 本仓库 `setting/billing_setting/` **只有 `tiered_billing.go`**
- 表达式中的 `u("seconds")` / `u("resolution")` 函数 —— `pkg/billingexpr/compile.go` 的 `compileEnvPrototypeV1` 中**无 `u` 函数**（grep `"u"` 零命中）

其表达式形如 `u("resolution") == "4k" ? tier("4k", u("seconds") * 0.6) : tier("standard", u("seconds") * 0.4)`，在本仓库**连编译都过不了**。上游的 billingexpr 环境已与本仓库分叉（上游还有 `img_cr`、`cc12h`、`fixed()` 等本仓库没有的变量）。

该 PR 唯一可原样套用的是 `relay/channel/gemini/constant.go` 的 2 行模型注册（本仓库第 28-30 行与上游 main 逐字相同）。

**但上游自己也没采纳**：`plugins/tasks/google/plugin.js` @main 的 `meta.models` 仍是本仓库那 4 个模型，`model_ratio.go` @main 的 veo 价格仍是 `0.4 / 0.15 / 0.4 / 0.15`，与本仓库完全相同。上游 `builtin_billing.go` 现有条目为 gpt-image-2、gpt-6-astra、deepseek 系列，**无任何 veo 条目**。

另有 bot 指出的 Major 问题：该 PR 给 Gemini 侧（渠道 24，走 `generativelanguage.googleapis.com`）加了 `veo-3.1-*-001` 这类 **Vertex AI 专属 ID**，而 Gemini API 只认 `-preview`——模型清单本身就是错的。

### 6.4 一个真实的口径分歧（需用户决策）

本地核实 `relay/channel/task/gemini/billing.go:123-126`：

```go
func VeoResolutionRatio(modelName, resolution string) float64 {
    if resolution != "4k" {
        return 1.0
    }
    ...
}
```

即**本仓库只区分「4k / 非 4k」，1080p 与 720p 同价**，且 4K 倍率取自 Vertex 口径（3.1-generate `1.5` → $0.60/s、3.1-fast `2.333` → $0.35/s）。

而 #7280 按 ai.google.dev 口径认为 fast 应为 720p $0.10、1080p $0.12、4k $0.30——即**1080p 应与 720p 不同价，且 fast 基准价应从 0.15 降到 0.10**。

**这是官方价目口径分歧（Vertex AI 定价 vs Gemini API 定价），不是实现 bug。** 本仓库的渠道 24（Gemini）与 41（Vertex）共用同一套倍率表，而两家官方价目本身不同。是否按 provider 分别配价、以哪份为准，需用户决策。

另：上游 `plugins/tasks/vertex-ai/plugin.js` 的 usage 维度比本仓库多一个 `generate_audio`（有/无音频分档），本仓库 `EstimateBilling` 只返回 `seconds` + `resolution` 两维。同属口径问题，列入开放项。

### 6.5 结论

**veo 不需要独立 SPEC，本次不做变更。** 三项可选工作：

1. `generatedSamples` 死字段清理（§ 6.2）—— 低优先，可并入 § 4
2. veo 计费口径分歧（§ 6.4）—— 需用户先定以哪份官方价为准
3. `generate_audio` 计费维度（§ 6.4 末）—— 同上

三项都不阻塞 seedance 与 grok 两份 SPEC。

---

## 7. 实施顺序

§ 3（模型列表缺口）**必须先于两份 provider SPEC 的模型新增**——否则新模型在管理界面不可见，provider 侧改动的价值无法体现。

```
公共篇 § 5（Go 环境）     ← 阻塞全部
       ↓
公共篇 § 3（模型列表缺口） ← 两份 provider SPEC 的前提
       ↓
   ┌───┴───┐
seedance  grok        ← 二者无相互依赖，可并行
   └───┬───┘
       ↓
公共篇 § 4（加固提交，可选）
```

分支策略：§ 3 与 § 4 从 `main` 建 `feat/video-common-model-list`；两份 provider SPEC 各建自己的分支，从 § 3 合并后的 `main` 起。禁止直接在 `main` 上改。

---

## 8. 验收门槛

### 8.1 自动化

- `go build ./...` 通过
- `go test ./relay/... ./controller/... ./service/...` 全绿
- § 3.3 的全部测试通过，含两组护栏

### 8.2 人工

classic 主题管理界面新建「豆包视频」、Kling、Vidu、Sora 渠道，模型下拉均可直接拉出模型列表，无需手敲；同时确认 OpenAI、Gemini、Vertex、Ali、VolcEngine 五个主力渠道的模型下拉**未出现**视频模型。

前端验证需真实浏览器，按项目规则走 `agent-browser`，不得仅凭代码推断。

---

## 9. 风险

| 风险 | 影响 | 处置 |
|---|---|---|
| 无 Go 工具链 | 无法验证 | § 5，阻塞前置 |
| § 3 污染共用 TaskAdaptor 的主力渠道 | 管理员在主力渠道看到不该出现的视频模型 | 按「APIType 未注册」判定而非全量并集；§ 3.3 倒数第二条护栏 |
| § 3 污染 `/v1/models` | 客户端看到不可直接调用的视频模型 | § 3.3 最后一条护栏 |
| § 4 序 6 与序 5 退款逻辑重叠 | cherry-pick 冲突 | 严格按序，序 6 前重新评估是否仍需要 |
| 将来迁入插件系统 | 三份 SPEC 改动被覆盖 | 已知且接受，见 § 1.2 |

---

## 10. 开放项

1. **§ 4 的取舍**：8 个提交全取，或仅取高优先级的 `df087b022`（SSRF）与 `d6b5ce99d`（HTTP/2 重试）。建议后者，范围更可控。
2. **veo 计费口径**：Vertex AI 定价（本仓库现状，只分 4k/非 4k）vs Gemini API 定价（1080p 独立档、fast 基准 0.10）。渠道 24 与 41 共用同一套倍率表而两家官方价目不同，是否分别配价需用户决策。见 § 6.4。
3. **veo 的 `generate_audio` 计费维度**：上游 vertex-ai 插件有有/无音频分档，本仓库没有。见 § 6.4 末。
4. **veo `generatedSamples` 死字段清理**：见 § 6.2，低优先，可并入 § 4。
5. **其余 OPEN 的上游视频 PR**：#6576（video 代理重复 CORS 头）、#5381（ali 视频零值参数保留，与 Rule 6 直接相关）、#6174（Ali 分数 usage.duration）、#5831（expose video task billing usage）、#5805（video task upstream result parsing）等。若 Ali 万相或其他 provider 亦在商机范围内，需另开评估。
6. **seedream 图像模型**：上游 doubao 插件同文件带 6 个 `doubao-seedream-*` 图像模型，本仓库完全没有。属独立需求。
