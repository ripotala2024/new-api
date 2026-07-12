# logaggr UI 增强 — 搜索栏优化 + 日志报文信息提取渲染 + 统计概览

**目标**: 将 ops-site 的日志归集页提升到与 new-api 日志页相当的信息密度和交互体验。

**当前问题**:
1. **后端字段不全**: `LogRow`/`LogView` 只采集 9 个字段，缺 `token_name`/`quota`/`prompt_tokens`/`completion_tokens`/`use_time`/`is_stream`/`group`/`ip` 等核心信息。
2. **`other` 未解析**: 是结构化 JSON（含 `model_ratio`/`group_ratio`/`cache_ratio`/`frt`/`model_price` 等），现在原样截断显示。
3. **表格只 7 列且 content/other 失真**: 紧凑但信息太少，无法判断请求详情。
4. **无统计概览**: 缺顶部卡片显示 RPM/TPM/访问次数/P50-P99/错误码分布。

**设计方案**:

## 后端改动

### Task 1: 扩展 upstream 接口与 LogRow 字段
**文件**: `ops-site/internal/shell/upstream/upstream.go`、`client.go`

1. **LogRow** 增加字段（对齐官方 `Log` 返回的字段）:
   - `TokenName string`
   - `Quota int` (额度)
   - `PromptTokens int`
   - `CompletionTokens int`
   - `UseTime int` (耗时秒)
   - `IsStream bool` (流式)
   - `Group string`
   - `Ip string`

2. **client.go LogList** 解析匿名结构体同步加这 8 个字段，构造 `LogRow` 时映射。

3. **Upstream 接口** 新增 `LogStat(ctx, LogFilter) (LogStatResult, error)` 方法，代理官方 `GET /api/log/stat`。

4. **LogStatResult** 结构体（对应官方 `Stat`）:
   ```go
   type LogStatResult struct {
       Quota         int               `json:"quota"`
       Rpm           int               `json:"rpm"`
       Tpm           int               `json:"tpm"`
       UseTimeAvg    float64           `json:"use_time_avg"`
       UseTimeMin    int               `json:"use_time_min"`
       UseTimeMax    int               `json:"use_time_max"`
       FrtAvg        float64           `json:"frt_avg"`
       FrtMin        int               `json:"frt_min"`
       FrtMax        int               `json:"frt_max"`
       Total         int               `json:"total"`
       SuccessCount  int               `json:"success_count"`
       FailedCount   int               `json:"failed_count"`
       UnknownCount  int               `json:"unknown_count"`
       ErrorCodes    []ErrorCodeStat   `json:"error_codes"`
       UseTimeP50    float64           `json:"use_time_p50"`
       UseTimeP95    float64           `json:"use_time_p95"`
       UseTimeP99    float64           `json:"use_time_p99"`
       FrtP50        float64           `json:"frt_p50"`
       FrtP95        float64           `json:"frt_p95"`
       FrtP99        float64           `json:"frt_p99"`
       UseTimeHist   []int             `json:"use_time_hist"`
       FrtHist       []int             `json:"frt_hist"`
   }
   type ErrorCodeStat struct {
       Code  int `json:"code"`
       Count int `json:"count"`
   }
   ```

5. **client.go LogStat** 实现: 构造查询参数同 `LogList`，调 `GET /api/log/stat?...`，解析返回。

6. **测试**（`client_test.go`）: 补 `TestLogStat` 断言字段透传。

7. **8 个 fake 存根** 补 `LogStat` 方法（返回零值或简单 mock）。

### Task 2: 扩展 logaggr types 与 handler
**文件**: `ops-site/internal/feature/logaggr/types.go`、`handler.go`

1. **LogView** 增加对应后端字段（8 个新字段 + json tag）。

2. **ParsedOther** 结构体（前端需要的 `other` 解析字段）:
   ```go
   type ParsedOther struct {
       ModelRatio       float64  `json:"model_ratio,omitempty"`
       GroupRatio       float64  `json:"group_ratio,omitempty"`
       CompletionRatio  float64  `json:"completion_ratio,omitempty"`
       CacheTokens      int      `json:"cache_tokens,omitempty"`
       CacheRatio       float64  `json:"cache_ratio,omitempty"`
       ModelPrice       float64  `json:"model_price,omitempty"`
       UserGroupRatio   float64  `json:"user_group_ratio,omitempty"`
       Frt              float64  `json:"frt,omitempty"` // 首字ms
       IsModelMapped    bool     `json:"is_model_mapped,omitempty"`
       UpstreamModel    string   `json:"upstream_model_name,omitempty"`
       UseChannel       []string `json:"use_channel,omitempty"`
       // 管理员信息（内部用）
       AdminInfo        map[string]interface{} `json:"admin_info,omitempty"`
   }
   ```

3. **LogView** 增加 `ParsedOther *ParsedOther \`json:"parsed_other,omitempty"\`` 字段。

4. **handler.go Query** 构造 `LogView` 时:
   - 映射新增的 8 个字段（`TokenName`/`Quota`/`PromptTokens`/`CompletionTokens`/`UseTime`/`IsStream`/`Group`/`Ip`）。
   - 若 `lg.Other` 非空，`json.Unmarshal` 到 `ParsedOther`，赋给 `LogView.ParsedOther`。错误则忽略（`other` 畸形不影响其它字段）。

5. **新端点 `/api/stat`** (handler.go 新增 `Stat` 方法):
   - 解析同 `Query` 的 11 个过滤参数 + `station`。
   - 调 `h.upstream(q.Get("station")).LogStat(ctx, filter)`。
   - 返回 `LogStatResult` JSON（上游错误同样 502/500 分类）。

6. **feature.go Mount** 注册 `GET /api/stat → f.h.Stat`。

7. **测试**（`handler_test.go`）:
   - `TestQueryIncludesNewFields`: 断言 `LogView` 的新字段（8个）透传正确。
   - `TestQueryParsesOtherJSON`: 构造 fake `Other` JSON，断言 `ParsedOther` 各字段正确解析；畸形 JSON 断言 `ParsedOther==nil`。
   - `TestStatReturnsAggregation`: fakeUp 返回 mock `LogStatResult`，断言响应包含 `rpm`/`tpm`/`use_time_p99` 等。

## 前端改动

### Task 3: UI 搜索栏优化
**文件**: `ops-site/internal/feature/logaggr/ui/index.html`

**当前搜索栏问题**: 两行铺满 11 个过滤输入框 + 时间 tab，密集但功能够。优化点：
1. **分组折叠**: 基础条件（站点/类型/时间/用户/模型）默认展开，高级条件（令牌名/分组/渠道ID/request_id×2/stream_status）折叠，点"高级筛选"展开。
2. **快捷时间**: 保留"今天/7天/自定义"三 tab，增加"1小时/24小时"按钮（适合查最近错误）。

**实现**:
- 第一行: 站点 + 类型 + 快捷时间 tabs（今天/7天/1h/24h/自定义）+ 用户名 + 模型名 + 查询按钮。
- "高级筛选 ▼" 按钮（默认收起），点击展开第二行（令牌名/分组/渠道ID/request_id×2/stream_status）。
- `buildParams()` 逻辑不变，只是布局调整。

### Task 4: 表格紧凑列 + 滑窗详情
**文件**: `ops-site/internal/feature/logaggr/ui/index.html`

**表格主列**（紧凑 10 列，参考 new-api）:
1. **时间** (`created_at`，格式 `MM-DD HH:mm:ss`，悬停 tooltip 显示完整秒级）
2. **类型** (`type_name`，中文）
3. **渠道** (`channel_name`，无则显示 `channel_id`）
4. **用户** (`username`）
5. **令牌** (`token_name`，截断 15 字符）
6. **模型** (`model_name`，截断 20 字符）
7. **耗时** (`use_time` 秒，格式化 "3.2s"；0 显示"-"）
8. **流** (`is_stream`，✓/✗ 或图标）
9. **Tokens** (`prompt_tokens + completion_tokens`，格式 "1.2k/800"；0 显示"-"）
10. **额度** (`quota`，格式化带千分位；0 显示"-"）
11. **操作** 列: "详情" 按钮，点击打开右侧滑窗。

**滑窗详情**（右侧 400px 宽，半透明遮罩，点击遮罩或"关闭"按钮收起）:
- **基础信息** 卡片: 时间/类型/用户/令牌/模型/渠道/分组/IP/request_id/upstream_request_id。
- **计费信息** 卡片: 额度/prompt_tokens/completion_tokens/耗时/流式。
- **倍率与价格** 卡片（`parsed_other`）: model_ratio/group_ratio/completion_ratio/cache_tokens/cache_ratio/model_price/user_group_ratio/首字ms(`frt`)。若 `is_model_mapped` 显示映射后模型名。
- **管理员信息** 卡片（`parsed_other.admin_info` 和 `parsed_other.use_channel`）: 仅当有 `admin_info` 或 `use_channel` 时显示（管理类日志），展示实际渠道列表、multi_key 等。
- **原始 content** 卡片: 显示完整 `content` 字符串（可能是请求体/错误信息），pre 标签展示。
- **原始 other** 卡片: 显示完整 `other` JSON（已解析的不重复，这里是兜底显示未解析字段），pre 标签 + 代码高亮可选。

**实现细节**:
- 滑窗 HTML 结构: `<div id="detailDrawer" class="ops-drawer" style="display:none">...</div>`，CSS 实现右侧滑入动画。
- 表格"详情"按钮 `onclick="openDetail(row)"`，填充滑窗各卡片 innerHTML，`display='flex'` 展示。
- 关闭: 遮罩 `onclick="closeDetail()"`，设 `display='none'`。
- 所有动态内容必须 `esc()` 转义。

### Task 5: 顶部统计概览卡片
**文件**: `ops-site/internal/feature/logaggr/ui/index.html`

**布局**: 搜索栏下方、表格上方，插入统计卡片区（4 个并排卡片 + 可选展开的直方图）。

**4 个卡片**（参考 Image #4）:
1. **访问次数**: Total（主数字），下方小字"成功 SuccessCount / 失败 FailedCount / 未知 UnknownCount"（绿/红/灰颜色）。
2. **耗时**: UseTimeAvg 平均（主数字 "7.9s"），下方"最小 UseTimeMin / 最大 UseTimeMax"，再下方"P50/P95/P99"（三个小数字）。
3. **首字**: FrtAvg 平均（主数字 "3.9s"），下方"最小 FrtMin / 最大 FrtMax"，再下方"P50/P95/P99"。
4. **RPM/TPM**: 两行显示 `Rpm` 和 `Tpm`（带单位"次/分钟"/"tokens/分钟"）。

**错误码分布**（可选折叠区，默认收起）:
- "错误码分布 ▼" 按钮，点击展开显示 `ErrorCodes` 数组（柱状图或列表，格式 "500 × 43 次 (98.6%)"）。

**直方图**（可选，先不做）:
- `UseTimeHist`/`FrtHist` 可用 canvas 画简单柱状图，但图4没显示，可后续迭代。

**数据获取**:
- 页面 `load()` 函数改为并发两请求: `Promise.all([fetch('/f/logaggr/api/query?...'), fetch('/f/logaggr/api/stat?...')])`。
- 统计卡片从 `/api/stat` 响应填充；日志表从 `/api/query` 响应填充。
- 统计卡片若请求失败，显示"-"或"N/A"，不阻断日志表展示。

**实现**:
- HTML: `<div class="ops-stat-cards">` 包含 4 个 `.ops-stat-card` div，每个卡片有 `.stat-main`（主数字）+ `.stat-sub`（小字详情）。
- CSS: 卡片 flex 布局，间距 16px，圆角 8px，边框淡灰，悬停阴影。
- JS: `renderStats(statData)` 函数填充 4 个卡片 innerHTML，格式化数字（千分位、小数位、单位）。

## 测试与验收

1. **后端单测**: Task 1 的 `client_test.go` + Task 2 的 `handler_test.go` 全部 PASS（新增 3-4 个测试）。
2. **编译**: `cd ops-site && go build ./...` 通过。
3. **手工验证**（启动 ops-site，访问 `/f/logaggr/`）:
   - 搜索栏: 高级筛选折叠/展开正常，快捷时间"1h/24h"正确转换时间戳。
   - 统计卡片: 4 个卡片数字正确（与官方 `/api/log/stat` 响应一致），错误码分布展开/收起正常。
   - 表格: 10 列显示完整（耗时/流/Tokens/额度不为"-"的行显示格式化数值），点"详情"打开滑窗。
   - 滑窗: 6 个卡片全部显示（基础信息/计费/倍率价格/管理员信息（若有）/content/other），关闭按钮与遮罩点击均能收起。
   - XSS 防护: 所有动态字段（尤其 `content`/`other`/`username`/`model_name`/`token_name`）经 `esc()` 转义，无 HTML 注入。
4. **边界用例**:
   - `other` 畸形 JSON（非法 JSON）: `ParsedOther` 为空，滑窗"倍率与价格"卡片显示"无数据"，不崩溃。
   - `is_stream=false` 的日志: 滑窗"首字"字段显示"-"或"N/A"（`frt` 为 0）。
   - 管理类日志（type=3）: `admin_info` 存在，滑窗"管理员信息"卡片显示 `use_channel` 数组。
   - 统计请求失败: 卡片显示"-"或错误提示，日志表正常加载。

## 分阶段提交

- **Commit 1** (Task 1): `feat(ops-site): upstream 扩展 LogRow 8字段 + LogStat 接口与实现`
- **Commit 2** (Task 2): `feat(ops-site): logaggr 扩展 LogView + ParsedOther 解析 + /api/stat 端点`
- **Commit 3** (Task 3): `feat(ops-site): logaggr UI 搜索栏优化——高级筛选折叠 + 快捷时间`
- **Commit 4** (Task 4): `feat(ops-site): logaggr 表格紧凑 10列 + 滑窗详情（6卡片）`
- **Commit 5** (Task 5): `feat(ops-site): logaggr 顶部统计概览卡片（RPM/TPM/P50-99/错误码）`

## 约束与风险

- **XSS 防护**: 所有动态插入 DOM 的字段必须 `esc()` 转义，无一例外。前序 Task 4 review 已验证 7 列全覆盖，本次新增字段同样强制。
- **`other` JSON 解析容错**: `json.Unmarshal` 失败不能让整个日志行无法显示，`ParsedOther` 为 nil 时前端兜底显示"-"或隐藏对应卡片。
- **统计卡片性能**: 官方 `/api/log/stat` 是聚合查询（可能慢），前端需 loading 状态，超时（5s）降级显示"统计加载中..."。
- **滑窗层级**: 滑窗 `z-index` 高于表格与卡片，遮罩半透明，避免与 shell-nav 冲突（shell-nav `z-index` 通常 100，滑窗用 200）。
