# xAI Grok Imagine 视频模型接入技术规格

- **文档类型**：技术规格（SPEC）— provider 篇
- **日期**：2026-11-02
- **基线**：`main` @ `cd5f6f204`
- **Tier**：2（从零新增 provider，但有可吸收的同构 PR）
- **公共前提**：`2026-11-02-video-00-common-spec.md`（架构决策、三条计费口径、模型列表缺口、Go 环境前置）

> 本文只写 xAI / Grok Imagine 专属内容。架构为何不跟随上游插件化、计费三口径机制、`channelId2Models` 缺口、环境前置，见公共篇。

---

## 1. 诉求与现状

### 1.1 当前是"广告了但不能用"

`relay/channel/xai/constants.go:25-29` 登记了三个模型名：

```go
// image generation models
"grok-imagine-image-pro",
"grok-imagine-image",
"grok-2-image-1212",
// video generation model
"grok-imagine-video",
```

但全仓库检索确认：这三个 `grok-imagine-*` 模型名**只出现在 `constants.go` 一处**，没有任何处理逻辑。

- `relay/channel/task/` 下**无 xai/grok 目录**
- `relay/relay_adaptor.go` 的 `GetTaskAdaptor` **无 `ChannelTypeXai` 分支**
- `relay/channel/xai/adaptor.go` 中 grep `video` / `imagine` **零命中**；该适配器是纯透传（`GetRequestURL` 原样拼 URL + OpenAI 兼容格式）
- `setting/ratio_setting/model_ratio.go` **无任何 `grok-imagine*` 条目**（grok 只有 grok-2/3 系列文本模型）

**实际后果**：用户在界面上看得到 `grok-imagine-video`，一调用就走到 `relay/relay_task.go:154` 报 `invalid api platform: 48`——因为 `GetTaskAdaptor` 返回 `nil`。上游有两个 issue 报的正是这个：#6358 与 #7352（`grok-imagine-video is advertised but video routes fail with invalid_api_platform: 48`）。

### 1.2 有可吸收的同构 PR

**上游 PR #4217** `feat(task):task增加xAI渠道grok-imagine-video模型支持`（作者 faqwang，OPEN 未合并，7 文件 `+576 -1`，2026-04-13 创建）。

其 base 是 2026-04 的 main（`2b6f1dfefbe2`），**在插件化分水岭 `eb48396d5` 之前，与本仓库架构同构**。已逐项核实它依赖的本仓库符号全部存在且签名吻合：`taskcommon.BaseBilling`、`taskcommon.UnmarshalMetadata`、`ProgressQueued/InProgress/Complete`、`relaycommon.ValidateBasicTaskRequest`、`relaycommon.TaskSubmitReq`、`relaycommon.TaskInfo`、`dto.NewOpenAIVideo()`、`channel.DoTaskApiRequest`、`service.GetHttpClientWithProxy`、`channel.TaskAdaptor` 与 `OpenAIVideoConverter` 接口（`relay/channel/adapter.go:81`）、`constant.ChannelTypeXai = 48`。

两处注册改动的上下文也对得上：`relay/relay_adaptor.go:163-165`（`ChannelTypeMiniMax` 之后可无冲突插入）、`model/task.go:176-179`（现有 Gemini/Vertex 的 key 持久化判断）。

**未合并原因**：不是维护者否决。整个 PR 只有 coderabbit bot 的 1 条 walkthrough + 4 条 inline 评论，**零人类 review**。上游后续在 2026-08~10 把 task 体系换成 JS 插件、自己写了官方 `plugins/tasks/xai/plugin.js`（788 行，2026-10-07 由 Calcium-Ion 引入），这个 Go PR 被架构变更绕过了。

**上游官方插件不可 cherry-pick**（本仓库无插件 runtime），但它是协议与计费口径的权威参考，已存盘 `/tmp/xai_plugin.js`。

---

## 2. 官方协议（权威规格）

### 2.1 来源与可信度

`x.ai` / `docs.x.ai` / `api.x.ai` 在本机**不可达**（DNS 被污染：`docs.x.ai` 解析到 Facebook 的 IPv6 段；curl 超时；多个代理均不可用）。因此官方文档页**未能直接读取**。

改用的可验证替代路径，可信度等同官方：

| 来源 | 内容 | 版本 |
|---|---|---|
| PyPI `xai-sdk` 1.21.0 的 protobuf 定义（`.pyi`） | xAI 自己生成的服务端接口契约：`GenerateVideoRequest` 全 13 字段、`VideoResponse`、`GeneratedVideo`、`DeferredStatus` 枚举、`SamplingUsage` | 1.21.0 |
| npm `@ai-sdk/xai` 5.0.35 的 sourcemap | Vercel 官方适配器的 TS 源码，含**真实发往 `api.x.ai` 的 REST JSON 构造代码与响应 zod schema** | 5.0.35 |

下文标注 **[高]** 的项字段名直接取自上述代码，非推测。标注 **[中]** 的来自官方页面搜索摘要，**[低]** 来自第三方。

### 2.2 模型 ID [高]

`grok-imagine-video` **是真实的官方模型 ID**，本仓库登记的名字没错。

来源 `xai_sdk/types/model.py:51-53`：
```python
VideoGenerationModel: TypeAlias = Literal[
    "grok-imagine-video",
    "grok-imagine-video-1.5",
]
```
Vercel `@ai-sdk/xai` 的 `index.d.ts:61` 完全一致。

| 模型 ID | 能力 |
|---|---|
| `grok-imagine-video` | 基础版。支持 text/image/video 输入，**最高 720p，不支持 1080p** |
| `grok-imagine-video-1.5` | 支持 1080p、`last_frame`、`keyframes`、`reference_audios` |

**本仓库缺 `grok-imagine-video-1.5`**，PR #4217 的 `GetModelList()` 也只返回 `["grok-imagine-video"]`。

顺带核实图像模型：官方 SDK 为 `grok-imagine-image` / `grok-imagine-image-2.0` / `grok-imagine-image-quality`。本仓库登记的 **`grok-imagine-image-pro` 不在官方 SDK 的 Literal 列表里**（但出现在 Vercel 模型目录），官方性存疑。图像模型不在本 SPEC 范围，仅记录。

### 2.3 端点与鉴权 [高]

| 项 | 值 |
|---|---|
| Base URL | `https://api.x.ai/v1` |
| 提交生成 | `POST /v1/videos/generations` |
| 查询结果 | `GET /v1/videos/{request_id}` |
| 视频编辑 | `POST /v1/videos/edits` |
| 视频续写 | `POST /v1/videos/extensions` |
| 鉴权 | `Authorization: Bearer <XAI_API_KEY>` |
| Content-Type | `application/json` |

**异步，无同步模式。** 提交亚秒级返回 `request_id`，再轮询。

text-to-video 与 image-to-video **不区分端点**：同一个 `POST /v1/videos/generations`、同一个模型，只给 `prompt` 是文生，额外给 `image` 则该图作为**首帧**。

### 2.4 请求字段表 [高]

字段名来自官方 SDK protobuf + Vercel SDK 实际构造的 JSON body，两者完全吻合。

| 字段 | 类型 | 必填 | 取值 / 说明 |
|---|---|---|---|
| `model` | string | 是 | `grok-imagine-video` / `grok-imagine-video-1.5` |
| `prompt` | string | 是 | 过长返回 `invalid_argument` |
| `image` | `{url}` | 否 | 首帧图。`url` 可为公网 URL 或 `data:image/jpeg;base64,...`。也可用 `{file_id}`（与 `image` 互斥） |
| `duration` | int | 否 | 秒，1–15 |
| `resolution` | string | 否 | `480p` / `720p` / `1080p`（**1080p 仅 1.5**） |
| `aspect_ratio` | string | 否 | `1:1` `16:9` `9:16` `4:3` `3:4` `3:2` `2:3` |
| `generate_audio` | bool | 否 | 默认 **true** |
| `reference_images` | `[{url}]` | 否 | 参考图（R2V），**最多 7 个**。R2V 模式**最高 720p** |
| `reference_audios` | `[{voice_id}]` | 否 | 预置音色，**最多 3 个**。**仅 1.5** |
| `last_frame` | `{url}` | 否 | 钉死末帧。**仅 1.5** |
| `keyframes` | `[{image:{url}, timestamp_s}]` | 否 | **最多 4 个**，`0 < timestamp_s < duration`。**仅 1.5** |
| `video` | `{url}` 或 `{file_id}` | 否 | 源视频，用于 edits / extensions |
| `storage_options` | object | 否 | 持久化到 Files API。**见 § 2.8 安全约束** |
| `user` | string | 否 | 终端用户标识 |

枚举权威列表（`xai_sdk/proto/v6/video_pb2.pyi`）：
```
VideoAspectRatio: 1_1, 16_9, 9_16, 4_3, 3_4, 3_2, 2_3
VideoResolution:  480P, 720P, 1080P
```

**官方明确不支持的三个字段**（Vercel SDK 对这三者主动抛警告）：

| 字段 | 警告原文 |
|---|---|
| `fps` | `xAI video models do not support custom FPS.` |
| `seed` | `xAI video models do not support seed.` |
| `n` | `xAI video models do not support generating multiple videos per call. Only 1 video will be generated.` |

即**一次请求固定只出一个视频，无法指定 seed，无法指定帧率**——这是适配器设计的硬约束。

**模式限制**：
- edits：不支持 `duration` / `aspect_ratio` / `resolution` / `generate_audio` / `keyframes`
- extensions：不支持 `aspect_ratio` / `resolution` / `generate_audio` / `keyframes`；`duration` 为**延长段**长度 1–10 秒（默认 6），不是总长

### 2.5 提交响应 [高]

```json
{ "request_id": "d97415a1-5796-b7ec-379f-4e6819e08fdf" }
```

Vercel SDK 的 schema 只有这一个字段，缺失则抛错。

### 2.6 轮询响应 [高]

```json
{
  "status": "done",
  "progress": 100,
  "model": "grok-imagine-video",
  "video": {
    "url": "https://.../video.mp4",
    "duration": 8,
    "respect_moderation": true,
    "file_output": { "file_id": "...", "public_url": "...", "expires_at": 0 }
  },
  "usage": { "cost_in_usd_ticks": 400000000 },
  "error": { "code": "...", "message": "..." }
}
```

| 字段 | 语义 |
|---|---|
| `video.url` | MP4 **临时 URL**，官方要求尽快转存。**具体有效期未查到** |
| `video.duration` | **实际**生成秒数，结算应以此为准而非请求的 `duration` |
| `video.respect_moderation` | `false` 表示被内容审核拦截，此时 URL 不可用。官方 SDK 的处理是直接抛 `"Video did not respect moderation rules; URL is not available."` |
| `progress` | 0–100 整数 |
| `usage.cost_in_usd_ticks` | 本次实际花费，见 § 2.7 |

### 2.7 状态枚举 [高]

protobuf `DeferredStatus`（`proto/v6/deferred_pb2.pyi`）：`INVALID_DEFERRED_STATUS, DONE, EXPIRED, PENDING, FAILED`。REST JSON 中为小写字符串。

| status | 处理 |
|---|---|
| `pending` | 继续轮询 |
| `done` | 取 `video.url` |
| `failed` | 读 `error.message` / `error.code` |
| `expired` | 当错误处理 |

**两个关键细节**：

1. 第三方 apidog 博客称状态是 `processing`，而官方 protobuf 与 Vercel SDK 都是 `pending`。**以 `pending` 为准**。
2. Vercel SDK 做了兜底：`status == null && video?.url` 存在也视为完成——**说明实际响应中 `status` 有可能缺失**。适配器必须照抄这个兜底。这与上游 PR #5927 的发现互证：xAI 刚提交时响应完全没有 `status` 字段，sora adaptor 曾因此误判为 FAILURE。

### 2.8 错误格式与安全约束 [高]

xAI 返回三种之一（union，来自 `@ai-sdk/xai` `src/xai-error.ts`）：

```json
{ "error": { "message": "...", "type": "...", "param": null, "code": "..." } }
{ "code": "...", "error": "..." }
{ "error": "speed must be between 0.7 and 1.5" }
```

`code` 可能是 string 或 number。适配器需兼容三种。任务级失败不走 HTTP 错误码，而是在轮询响应里给 `status: "failed"` + `error`。

**安全约束**：上游官方插件**明确拒绝客户端传入的 `storage_options`**，因为该字段会在网关自己的 xAI 账号里产生存储计费。本 SPEC 沿用该拒绝策略。

**Webhook**：官方请求体 13 个字段中无任何 callback/webhook 字段，Vercel SDK 也只实现轮询。倾向判断**不支持**，只能轮询。[中]

**轮询参数** [高]：官方 SDK 默认 `DEFAULT_VIDEO_POLL_INTERVAL = 1 秒`、`DEFAULT_VIDEO_TIMEOUT = 10 分钟`。

**限流**：两个第三方来源冲突（10 req/s vs 60 req/min），**并发上限未查到**，以 console 实际配额为准。[低]

### 2.9 计费口径 —— 第三类 [中-高]

**按输出视频秒数 × 分辨率分档**，既不是按次（sora/veo），也不是按 token（seedance）。这是公共篇 § 2 三条口径之外的第三类。

官方头条价 [中]：`grok-imagine-video` **$0.050/秒**、`grok-imagine-video-1.5` **$0.080/秒**。这两个数字实际是各模型 **480p 的单价（价格下限）**。

分辨率分档表 [低-中]（picassoia 与 wavespeed 两个独立第三方给出同一组数字，交叉吻合；且 1.5 的 480p=$0.08 与官方头条价精确吻合，为分档表提供间接支撑）：

| 模型 | 480p | 720p | 1080p |
|---|---|---|---|
| `grok-imagine-video` | $0.05/s | $0.07/s | 不支持 |
| `grok-imagine-video-1.5` | $0.08/s | $0.14/s | $0.25/s |

**但本 SPEC 不依赖这张表**（见 § 3.3）。

**决定性事实：响应直接返回实际花费** [高]。`usage.cost_in_usd_ticks` 是整数 tick 单位，换算 `1 USD = 1,000,000,000 ticks` [低，apidog 实测标注：`500000000` ticks = $0.50，另一处 mock `400000000` = $0.40，自洽]。配合 `video.duration` 的实际秒数，**不必靠网关自己按分辨率猜价**。

这比 sora/veo 的按次固定价好得多：按次固定价会在"请求 15 秒 1080p"与"请求 1 秒 480p"之间产生 **75 倍计费误差**（$3.75 vs $0.05）。

---

## 3. 目标与非目标

### 3.1 目标

1. 新增 `relay/channel/task/xai/` 适配器，使 `grok-imagine-video` 可实际转发（消除 `invalid_api_platform: 48`）。
2. 补齐 `grok-imagine-video-1.5`。
3. 建立按秒 × 分辨率的计费，并优先采用上游返回的实际花费结算。
4. 修掉 PR #4217 的 6 个缺陷（§ 4.2）。

### 3.2 非目标

- **不实现 `/v1/videos/edits` 与 `/v1/videos/extensions`**。二者需要路由层新增端点、源视频输入处理、以及"读 MP4 文件头确定输出分辨率"（上游插件的做法，因为 xAI 对 edit/extension 既不在请求也不在响应里报告分辨率）。属独立增量，列入开放项。
- 不实现 `storage_options`（明确拒绝客户端传入，见 § 2.8）。
- 不实现 Files API（`file_id` 输入形式）。
- 不含 `grok-imagine-image*` 图像模型。
- 不改前端。

### 3.3 一个方案选择：按实际花费结算优于按分辨率猜价

xAI 在轮询响应里给 `usage.cost_in_usd_ticks`（实际花费）与 `video.duration`（实际秒数）。本仓库的 `TaskAdaptor` 接口恰好有对应的钩子：`AdjustBillingOnComplete(task, taskResult) int`（`relay/channel/adapter.go:55-60`），返回正数即触发差额结算。

**方案：预扣按「请求秒数 × 分辨率倍率」估算，完成时用 `cost_in_usd_ticks` 换算出的真实额度覆盖。**

优点：
- 不依赖 § 2.9 那张**低可信度**的第三方分档表做最终结算——它只用于预扣估算，误差由差额结算消除
- 自动跟随 xAI 调价
- 自动正确处理"实际秒数 ≠ 请求秒数"
- 自动正确处理 `respect_moderation == false` 时 xAI 仍收费的情况（见 § 4.2 缺陷 6）

**两个前提**：

1. 定价**必须配进 `defaultModelRatio`（按量口径），不能配 `defaultModelPrice`（按次）**——否则 `PerCallBilling` 会在第 0 档拦截，`AdjustBillingOnComplete` 永不执行。已核实，机制见 § 4.4。
2. `cost_in_usd_ticks` 的 tick 换算率是 **[低]** 可信度（第三方实测标注）。§ 7.2 的人工验收第 2 项必须实测校准；若实测不符，退回纯按分辨率估算并在 CHANGELOG 声明。

---

## 4. 变更清单

### 4.1 变更 G：新增 xai task adaptor

**基础**：吸收 PR #4217 的 5 个新文件结构，但**不照抄**——必须修掉 § 4.2 的全部缺陷并按 § 2 的官方协议校正。

| 文件 | 内容 | PR #4217 对应 |
|---|---|---|
| `relay/channel/task/xai/adaptor.go` | `TaskAdaptor` 全部接口实现 | 283 行，需改 |
| `relay/channel/task/xai/dto.go` | 请求/响应 DTO | 42 行，需改（见缺陷 1、2） |
| `relay/channel/task/xai/helpers.go` | 时长/宽高比/分辨率解析 | 113 行，需改（见缺陷 4） |
| `relay/channel/task/xai/image.go` | multipart 图片输入 → data URI | 89 行，需改（见缺陷 3） |
| `relay/channel/task/xai/adaptor_test.go` | 测试 | 44 行，**全部重写**（见缺陷 5） |

**两处注册改动**（PR #4217 的改法可直接沿用）：

1. `relay/relay_adaptor.go` 的 `GetTaskAdaptor`：在 `ChannelTypeMiniMax` 分支之后加
   ```go
   case constant.ChannelTypeXai:
       return &taskxai.TaskAdaptor{}
   ```
2. `model/task.go` 的 `InitTask`（现第 176-179 行）：在现有 Gemini/VertexAi 判断中加 `|| relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeXai`，以持久化 `privateData.Key` 供异步轮询使用。

**渠道号沿用 48**（`ChannelTypeXai`），与上游官方插件的 `channelTypes:[48]` 一致，用户无需建两个 xAI 渠道。

注意这使 48 成为**双适配器共用渠道**（同步文本走 `APITypeXai`，视频走 TaskAdaptor），与 Gemini(24)/VolcEngine(45) 同构。公共篇 § 3.2 的「APIType 未注册才填充」判定规则已覆盖该情形——48 已注册 APIType，故 `channelId2Models[48]` 走原有路径，**不会**被灌入视频模型。这意味着：**`grok-imagine-video` 会出现在 48 的模型下拉里（因为它在 `relay/channel/xai/constants.go` 的 `ModelList` 中，经同步适配器路径进入），无需额外改动。**

### 4.2 PR #4217 的 6 个缺陷（必须全修）

前 5 个由 coderabbit bot 指出并经本地核实，第 6 个由 § 2 的官方协议核实新发现。

| # | 缺陷 | 核实情况 | 修法 |
|---|---|---|---|
| 1 | 🔴 **nil 解引用 panic**：`helpers.go` 的 `ExtractMultipartImageURL` 无条件执行 `info.Action = constant.TaskActionGenerate`，而 `EstimateBilling` 调它时传 `nil` | 已核实 patch 第 552 行确为无保护赋值 | 加 `info != nil` 保护，或把 action 设置移出该函数 |
| 2 | 🔴 **发送官方不支持的 `seed` 字段**：PR 的 `VideoGenerationRequest` 含 `Seed *int json:"seed,omitempty"` | 已核实 patch 第 355 行；而 § 2.4 确认官方对 `seed` 主动抛警告「do not support seed」 | **删除该字段**。同理不得有 `fps`、`n` |
| 3 | 图片计费与请求形状不符：`BuildRequestBody` 只发 1 张图，计费按 `len(req.Images)+1` 算；且代码里 `0.02` 实际是 $0.002，与 PR 自述 $0.02 差 10 倍 | bot 指出 | 按 § 3.3 改为以 `cost_in_usd_ticks` 结算后，该硬编码计费整体移除 |
| 4 | **480p 档永远命中不到**：`SizeToResolution("854x480")` 返回 `720p`（判定逻辑为 `maxDim>=1920 → 1080p` 否则 `720p`） | bot 指出 | 改为按**短边**选档（上游插件的做法），并对数距离选最近 aspect ratio |
| 5 | **自带测试是坏的**：两个用例都断言 `ratios["seconds"]`，但 `EstimateBilling` 返回的键是 `"total_units"` | bot 指出 | 测试全部重写，见 § 6 |
| 6 | **`respect_moderation` 声明了但从未使用**：PR 的 `statusResponse` 有 `RespectModeration *bool` 字段，但全文件再无引用；`default` 分支留空注释，`status` 缺失时状态为空 | **本地核实**：grep `RespectModeration` 在 patch 中仅命中 DTO 声明一处 | 见 § 4.3 |

另：PR 的 `Duration int json:"duration,omitempty"` 用非指针标量，**违反 AGENTS.md 的上游请求 DTO 规则**（显式 0 会被静默丢弃）。改为 `*int`。

### 4.3 变更 H：审核拦截与状态缺失两条特殊路径

这两条是 PR #4217 完全没处理、而官方协议与上游插件都明确的路径。

#### H1. `respect_moderation == false`

官方语义：HTTP 200、`status` 为 `done`、但 `video.url` 不可用。**xAI 照样收费**（上游插件注释称 "Usage Guidelines Violation Fee"）。

**处置**：不能当成功（拿不到 URL），也不能当失败后退款（xAI 已收费）。按上游插件的做法——**记为已收费的终态**，标注 moderated，不触发退款。具体落到本仓库：`ParseTaskResult` 返回失败状态但在 `Reason` 中明确标注审核拦截，且 `AdjustBillingOnComplete` 仍按 `cost_in_usd_ticks` 结算（不返回 0、不退款）。

#### H2. `status` 字段缺失

官方实际响应中 `status` 可能缺失（§ 2.7）。**兜底规则**：`status` 为空但 `video.url` 非空 → 视为完成。

这条有双重证据：Vercel 官方 SDK 实现了该兜底；上游 PR #5927（closed）记录的三条根因之一正是"xAI 刚提交时响应完全没有 `status` 字段，被 sora 逻辑误判为 FAILURE"。

PR #4217 的 `default` 分支是空注释（不设置任何状态），会让任务卡在无状态——**必须替换为上述兜底**。

### 4.4 变更 I：定价

`setting/ratio_setting/model_ratio.go` 对 `grok-imagine*` **无任何条目**，上游 main 与 PR #4217 **也都没补**。

#### 定价表归属：必须用 `ModelRatio`（按量），不能用 `ModelPrice`（按次）

**已核实（`service/task_polling.go:633-650`）**：`settleTaskBillingOnComplete` 的 `PerCallBilling` 判定在**第 0 档，早于 adaptor 钩子**：

```go
// 0. 按次计费的任务不做差额结算
if bc := task.PrivateData.BillingContext; bc != nil && bc.PerCallBilling {
    return   // 直接 return，后面的 AdjustBillingOnComplete 根本不会被调用
}
// 1. 优先让 adaptor 决定最终额度
if actualQuota := adaptor.AdjustBillingOnComplete(task, taskResult); actualQuota > 0 { ... }
```

而 `PerCallBilling` 的赋值（`controller/relay.go:640`）是：

```go
PerCallBilling: common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
```

`UsePrice` 为真**正是"命中了 `ModelPrice`"**（`relay/helper` 的 `ModelPriceHelperPerCall` 中 `usePrice = success`）。

**结论：把 grok 配进 `defaultModelPrice` 会直接废掉 § 3.3 的按实际花费结算方案**——`AdjustBillingOnComplete` 永远不会被调用。这也解释了 veo 为什么必须在提交前把 `seconds` × `resolution` 估准：它走按次口径，没有第二次机会。

因此定价**必须进 `defaultModelRatio`**（按量口径）：

1. **预扣**：走 `ModelPriceHelperPerCall` 的按量分支，`quota = ratio/2 × QuotaPerUnit × 分组倍率`，再乘 `EstimateBilling` 返回的 `{"seconds": N, "resolution": ratio}`（`relay_task.go:196`）。
2. **最终结算**：`PerCallBilling` 为假 → 进入第 1 档 → `AdjustBillingOnComplete` 用 `usage.cost_in_usd_ticks` 换算真实额度覆盖。

`defaultModelRatio` 的量纲是 `1 ratio = $0.002/1K tokens = $2/1M tokens`，是 token 口径——而 grok 按秒计价，不存在 token。所以这里的 ratio 只是**预扣估算的刻度**，取"$每秒 / 2"使 `ratio × QuotaPerUnit` 对应到美元：

| 模型 | 480p 单价 | ratio（= 单价/2） |
|---|---|---|
| `grok-imagine-video` | $0.05/秒 | 0.025 |
| `grok-imagine-video-1.5` | $0.08/秒 | 0.040 |

分辨率倍率由代码表给出，经 `EstimateBilling` 作为 OtherRatio 乘入：

| 模型 | 480p | 720p | 1080p |
|---|---|---|---|
| `grok-imagine-video` | 1.0 | 1.4（`0.07/0.05`） | 不支持 |
| `grok-imagine-video-1.5` | 1.0 | 1.75（`0.14/0.08`） | 3.125（`0.25/0.08`） |

**注意预扣只扣一半**（按量分支的 `ratio/2`），差额由 `AdjustBillingOnComplete` 补齐——这正是按量口径的设计意图，与 seedance 一致。

**另需确认**：`constant.TaskPricePatches` 是环境变量驱动的模型名列表（`constant/env.go:23`）。部署时**不得**把 `grok-imagine-video*` 加入该列表，否则同样会触发 `PerCallBilling`。这条写入部署文档。

---

## 5. 实施顺序

**前置**：公共篇 § 5（Go 环境）已完成。公共篇 § 3 对本 SPEC **非强制**（48 已注册 APIType，模型列表走原有路径），但建议先完成以保持与 seedance 篇一致。

| 步 | 内容 |
|---|---|
| 1 | 变更 G：adaptor 骨架 + 两处注册，仅文生视频，修缺陷 1/2/4 |
| 2 | 变更 H：审核拦截与状态缺失两条路径 |
| 3 | 变更 G 续：图生视频（`image` 首帧），修缺陷 3 |
| 4 | 变更 I：定价 + `AdjustBillingOnComplete` |
| 5 | 补 `grok-imagine-video-1.5` 及其独占字段（1080p、`last_frame`、`keyframes`、`reference_audios`） |

分支 `feat/video-grok-imagine`。步 1 完成即可消除 `invalid_api_platform: 48`，是最小可交付单元。

---

## 6. 测试规格

遵循 `AGENTS.md`：确定性表格测试、`require` 前置、`assert` 值校验。PR #4217 自带的测试**全部废弃重写**（它们断言了不存在的 map 键）。

### 6.1 `relay/channel/task/xai/helpers_test.go`（新建）

| 用例 | 预期 |
|---|---|
| `SizeToResolution("854x480")` | `480p`（缺陷 4 的回归护栏，PR 原实现返回 `720p`） |
| `SizeToResolution("1280x720")` | `720p` |
| `SizeToResolution("1920x1080")` | `1080p` |
| `SizeToResolution("480x854")`（竖屏） | `480p`（按短边判定，不受方向影响） |
| 时长解析优先级 | metadata.duration > `req.Duration` > `req.Seconds` > 默认 |
| 时长超范围 | `duration=20` 时按官方上限 15 处理或报错（择一并固定） |
| 宽高比 | 仅产出 § 2.4 的 7 个官方枚举值之一 |

### 6.2 `relay/channel/task/xai/adaptor_test.go`（新建）

**请求构造**：

| 用例 | 预期 |
|---|---|
| 纯文生 | body 含 `model`/`prompt`，**不含** `seed`、`fps`、`n`（缺陷 2 的回归护栏） |
| 图生（`image`） | body 含 `image.url`，形式为公网 URL 或 `data:` URI |
| 客户端传入 `storage_options` | 被丢弃，不出现在上游 body 中（§ 2.8 安全约束） |
| `duration` 显式传 0 | DTO 为 `*int` 非 nil，不被 `omitempty` 丢弃（AGENTS.md 规则） |
| 1080p + `grok-imagine-video`（基础版不支持） | 拒绝或降级（择一并固定），不静默发出 |

**状态解析**（`ParseTaskResult` 表格测试）：

| 输入 status | video.url | respect_moderation | 预期 |
|---|---|---|---|
| `pending` | — | — | `TaskStatusQueued` 或 `InProgress` |
| `done` | 有 | `true` | `TaskStatusSuccess`，`Url` 为该值 |
| `done` | 无 | `false` | **失败态 + Reason 标注审核拦截**（变更 H1） |
| `failed` | — | — | `TaskStatusFailure`，`Reason` 取 `error.message` |
| `expired` | — | — | `TaskStatusFailure` |
| **缺失**（空串） | **有** | `true` | **`TaskStatusSuccess`**（变更 H2 兜底，关键护栏） |
| 缺失 | 无 | — | 非成功态，不得留空状态 |

**错误体兼容**（§ 2.8 三种 union 各一例）：三种形式都能提取出可读的错误信息。

**panic 回归护栏**（缺陷 1）：`EstimateBilling` 传入含 multipart `input_reference` 的 context 时**不 panic**。这条必须有——它是 PR 原实现的崩溃点。

### 6.3 定价测试（`setting/ratio_setting/model_ratio_test.go` 扩充）

| 用例 | 预期 |
|---|---|
| `GetModelRatio("grok-imagine-video")` | `ok == true`，值 `0.025` |
| `GetModelRatio("grok-imagine-video-1.5")` | `ok == true`，值 `0.040` |
| **`GetModelPrice("grok-imagine-video")`** | **`ok == false`** —— 关键护栏：确认没被误配进按次表，否则 `PerCallBilling` 会拦掉差额结算（§ 4.4） |
| 分辨率倍率表 | 按 § 4.4 表，含 480p=1.0 的基准档 |
| `cost_in_usd_ticks` 换算 | 给定 `400000000` ticks 得 $0.40 对应的额度（换算率待 § 7.2 实测校准） |

第三条护栏不可省略——它是本 SPEC 最容易被实现者搞错的一处（sora 和 veo 都在按次表里，照抄是自然动作）。

---

## 7. 验收门槛

### 7.1 自动化

- `go build ./...` 通过
- `go test ./relay/... ./controller/... ./service/... ./setting/...` 全绿
- § 6 全部测试通过，含三个关键护栏（无 `seed` 字段、`status` 缺失兜底、`EstimateBilling` 不 panic）

**覆盖边界**：这些测试验证请求构造、状态解析、错误兼容、定价换算。模型 ID 与协议字段已对官方 SDK 核实。**仍未验证的是**：tick 换算率、`video.url` 有效期、实际默认值（`duration`/`resolution`/`aspect_ratio` 在 protobuf 中是 proto3 标量，默认落在 `UNSPECIFIED` 由服务端决定，第三方称 6 秒/480p/16:9 仅 [低] 可信度）。这些只能由 7.2 覆盖。

### 7.2 人工（真实 xAI key，不可省略）

1. 发起一次最小请求（1 秒 480p 文生），核对：任务创建成功、返回 `request_id`、轮询到 `done`、拿到 `video.url`、classic 任务日志可预览视频。**这是消除 `invalid_api_platform: 48` 的证据。**
2. **实测校准 tick 换算率**：读该次响应的 `usage.cost_in_usd_ticks`，与 xAI console 的实际计费对照，确认 `1 USD = 1e9 ticks`。**若不符，§ 3.3 的方案需退回纯按分辨率估算并在 CHANGELOG 声明。**
3. 实测 `duration` / `resolution` / `aspect_ratio` 的**服务端默认值**（均不传时上游实际产出什么），校正 § 2.4 的 [低] 可信度条目。
4. 实测 `video.url` 的有效期（§ 2.6 未查到）。
5. 图生视频（`image` 首帧）走通。
6. `/v1/models` 核对 `grok-imagine-image-pro` 是否为有效官方 ID（§ 2.2 存疑项）。
7. 若能触发审核拦截，核对 `respect_moderation == false` 时的实际响应形态与计费（变更 H1）。

前端验证需真实浏览器，按项目规则走 `agent-browser`。

**若无可用的真实 xAI key**：须声明"人工验收未执行"，且明确声明 tick 换算率、服务端默认值、URL 有效期三项**未经验证**，不得宣称功能可用。

---

## 8. 风险

| 风险 | 影响 | 处置 |
|---|---|---|
| 无 Go 工具链 | 无法验证 | 公共篇 § 5，阻塞前置 |
| **定价误配进 `ModelPrice`（按次）** | **`PerCallBilling` 在第 0 档拦截，`AdjustBillingOnComplete` 永不执行，按实际花费结算方案失效；所有时长/分辨率同价** | **已核实机制（§ 4.4）：必须配 `ModelRatio`；§ 6.3 第三条护栏断言 `GetModelPrice` 查不到** |
| 部署时把 grok 加入 `TaskPricePatches` 环境变量 | 同上，同样触发 `PerCallBilling` | § 4.4 末段，写入部署文档 |
| tick 换算率为 [低] 可信度 | 结算金额整体偏差 | 7.2 第 2 项实测校准；不符则退回按分辨率估算 |
| 分辨率分档价为 [低-中] 可信度 | 预扣估算偏差 | § 3.3 方案下仅影响预扣，由差额结算消除 |
| 官方文档本机不可达 | 协议只能从官方 SDK/Vercel SDK 反推 | 字段名直接取自官方生成的 protobuf 与官方适配器源码，可信度等同文档；[低] 项已逐一标注并交由 7.2 实测 |
| 照抄 PR #4217 | panic、发非法 `seed` 字段、480p 永不命中、审核路径与状态缺失未处理 | § 4.2 六个缺陷逐条修 + § 6 三个回归护栏 |
| `respect_moderation` 误退款 | xAI 已收费而平台退款，净亏 | 变更 H1 |
| 服务端默认值未知 | 用户不传参时行为与预期不符 | 7.2 第 3 项实测 |

---

## 9. 开放项

1. **是否实现 edits / extensions**：需路由层新增两个端点、源视频输入、以及"读 MP4 文件头确定输出分辨率"（xAI 对这两个模式既不在请求也不在响应里报告分辨率，上游插件用 `utils.fetch` + HTTP Range 分块读）。工作量约 400-600 行。
2. **`grok-imagine-image*` 图像模型**：三个已登记的图像模型同样无实现。另 `grok-imagine-image-pro` 的官方性存疑（§ 2.2）。
3. **Files API（`file_id` 输入）**：官方支持 `{file_id}` 形式的图片/视频输入，本次不实现。
4. **Batch API**：官方支持批量提交（仅 us-east-1 / us-west-2），本次不涉及。
5. **上游 issue #7251** 讨论支持 Grok Imagine Video 异步任务，维护者当时的回复是"没有测试密钥"。若本次实现完成且验收通过，可考虑回馈上游（但上游已插件化，需改写为 plugin.js）。
