# xAI Grok Imagine 视频渠道配置指南

本文面向在测试/生产环境配置 `grok-imagine-video` 系列模型的运维人员。

云雾独立报价请使用 `grok-imagine-video1.5-lite`，配置见
[云雾 Grok Lite 独立配置](yunwu-grok-lite.md)。该别名使用独立表达式，不采用本文的原始 ticks 结算规则。

- **渠道类型**：48（界面显示为 `xAI`）
- **协议**：xAI 原生异步视频接口，**不是** OpenAI `/v1/videos` 那套
- **计费口径**：按量（`ModelRatio`）+ 完成后按上游实际花费结算

---

## 1. 协议说明

### 1.1 上游接口

适配器实现在 `relay/channel/task/xai/`，与上游的交互只有两个端点：

| 动作 | 方法与路径 | 说明 |
|---|---|---|
| 提交生成 | `POST {base_url}/v1/videos/generations` | 亚秒级返回，只给任务 ID |
| 查询结果 | `GET {base_url}/v1/videos/{request_id}` | 轮询用 |

鉴权与内容类型：

```
Authorization: Bearer <你的 xAI API Key>
Content-Type: application/json
```

**全异步，没有同步模式。** 提交后拿 `request_id`，由网关的轮询器查状态。

文生视频与图生视频**不区分端点**：同一个模型、同一个路径，只给 `prompt` 是文生，额外给 `image` 则该图作为首帧。

### 1.2 提交响应

官方只返回一个字段：

```json
{ "request_id": "d97415a1-5796-b7ec-379f-4e6819e08fdf" }
```

缺这个字段即视为提交失败。

### 1.3 轮询响应

```json
{
  "status": "done",
  "progress": 100,
  "model": "grok-imagine-video",
  "video": {
    "url": "https://.../video.mp4",
    "duration": 8,
    "respect_moderation": true
  },
  "usage": { "cost_in_usd_ticks": 400000000 }
}
```

状态枚举：`pending` / `done` / `failed` / `expired`。

两个容易被忽略的点：

- **`status` 可能完全缺失**。适配器有兜底：`status` 为空但 `video.url` 非空即视为完成；两者都没有则按"进行中"继续轮询，绝不会留空状态（留空会被轮询器误判为失败并全额退款）。
- **`respect_moderation: false` 表示内容审核拦截**。此时拿不到可用 URL，但 **xAI 照样收费**。处置见 § 5.2。

### 1.4 与 OpenAI 视频协议的区别

这一点容易配错。同一个网关里的几个视频渠道协议各不相同：

| 渠道 | 类型号 | 上游协议 |
|---|---|---|
| xAI Grok Imagine | 48 | `POST /v1/videos/generations` + `GET /v1/videos/{id}`（本文） |
| Sora | 55 | `POST /v1/videos` + `GET /v1/videos/{id}`（OpenAI 风格） |
| Gemini veo | 24 | `:predictLongRunning` + operations 轮询（Google 原生） |
| Vertex veo | 41 | 同上 |

**客户端侧则统一**：不管后端是哪个渠道，调用方都用网关的 `POST /v1/videos`，协议转换由适配器完成。

---

## 2. 渠道配置步骤

### 2.1 新建渠道

管理后台 → 渠道 → 添加渠道：

| 字段 | 填写 |
|---|---|
| 类型 | `xAI` |
| 名称 | 自定，如 `xai-video` |
| 代理地址 / Base URL | 留空走默认 `https://api.x.ai`；用中转站则填其地址 |
| 密钥 | xAI API Key（或中转站的 key） |
| 模型 | 见下节 |
| 分组 | 按需 |

### 2.2 ⚠️ 模型要手敲两个

**这是配置时最容易卡住的地方。** 渠道 48 的模型下拉来自 xAI **同步**适配器的模型清单（`relay/channel/xai/constants.go`），里面只登记了 `grok-imagine-video` 一个视频模型。另两个视频模型**不在下拉里，必须手工输入**：

```
grok-imagine-video
grok-imagine-video-1.5
grok-imagine-video-1.5-lite
```

前者可以从下拉选，后两个敲进去即可 —— 视频适配器（`relay/channel/task/xai/constants.go`）三个都支持，下拉缺失只是界面层面的清单差异，不影响实际转发。

### 2.3 模型名对不上时用模型重定向

若上游（尤其是中转站）用的是别的 ID，在渠道的「模型重定向」里映射。例如某中转站只认 `-1.5-preview`：

```json
{
  "grok-imagine-video-1.5": "grok-imagine-video-1.5-preview"
}
```

映射方向是「网关模型名 → 上游模型名」。**计费按映射前的名字算**（即 `grok-imagine-video-1.5` 的 ratio），发往上游的是映射后的名字，两者互不干扰。

### 2.4 验证渠道可用

**不要用渠道列表的「测试」按钮** —— 它发的是 chat completions 请求，而这三个是视频模型，必然失败（实测返回 `503 The model service is temporarily unavailable`）。这不代表渠道配错了。

正确的验证方式是发一个最小的真实请求：

```bash
curl -X POST http://<你的网关>/v1/videos \
  -H "Authorization: Bearer sk-<你的令牌>" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "grok-imagine-video",
    "prompt": "a cat walking on grass",
    "metadata": { "duration": 1, "resolution": "480p" }
  }'
```

返回 `task_id` 即提交成功。完整的三步调用：

```bash
# 1) 提交，拿 task_id
curl -s -X POST http://<网关>/v1/videos \
  -H "Authorization: Bearer sk-<令牌>" -H "Content-Type: application/json" \
  -d '{"model":"grok-imagine-video","prompt":"a cat walking on grass",
       "metadata":{"duration":1,"resolution":"480p"}}'

# 2) 轮询状态，直到 status 为 SUCCESS / FAILURE
#    两条路径等效，第一条是 OpenAI 兼容格式（需要 PR #138 修复）
curl -s http://<网关>/v1/videos/<task_id> \
  -H "Authorization: Bearer sk-<令牌>"
# 或用网关原生格式（一直可用）：
# curl -s http://<网关>/v1/video/generations/<task_id> -H "Authorization: Bearer sk-<令牌>"

# 3) 取视频内容（返回 video/mp4 字节流）
curl -s http://<网关>/v1/videos/<task_id>/content \
  -H "Authorization: Bearer sk-<令牌>" -o out.mp4
```

> **关于 OpenAI 兼容路径 `/v1/videos/{id}`**：该路径此前会返回 `501 not_implemented:48`，
> 导致 OpenAI SDK 客户端无法轮询 grok 任务。修复已在 PR #138 提交，合入主干前请用
> `/v1/video/generations/{id}` 路径（两者返回的 JSON 结构略有差异，前者更接近
> OpenAI 规范）。

第 3 步走网关的视频代理，客户端拿到的是**网关地址**而不是上游的临时 URL —— 上游 URL 有有效期且会暴露真实 provider，网关代理把这两个问题都兜住了。该端点同时接受令牌鉴权与后台会话鉴权，所以管理界面的任务日志里能直接预览。

---

## 3. 定价配置

### 3.1 🔴 必须配 `ModelRatio`，不能配 `ModelPrice`

**这条配错会让计费完全失效，而且不报错。**

grok 的方案是「预扣按请求参数估算，完成后用上游回报的实际花费覆盖」。而网关的差额结算有个前置判定：

```
命中 ModelPrice（按次表） ⇒ 任务被打上 PerCallBilling 标记
                        ⇒ 差额结算在第 0 档直接 return
                        ⇒ 按实际花费结算的逻辑永不执行
```

后果是不管生成 1 秒还是 15 秒、480p 还是 1080p，**都收同一个价**。

所以定价必须填在「系统设置 → 分组与模型定价设置」的**模型倍率**（`ModelRatio`）里，不要填进**模型固定价格**（`ModelPrice`）。

注意 `sora-2` 与 `veo-*` 确实在固定价格表里 —— 那是因为它们走按次口径、在提交前就把全部计费维度估准了，没有第二次机会。照抄它们的配法会踩坑。

另外：**不要把 `grok-imagine-video*` 加入 `TaskPricePatches` 环境变量**，那会触发同样的 `PerCallBilling`。

### 3.2 内置默认值

这三条已内置在 `defaultModelRatio`，全新部署无需手工配置：

| 模型 | ratio | 对应单价（480p 基准档） |
|---|---|---|
| `grok-imagine-video` | `0.025` | $0.05/秒 |
| `grok-imagine-video-1.5` | `0.040` | $0.08/秒 |
| `grok-imagine-video-1.5-lite` | `0.010` | $0.02/秒 |

换算关系是「$每秒 ÷ 2」—— `ModelRatio` 的表头口径是 token 计费（`1 ratio = $2/1M tokens`），而 grok 按秒计价不存在 token，所以这里的 ratio 只是预扣估算的刻度。

若上游有折扣，按同样的换算改这三个值即可。

### 3.3 分辨率倍率（代码内置，无需配置）

| 模型 | 480p | 720p | 1080p |
|---|---|---|---|
| `grok-imagine-video` | 1.0 | 1.4 | 不支持（降级为 720p） |
| `grok-imagine-video-1.5` | 1.0 | 1.75 | 3.125 |
| `grok-imagine-video-1.5-lite` | 1.0 | 1.5 | 不支持（降级为 720p） |

这张表在 `relay/channel/task/xai/billing.go`，作为附加倍率乘进预扣。最终金额由实际花费覆盖，所以这张表只影响预扣准确度。

---

## 4. 客户端请求参数

客户端调网关的 `POST /v1/videos`。参数有两种传法，**都支持**。

### 4.1 推荐：放 `metadata`

```json
{
  "model": "grok-imagine-video",
  "prompt": "a cat walking on grass",
  "metadata": {
    "duration": 5,
    "resolution": "720p",
    "aspect_ratio": "16:9"
  }
}
```

### 4.2 也支持：顶层通用字段

```json
{
  "model": "grok-imagine-video",
  "prompt": "a cat walking on grass",
  "seconds": "5",
  "size": "1280x720"
}
```

`size` 会按**短边**推导分辨率档（`1280x720` → 720p，`854x480` → 480p，竖屏 `480x854` 同样是 480p），并按长宽比推导出最接近的官方 `aspect_ratio`。

### 4.3 参数表

| 参数 | 位置 | 取值 | 说明 |
|---|---|---|---|
| `model` | 顶层 | 三个模型 ID 之一 | 必填 |
| `prompt` | 顶层 | 文本 | 必填，过长会被上游拒 |
| `duration` | `metadata` 或顶层 | 1–15 秒 | 超 15 自动截断，不报错 |
| `seconds` | 顶层 | 字符串数字 | `duration` 的回退来源 |
| `resolution` | `metadata` | `480p` / `720p` / `1080p` | 缺省 480p |
| `size` | 顶层 | 如 `1280x720` | `resolution` 未指定时据此推导 |
| `aspect_ratio` | `metadata` | `1:1` `16:9` `9:16` `4:3` `3:4` `3:2` `2:3` | 缺省从 `size` 推导，再缺省 `16:9` |
| `image` / `images` | 顶层 | URL 或 `data:` URI | 作为**首帧**，图生视频。不影响分辨率上限 |
| `generate_audio` | `metadata` | 布尔 | 上游默认 true |
| `reference_images` | `metadata` | `[{url}]`，最多 7 个 | **参考图**（R2V 模式），此时分辨率上限 720p |

`image`（首帧）与 `reference_images`（参考图）是两回事，别混用：前者放顶层、钉死视频第一帧；后者放 `metadata`、作为风格/内容参考，且一旦非空就会把分辨率压到 720p（含 `-1.5`）。

`duration` 的取值优先级是 `metadata.duration` > 顶层 `duration` > 顶层 `seconds`。

图生视频的两种写法都支持（`image` 收单个字符串、`images` 收数组，后者只取第一个）：

```json
{
  "model": "grok-imagine-video",
  "prompt": "gentle camera pan",
  "image": "https://example.com/first-frame.png",
  "metadata": { "duration": 1, "resolution": "480p" }
}
```

`url` 可以是公网地址或 `data:image/png;base64,...` 形式。注意公网地址要求 **xAI 的服务器**能访问到 —— 实测中维基百科的图片会被拒（`image_download_error`），内网地址同理不可用；不确定时用 data URI 更稳。

### 4.4 仅 1.5 系列支持的参数

这三个放 `metadata`，由 `grok-imagine-video-1.5` 与 `grok-imagine-video-1.5-lite`
支持，**基础版 `grok-imagine-video` 的请求中会被自动丢弃**（发给上游会被拒）：

| 参数 | 格式 | 上限 |
|---|---|---|
| `last_frame` | `{url}` | — |
| `keyframes` | `[{image:{url}, timestamp_s}]` | 最多 4 个，`0 < timestamp_s < duration` |
| `reference_audios` | `[{voice_id}]` | 最多 3 个 |

超限一律截断，不报错。`timestamp_s` 越界的条目被丢弃。

> `-1.5-lite` 对这三个参数的支持是按「属于 1.5 系列」推定的，**未经实测确认**。
> 若上游对 lite 版拒绝这些字段，请反馈，适配器需要收窄判定。

### 4.5 会被丢弃的参数

传了不会报错，但不会发给上游：

| 参数 | 原因 |
|---|---|
| `seed` | xAI 官方明确不支持（SDK 会主动告警） |
| `fps` | 同上，不支持自定义帧率 |
| `n` | 同上，一次请求固定只出一个视频 |
| `storage_options` | **刻意拒绝** —— 该字段会在网关自己的 xAI 账号里产生存储计费 |

---

## 5. 行为说明

### 5.1 1080p 自动降级

`grok-imagine-video` 与 `grok-imagine-video-1.5-lite` 官方最高 720p。客户端请求 1080p 时**降级为 720p** 发往上游并按 720p 计费，不报错 —— 让用户拿到视频优于拿到 400。

R2V 模式（`reference_images` 非空）即便用 `-1.5` 也最高 720p，同样降级。

### 5.2 内容审核拦截的处置

`respect_moderation: false` 时，任务在平台记为**成功但无可用视频**，计费按上游实际花费、**不退款**。

这个处置看起来反直觉，原因是网关的失败分支会无条件全额退款，而 xAI 对被拦截的内容照样收费 —— 记为失败会导致平台净亏。用户侧表现为任务成功但取视频时拿不到内容，任务的失败原因里会标注 `moderation`。

该形态**尚未在真实请求中复现过**（未能触发到审核拦截），如果线上遇到实际形态与此不符，请反馈。

### 5.3 轮询与计费日志

每个任务会产生两条消费日志：

| 日志内容 | 含义 |
|---|---|
| `操作 textGenerate, 计算参数：seconds: N / resolution: N` | 提交时的预扣（按量口径只扣一半） |
| `adaptor计费调整` | 完成时按上游 `usage.cost_in_usd_ticks` 结算的补扣 |

两条相加即最终扣费。若只看到第一条，说明差额结算没执行 —— 优先检查 § 3.1 的定价表归属。

---

## 6. 计费实测对照表

下表是真实请求实测值，可用于核对配置是否正确。换算率 `1 USD = 1e10 ticks`。

| 模型 | 请求 | 预扣 | 最终扣费 |
|---|---|---|---|
| `grok-imagine-video` | 1s 480p | $0.0125 | **$0.050** |
| `grok-imagine-video` | 1s 720p | $0.0175 | **$0.070** |
| `grok-imagine-video` | 6s 480p | $0.0750 | **$0.300** |
| `grok-imagine-video-1.5` | 1s 480p | $0.0200 | **$0.080** |
| `grok-imagine-video-1.5-lite` | 1s 480p | $0.0050 | **$0.020** |
| `grok-imagine-video-1.5-lite` | 1s 720p | $0.0075 | **$0.030** |

最终扣费与官方头条价（480p $0.05 / $0.08 / $0.02，720p 对应乘分辨率倍率）吻合到分位。

图片输入会额外产生约 $0.002（实测 1 秒 480p 带首帧图为 $0.052），按实际花费结算自动涵盖，无需单独配置。

---

## 7. 配置核对清单

配完照着过一遍：

- [ ] 渠道类型选的是 `xAI`（48），不是 Sora（55）
- [ ] Base URL：用官方留空或填 `https://api.x.ai`；用中转站填其地址（不带 `/v1` 后缀）
- [ ] 模型列表里有三个，`-1.5` 与 `-1.5-lite` 是**手敲**进去的（下拉里没有）
- [ ] 上游模型 ID 与网关不一致时，已配模型重定向
- [ ] 「分组与模型定价设置」里三个模型在**模型倍率**（`ModelRatio`）中，**不在**模型固定价格（`ModelPrice`）中
- [ ] `TaskPricePatches` 环境变量里**没有** `grok-imagine-video*`
- [ ] 发过一次真实的最小请求，拿到了 `task_id` 并轮询到 `SUCCESS`
- [ ] `GET /v1/videos/{task_id}/content` 能取到 MP4
- [ ] 消费日志里能看到**两条**记录：预扣（「计算参数」）+ 补扣（「adaptor计费调整」）
- [ ] 最终扣费与 § 6 的对照表一致

最后两条是判断计费是否真的生效的关键 —— 只有预扣没有补扣，说明定价表配错了。

---

## 8. 排查

| 现象 | 原因与处置 |
|---|---|
| 渠道「测试」按钮报 503 / 模型不可用 | 预期行为，测试按钮只能测对话模型，见 § 2.4 |
| `invalid api platform: 48` | 网关版本过旧，未包含 xai 视频适配器 |
| 模型下拉里没有 `-1.5` / `-1.5-lite` | 预期行为，手敲即可，见 § 2.2 |
| `model_not_found` / `No available channel` | 上游不认这个模型 ID，用模型重定向映射，见 § 2.3 |
| 不管多长多大都收同一个价 | 定价配进了 `ModelPrice`，见 § 3.1 |
| 只有预扣日志、没有「adaptor计费调整」 | 同上；或检查模型名是否被加进 `TaskPricePatches` |
| 任务卡住不终结 | 检查上游 `status` 字段；适配器有兜底，正常不该出现 |
| 任务成功但取不到视频 | 可能是审核拦截，查失败原因里有无 `moderation`，见 § 5.2 |
| `resolution is required` | 某些中转站要求显式传 `resolution`，补上即可 |

---

## 9. 未验证事项

以下几项**尚未经真实请求确认**，配置时留意：

- `grok-imagine-video-1.5` 的 1080p 与 3.125 倍率（实测用的中转站对 1080p 有本地校验拦截）
- 审核拦截的实际响应形态（见 § 5.2）
- `video.url` 的官方有效期（官方要求尽快转存；网关已通过代理 URL 兜住，客户端拿到的是网关地址）
- `duration` 的服务端默认值（未指定时预扣按 6 秒估算，偏差由差额结算消除）
- `/v1/videos/edits` 与 `/v1/videos/extensions` 两个端点**未实现**
