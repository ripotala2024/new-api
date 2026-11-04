# 豆包 seedance 视频模型技术规格

- **文档类型**：技术规格（SPEC）— provider 篇
- **日期**：2026-11-02
- **基线**：`main` @ `cd5f6f204`
- **Tier**：2
- **公共前提**：`2026-11-02-video-00-common-spec.md`（架构决策、三条计费口径、模型列表缺口、Go 环境前置）

> 本文只写 doubao / seedance 专属内容。架构为何不跟随上游插件化、计费三口径机制、`channelId2Models` 缺口、加固提交清单、环境前置，全部见公共篇，不在此重复。

---

## 1. 诉求与现状

让平台兼容 seedance 及各类视频模型，优先采用已存在、可直接吸收的上游 PR。

**seedance 后端已接入**，不是从零开始：

| 项 | 现状 | 位置 |
|---|---|---|
| 模型 | 6 个（1.0 pro、1.0 lite t2v/i2v、1.5 pro、2.0、2.0-fast） | `relay/channel/task/doubao/constants.go:5` |
| 计费分档 | 分辨率档（480p/720p 基准、1080p、4k）× 是否含视频输入 | 同上 `videoPriceTable` |
| 适配器注册 | `ChannelTypeDoubaoVideo`(54) 与 `ChannelTypeVolcEngine`(45) 共用 | `relay/relay_adaptor.go:157` |
| 老版 UI | 「豆包视频」渠道选项（54）、视频预览弹窗 | `web/classic/src/constants/channel.constants.js:173` |

缺的是：两个新模型、基准价、`duration` 字段、`resolution` 缺省口径。

---

## 2. 目标与非目标

### 2.1 目标

1. 补齐 seedance 2.5 与 2.0-mini，含正确的分辨率/视频输入计费分档。
2. 补齐 seedance 基准价（`ModelRatio`），使计费实际生效。
3. 修复 `duration` 请求字段被忽略的缺陷。
4. 固定 `resolution` 缺省时的计费口径，使其成为显式契约。

**"可正常转发且正确计费"的完整条件**：目标 1-3 全部完成，公共篇 § 3 已落地，且通过 § 6.2 的真实渠道端到端验收。仅完成目标 1 时倍率分档正确但基准价缺失，计费不生效（机制见公共篇 § 2 的静默失败路径）。

### 2.2 非目标

- 不实现官方的含视频输入最低 token 用量下限（见 § 3.5.3，列入开放项）
- 不实现 1.5-pro 的有声/无声分档（同上）
- 不含 seedream 图像模型
- 不改前端视频生成交互界面（playground 当前无视频入口）
- 无数据库迁移：全部改动为内存常量与请求转换逻辑

---

## 3. 变更清单

### 3.1 变更 A：补齐 seedance 2.5 / 2.0-mini

**来源**：上游 PR #6916 `feat: 支持 Seedance 2.5 / 2.0 mini 视频模型（含 1080p 价格分档）`，状态 OPEN（创建 2026-08-18，base=main，2 文件 `+13 -0`），从未合并——上游改由 #7076 插件化一并引入这两个模型。

**适用性已核实**：该 PR 的 diff 上下文行（`ModelList` 的 6 个 seedance 条目、`videoPriceTable` 结构、`GetVideoInputRatio` 注释）与本仓库 `relay/channel/task/doubao/constants.go` 当前内容逐字一致，可直接 apply 而不产生冲突。

#### A1. `relay/channel/task/doubao/constants.go`

`ModelList` 追加两项：

```go
"doubao-seedance-2-0-mini-260615",
"doubao-seedance-2-5-260628",
```

`videoPriceTable` 追加两个条目（单位：元/百万 token）：

```go
"doubao-seedance-2-0-mini-260615": {
    {hasVideo: false}: 23.0,
    {hasVideo: true}:  14.0,
},
"doubao-seedance-2-5-260628": {
    {hasVideo: false}:                70.0,
    {hasVideo: true}:                 42.0,
    {is1080p: true, hasVideo: false}: 77.0,
    {is1080p: true, hasVideo: true}:  46.0,
},
```

**不要"补全"缺失的分档组合**：mini 不配 1080p/4k（官方仅支持 480p/720p），2.5 不配 4k（官方仅支持至 1080p）。`GetVideoInputRatio` 现有语义是未配置组合回退基准倍率 `1.0`（上游自行报错），不是返回 `0` 或 panic。该行为沿用不改，§ 5.1 的两个回退用例钉死它。

#### A2. `relay/channel/task/doubao/adaptor.go`

`requestPayload` 结构追加字段，位置在 `Ratio string` 与 `Duration *dto.IntValue` 之间：

```go
OutputFormat string `json:"output_format,omitempty"`
```

该字段为可选字符串，零值与缺省语义等价，用非指针 `string` + `omitempty`，符合 AGENTS.md 对上游请求 DTO 的要求。

### 3.2 官方单价核实结果

来源：火山方舟「模型价格」文档 `https://www.volcengine.com/docs/82379/1544106`（可抓取镜像 `https://ai.volcengine.com/docs/ark-aihub/2646927?lang=zh`，页面更新 2026-08-21）与「模型列表」文档 `https://www.volcengine.com/docs/82379/1330310`。

**PR #6916 的 16 个单价格子与官方刊例价 16/16 完全一致**，变更 A 的价格表无需修正。

**2.0 的 4k 单价（26.0）确实低于 720p（46.0），这是官方真实定价，不得"修正"。** 方舟按 token 计费，token 用量 ≈ `(输入视频时长 + 输出视频时长) × 输出宽 × 输出高 × 帧率 / 1024`。4k 像素面积是 1080p 的 4 倍，用量约 4 倍，故把单价压到 1080p 的约一半，使单条视频总价约翻倍而非翻 4 倍。按官方「价格示例」（5 秒 16:9、无视频输入）反算，720p / 1080p / 4k 三档分别为 4.97 / 12.39 / 25.27 元/条，与官方公布值吻合到分位。**按「分辨率档 × 是否含视频输入」取不同单价是正确建模。**

**分档边界同获官方确认**：2.5 支持 480p/720p/1080p **无 4k**；2.0 支持至 4k；2.0-fast 与 mini **仅 480p/720p**。与变更 A 的价格表一致。

**模型 ID 存在性**：`doubao-seedance-2-0-mini-260615` 与 `doubao-seedance-2-5-260628` 在官方模型列表与价格表中**逐字存在**，变更 A 可安全新增。

官方列表中确认存在的全部 seedance ID（7 个）：`1-0-pro-250528`、`1-0-pro-fast-251015`、`1-5-pro-251215`（标注「即将下线」）、`2-0-260128`、`2-0-fast-260128`、`2-0-mini-260615`、`2-5-260628`。注意 `doubao-seedance-1-0-pro-fast-251015`（4.20 元/百万 token）本仓库没有，属可选新增，不在本 SPEC 范围。

### 3.3 变更 B：修复 `duration` 字段被忽略

**来源**：上游 PR #6665 `fix(doubao): honor the documented duration field for video tasks`，状态 OPEN（创建 2026-08-05，2 文件 `+57 -1`）。

**缺陷**：`relay/common/relay_info.go:695` 定义了 `Duration int` + `json:"duration,omitempty"`，但 `relay/channel/task/doubao/adaptor.go:296` 仅读取 `req.Seconds`：

```go
if sec, _ := strconv.Atoi(req.Seconds); sec > 0 {
    r.Duration = lo.ToPtr(dto.IntValue(sec))
}
```

客户端按文档传 `duration` 时该值被静默丢弃，上游收到的时长为空而回退默认值。

**修复**：改为优先 `Duration`、回退 `Seconds`。行为：先取 `req.Duration`；若 `<= 0` 则改用 `strconv.Atoi(req.Seconds)` 的结果；最终值 `> 0` 才赋给 `r.Duration`，否则保持 `nil`。`strconv.Atoi` 的 error 按现有写法忽略（解析失败得 `0`，落入"保持未设置"分支）。

注意 `TaskSubmitReq.Duration` 是非指针 `int`，客户端不传即为 `0`——实现若写成 `if req.Duration != 0` 或漏掉 `<= 0` 判断，`seconds` 回退路径会失效。

### 3.4 变更 E：补齐 seedance 基准价（计费生效的决定条件）

**缺陷**：`setting/ratio_setting/model_ratio.go` 的内置 `defaultModelRatio`（按量计费表）**无任何 seedance 条目**。

seedance 上游返回 `usage.completion_tokens`（`ParseTaskResult`，`adaptor.go:332-333`），走按量口径。基准价缺失的后果见公共篇 § 2 的静默失败路径：预扣按兜底值 `37.5/2` 扣一笔，完成后 `hasRatioSetting == false` 直接 return，**错误的预扣永久保留且无日志**。

**不要照 `sora-2`(0.3) / `veo-3.0-generate-001`(0.4) 的样子配。** 它们在 `defaultModelPrice`（`model_ratio.go:268` 起，**按次固定价**，美元/次），与 seedance 的 token 计费口径不同。配错表会让 seedance 被打上 `PerCallBilling` 标记、跳过差额结算——不管生成 4 秒还是 30 秒、480p 还是 1080p 都收同一个价。

**量纲换算**：表头口径为 `1 === $0.002 / 1K tokens`，即 `1 ratio = $2/1M tokens`；`USD2RMB = 7.3`。

```
ratio = 元每百万token / 7.3 / 2
```

**待补的基准价**（480p/720p 档、不含视频输入，即 `videoPriceTable` 零值键对应的基准）：

| 模型 | 官方刊例价（元/百万 token） | ratio |
|---|---|---|
| `doubao-seedance-2-5-260628` | 70.00 | 4.7945 |
| `doubao-seedance-2-0-260128` | 46.00 | 3.1507 |
| `doubao-seedance-2-0-fast-260128` | 37.00 | 2.5342 |
| `doubao-seedance-2-0-mini-260615` | 23.00 | 1.5753 |
| `doubao-seedance-1-5-pro-251215` | 8.00（无声） | 0.5479 |
| `doubao-seedance-1-0-pro-250528` | 15.00 | 1.0274 |

代码中保留原始单价作行尾注释（如 `// ￥70/1M tokens`），便于日后比对官方调价。

**两个 lite 模型不配基准价**，原因见 § 3.5.1。

### 3.5 官方核实带出的三个新发现

#### 3.5.1 两个 lite 模型已被官方关停

`doubao-seedance-1-0-lite-t2v` 与 `-i2v` 当前在本仓库 `ModelList` 中，但：

- 不在官方现行模型列表，也不在现行价格表（官方文档全文检索 `lite` / `t2v` / `i2v` 命中为 0）
- 出现在「模型下线公告 2025」（`https://www.volcengine.com/docs/ark/model-deprecation-announcement-2025`），官方 ID 为 `doubao-Seedance-1.0-lite-i2v-250428` / `-t2v-250428`，**处置动作为"关停"**，替换模型指向 `doubao-Seedance-1.0-pro-250528`
- 本仓库 `ModelList` 的写法**不带 `-250428` 日期后缀**，与官方 ID 不一致

**影响**：这两个模型已不可用，且无法配置基准价。变更 E 只补 6 个可用模型。

**决策项**：是否从 `ModelList` 移除。移除使 `ModelList` 长度 8→6，影响变更 A 的测试断言；保留则管理界面列出不可用模型。本 SPEC 默认**保留并在 CHANGELOG 标注已关停**（避免与"不删除既有能力"的保守原则冲突），是否移除由用户决定。

#### 3.5.2 变更 F：`resolution` 缺省时的计费口径

**缺陷**：`EstimateBilling`（`relay/channel/task/doubao/adaptor.go:138-149`）从 `req.Metadata["resolution"]` 取输出分辨率。客户端未传时取到空串，`GetVideoInputRatio` 按零值键匹配到 480p/720p 基准档，倍率为 `1.0` 而返回 `nil`（不附加 OtherRatio）。

而 doubao adaptor 嵌入 `taskcommon.BaseBilling`，其 `AdjustBillingOnSubmit` 返回 `nil`（`relay/channel/task/taskcommon/helpers.go:89-90`），adaptor **未覆写**。因此倍率只在提交前按客户端请求估算一次，**上游实际使用的分辨率不会回修计费**。

**后果**：客户端不传 `resolution`、而上游按模型默认值实际产出 1080p 时，平台按基准档收费，少收 `77/70` 或 `46/42` 的差额。该路径在 seedance 2.5（唯一有 1080p 分档且差价显著的新模型）上影响最大。

**处置**：本变更**不改计费行为**（改为按最高档预扣会对正常请求过度收费，属产品决策）。只做两件事：

1. 补测试固定当前口径——`resolution` 为空时倍率为基准档，且该缺省**不影响** `hasVideo` 判定（两个维度独立）
2. 在 CHANGELOG 与部署文档中记录该已知口径差，列入开放项

#### 3.5.3 官方额外计费维度（本次不实现，仅记录）

1. **含视频输入存在最低 token 用量下限**（仅 2.0 系列与 2.5）：估算用量低于下限时按下限计价，下限与分辨率、宽高比、输出时长相关，官方以飞书多维表提供。**这是网关预扣费的潜在偏差点**——本仓库 `EstimateBilling` 不实现该下限，含视频输入的短视频请求可能预扣不足。
2. **1.5-pro 按有声/无声分档**（16.00 vs 8.00，2 倍差价），而非按分辨率分档。本仓库 `videoPriceTable` 无 1.5-pro 条目，该差价当前未被建模——这个模型现在就在 `ModelList` 里，计费是偏的。
3. **Draft 样片模式折算系数**：仅 1.5-pro 支持（无声 0.7 / 有声 0.6）；2.5 的 Draft 含两步任务、每步独立计费。本仓库 `requestPayload` 已有 `Draft` 字段但未实现折算。
4. **失败不计费**：仅对成功生成的视频计费。
5. **离线（批量）推理双价**：1.x 离线为在线价 50%；2.0 系列与 2.5 暂不支持离线。本仓库不涉及。
6. **版权 IP 生成按秒另计费**，叠加在 token 费用之上，仅体验中心、仅 2.0/2.5 支持。本仓库不涉及。

---

## 4. 实施顺序

**前置**：公共篇 § 5（Go 环境）、公共篇 § 3（模型列表缺口）均已完成。后者是本 SPEC 新增模型在管理界面可见的前提。

| 步 | 内容 | 文件 |
|---|---|---|
| 1 | 变更 A：seedance 2.5 / mini | `relay/channel/task/doubao/{constants.go,adaptor.go}` |
| 2 | 变更 E：基准价 | `setting/ratio_setting/model_ratio.go` |
| 3 | 变更 B：duration 修复 | `relay/channel/task/doubao/adaptor.go` |
| 4 | 变更 F：`resolution` 缺省口径 | 仅测试与文档 |

分支 `feat/video-seedance-2x`，从公共篇 § 3 合并后的 `main` 起，PR 合回。

---

## 5. 测试规格

遵循 `AGENTS.md`：确定性表格测试、显式输入与精确预期、`require` 用于前置与致命断言、`assert` 用于值校验、禁止手写断言辅助函数。

### 5.1 `relay/channel/task/doubao/constants_test.go`（新建）

`GetVideoInputRatio` 的计费不变量：

| 模型 | resolution | hasVideo | 预期倍率 | 预期 ok |
|---|---|---|---|---|
| `doubao-seedance-2-5-260628` | `""`（基准） | false | `1.0` | true |
| `doubao-seedance-2-5-260628` | `720p` | true | `42.0/70.0` | true |
| `doubao-seedance-2-5-260628` | `1080p` | false | `77.0/70.0` | true |
| `doubao-seedance-2-5-260628` | `1080p` | true | `46.0/70.0` | true |
| `doubao-seedance-2-5-260628` | `4k` | false | `1.0`（未配置回退基准） | true |
| `doubao-seedance-2-0-mini-260615` | `""` | false | `1.0` | true |
| `doubao-seedance-2-0-mini-260615` | `""` | true | `14.0/23.0` | true |
| `doubao-seedance-2-0-mini-260615` | `1080p` | false | `1.0`（未配置回退） | true |
| 未知模型 | 任意 | 任意 | `0` | **false** |

另覆盖：
- `resolution` 大小写与空白容错（`" 1080P "` 应与 `1080p` 等价，`GetVideoInputRatio` 已做 `ToLower`+`TrimSpace`）
- **变更 F 的缺省口径**：`("doubao-seedance-2-5-260628", "", true)` → `42.0/70.0`，固定"缺省不影响 `hasVideo` 判定"这个易误解的边界
- `ModelList` 含 `doubao-seedance-2-5-260628` 与 `doubao-seedance-2-0-mini-260615`

### 5.2 `relay/channel/task/doubao/adaptor_test.go`（新建，取自上游 PR #6665 并扩充边界）

| 用例 | 输入 | 预期 |
|---|---|---|
| 同时存在时优先 duration | `Duration: 7, Seconds: "10"` | `payload.Duration == 7` |
| duration 缺省时回退 seconds | `Duration: 0, Seconds: "7"` | `payload.Duration == 7` |
| duration 为负时回退 seconds | `Duration: -1, Seconds: "7"` | `payload.Duration == 7` |
| 两者皆空 | 均未设置 | `payload.Duration == nil` |
| seconds 非数字且 duration 缺省 | `Seconds: "abc"` | `payload.Duration == nil` |

测试与被测函数同包（`doubao`），可调用未导出方法 `convertToRequestPayload`。

### 5.3 `setting/ratio_setting/model_ratio_test.go`（新建或扩充）

| 用例 | 预期 |
|---|---|
| `GetModelRatio` 对 6 个可用 seedance 模型 | `ok == true`，比率等于 § 3.4 表中 ratio（容差 `1e-4`） |
| `GetModelRatio` 对两个 lite 模型 | `ok == false`（已关停，不应配置） |
| `GetModelRatio("doubao-seedance-9-9-not-exist")` | `ok == false`，返回兜底 `37.5` |

后两条是护栏，确认测试在检测真实条目而非恒真，改动前后都应为绿。注意它们断言 `ok == false` 依赖 `operation_setting.SelfUseModeEnabled` 为 `false`（该标志是 `GetModelRatio` 兜底分支的第二返回值）；若测试环境该值为 `true`，在测试内显式置 `false` 并用 `t.Cleanup` 还原。

---

## 6. 验收门槛

### 6.1 自动化

- `go build ./...` 通过
- `go test ./relay/... ./controller/... ./service/... ./setting/...` 全绿
- § 5.1 / 5.2 / 5.3 全部新增测试通过

**覆盖边界**：这些测试只验证倍率计算、模型清单、时长取值、基准价换算。单价与模型 ID 已对官方核实（§ 3.2），**仍未验证的是：2.5 / mini 是否需要现有 `requestPayload` 未覆盖的新参数**。这只能由 6.2 覆盖。

### 6.2 人工（真实渠道，不可省略）

缺少任一项即不得宣称"可正常转发且正确计费"。

1. classic 主题管理界面新建「豆包视频」渠道，模型下拉可直接拉出 8 个 seedance 模型（含 2.5 与 2.0-mini），无需手敲。（验证公共篇 § 3 + 变更 A）
2. 对 `doubao-seedance-2-5-260628` 发起 1080p + 含参考视频的生成请求：任务创建成功（**这是 2.5 的参数集被上游接受的唯一证据**）、轮询到 SUCCESS、任务日志可预览视频、实际扣费 = 上游返回 token × 基准价 `4.7945` × `46/70`（**这是变更 E 已生效的唯一证据**）。
3. 对 `doubao-seedance-2-0-mini-260615` 发起基准档请求：任务创建成功、扣费按基准价 `1.5753`。
4. 以 `duration` 字段（而非 `seconds`）指定时长，核对上游实际产出时长符合请求。（验证变更 B）
5. 不传 `resolution` 发起一次 2.5 请求，记录上游实际输出分辨率与平台扣费档位，确认与变更 F 记录的已知口径差一致。（取证项，不作为失败项）
6. 对含参考视频的**短时长**（4 秒）请求记录实际扣费，与官方最低 token 用量下限对照。（取证项，用于判断 § 8 开放项 2 的优先级）

前端验证需真实浏览器，按项目规则走 `agent-browser`。

**若无可用的真实豆包渠道凭据**：须同时声明"人工验收未执行"与"2.5/mini 的参数集未经真实请求验证"，不得默认通过。

---

## 7. 风险

| 风险 | 影响 | 处置 |
|---|---|---|
| 无 Go 工具链 | 无法验证 | 公共篇 § 5，阻塞前置 |
| **基准价配错表（进了 `ModelPrice` 而非 `ModelRatio`）** | **被打上 `PerCallBilling`，跳过差额结算，所有时长/分辨率同价** | **§ 3.4 明确禁止照 sora/veo 配；§ 5.3 断言 `GetModelRatio` 的 `ok == true`** |
| 单价未经验证 | — | **已消除**：官方刊例价 16/16 一致，含 2.0 的 4k 反常低价（token 用量公式与官方价格示例双重佐证） |
| 模型 ID 无效 | 请求 404 | **已消除**：2.5 与 mini 的 ID 获官方模型列表逐字确认 |
| 2.5 / mini 需要未覆盖的新参数 | 请求被上游拒绝或参数静默失效 | PR #6916 仅补 `output_format`，系作者 2026-08 的判断；由 6.2 第 2/3 项覆盖 |
| 两个 lite 模型已关停 | 管理界面列出不可用模型 | § 3.5.1；变更 E 不为其配价；是否移除由用户决定 |
| `resolution` 缺省少收费 | 上游实际出 1080p 按基准档计费 | 变更 F：固定契约 + 记录，不改行为 |
| 含视频输入的下限未实现 | 短视频 + 视频输入预扣不足 | § 3.5.3 第 1 项，开放项 2 |
| 1.5-pro 有声/无声差价未建模 | 该模型计费偏差 | § 3.5.3 第 2 项，开放项 3 |
| 上游 PR 终未合并，分叉加深 | 维护成本 | 改动约 20 行，沉没成本可接受；提交信息标注来源 PR 号 |

---

## 8. 开放项

1. **两个已关停的 lite 模型是否移除**：见 § 3.5.1。默认保留 + CHANGELOG 标注。
2. **含视频输入的最低 token 用量下限是否实现**：需先取得官方下限表（飞书多维表）。
3. **1.5-pro 的有声/无声分档是否纳入**：该模型现役且计费偏差 2 倍，加进 `videoPriceTable` 的成本与 2.5 那两条相当。
4. **变更 F 的后续处置**：是否覆写 `AdjustBillingOnSubmit` 从上游回执读实际分辨率，或要求客户端显式传 `resolution`。属产品决策。
5. **`doubao-seedance-1-0-pro-fast-251015`**（4.20 元/百万 token）本仓库没有，是否新增。
