# 可用性检测独立站点与分组维度 — 设计方案

状态：待实施
日期：2026-10-20
实测依据：`cctest-probe/docs/availability-site-contract.md`（同期产出，含全部
实测数字与请求形状，本文不重复抄录）

## 1. 要解决什么

可用性检测当前与质量检测共用 `target_url`、共用档位 sk、共用「档位 → 模型」
两层结构。实际要检测的对象不是这个形状：

- 目标站不同：质量检测走 lingmiaoai，可用性要走 `zyapi.xmsxb.com`
- 凭据不同：可用性有 23 个分组各自的 sk，与档位 sk 无关
- 层级不同：可用性是「档位 → 分组 → 模型」，349 个组合

所以这不是「加一个配置项」，是把可用性检测的目标、凭据、主键三者一起
从质量检测里拆出来。

## 2. 不做什么

- **不改质量检测的任何行为。** 它继续走 `target_url`（lingmiaoai）、继续用
  档位 sk、继续是两层结构。两条检测线此后只共用进程、SQLite 文件、前端
  外壳与脱敏出口。
- **不改主站 new-api 代码。**
- **不新增 cctest.ai 调用。** 可用性仍是自己直连，不花 credit。
- **不做告警。** 看板为唯一出口，与上期一致。

## 3. 配置结构

### 3.1 站点与凭据分离

`probe.yaml` 的 `availability` 块新增 `base_url`，并新增 `groups` 列表：

```yaml
target_url: https://api.lingmiaoai.com      # 质量检测，不变

availability:
  base_url: https://zyapi.xmsxb.com          # 新增，可用性专用
  enabled: true
  cron: "*/15 * * * *"                       # 15 分钟一轮（见 §6）
  probe_timeout: 90s                         # 90 秒（见 §6）
  concurrency: 16
  fail_threshold: 2
  recover_threshold: 2
  retention_days: 30

  groups:
    - id: tier1-g1
      tier: tier1
      name: 最新模型尝鲜测试
      sk: ${CCP_AVAIL_SK_TIER1_G1}
      models: [claude-fable-5, gpt-6.1-sol, gemini-4-argon, ...]
    - id: tier2-g1
      tier: tier2
      name: 1-Claude专属2-CC专用
      sk: ${CCP_AVAIL_SK_TIER2_G1}
      client_profile: claude_code             # 见 §5.3
      models: [...]
```

`base_url` 为空时**启动失败**，不回落 `target_url`。回落会让一次配置遗漏
变成「对着错误的站点报告可用率」，而那种错误在看板上看不出来。

### 3.2 分组归属档位，不再挂在 Tier 上

`Tier` 的 `availability_models` 与 `availability_cron` 两个字段**移除**，
改由 `availability.groups[]` 承载。理由：模型清单现在是分组属性而非档位
属性，一个档位下 12 个分组各有各的清单，塞不进档位的单个字段。

节奏仍可按档位覆盖，放在 `availability.tier_cron` 映射里：

```yaml
availability:
  tier_cron:
    tier1: "*/15 * * * *"
    tier3: "*/30 * * * *"
```

缺键则用 `availability.cron` 兜底。分组不单独配节奏——分组是渠道边界，
不是运营关注粒度，23 个独立节奏没人维护得过来。

### 3.3 分组 id 与 env 变量名

分组名是中文且含 `-`（`1-Claude专属2-CC专用`），不能进 SQL 主键、URL query
或 env 变量名。故 `id` 用结构化短名 `tier<N>-g<M>`，`name` 保留中文供展示。

23 个 env 变量：`CCP_AVAIL_SK_TIER1_G1` … `CCP_AVAIL_SK_TIER3_G4`。
有一对分组复用同一个 sk（`tier2-g2` 与 `tier2-g6`），仍给独立变量名——
共用一个变量会让以后换其中一个时误改另一个。

### 3.4 校验

启动时拒绝：`base_url` 为空或非法 URL、分组 id 重复、分组 id 不符
`^[a-z0-9-]+$`、`tier` 指向 yaml 里不存在的档位、sk 为空、
`client_profile` 取值非法、`probe_timeout >= 最小探测间隔`。

分组的 `models` 为空**允许**（表示该分组暂不检测），与质量侧清空被拒相反——
理由同上期：可用性清单为空是明确意图。

## 4. 存储：主键加 group_id

### 4.1 为什么必须加

同一个 `claude-opus-4-6` 出现在 8 个分组里，各绑不同上游渠道，可用性彼此
独立。二元主键 `(tier_id, model)` 会让这 8 份结果互相覆盖，看板显示的是
最后写入的那个分组的状态——即一个随机分组的状态。

### 4.2 两张表的改动

```sql
-- availability_probes：加列 + 换索引
ALTER TABLE availability_probes ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_probes_combo3 ON availability_probes(tier_id, group_id, model, probed_at DESC);

-- availability_state：主键从二元改三元
PRIMARY KEY (tier_id, group_id, model)
```

`availability_state` 的主键无法 `ALTER`（SQLite 不支持改主键），需建新表
搬数据再改名。旧数据的 `group_id` 填空串——它们是两层时代的记录，补不出
真实分组，而空串在新主键下自成一组、不会与新数据冲突。

> 本服务的 SQLite 是私有库，不受主站三库兼容约束（`database/sql` +
> `glebarez/go-sqlite`，非 GORM）。

### 4.3 受影响的函数

12 个 store 函数全部要加 `groupID` 参数或在结构体里加字段：
`InsertProbe` / `ProbeByID` / `LatestProbePerCombo` / `ProbesByCombo` /
`UptimeStatsPerCombo` / `UptimeStats` / `DeleteProbesBefore`（不变） /
`UpsertProbeState` / `ProbeState` / `AllProbeStates`。

`UptimeStatsPerCombo` 返回的 `map[string]UptimeStats` 的 key 从
`tier|model` 改为 `tier|group|model`，GROUP BY 同步加列。

## 5. 探针：三路分流 + 可选客户端 profile

### 5.1 按模型前缀三路

| 前缀 | 端点 | 认证 | 请求体 |
|---|---|---|---|
| `claude-` | `POST /v1/messages` | `x-api-key` + `anthropic-version` | `max_tokens:1` |
| `gpt-` / `codex-` | `POST /v1/responses` | `Bearer` | `max_output_tokens:16` |
| 其余 | `POST /v1/chat/completions` | `Bearer` | `max_tokens:1` |

**不复用 `config.ResolveProvider`。** 它对 116 个模型里的 75 个返回 error
（gemini/qwen/deepseek/glm/kimi/grok/…），而那些全都可探通。可用性探针需要
自己的三路分流函数，只认 claude 与 gpt 两个前缀，其余一律走兼容端点。

gemini 走兼容端点而非原生，是因为原生 `generateContent` 在该网关返回
`500 not implemented`（四种写法均验证）。`max_output_tokens` 用 16 是因为
下限 16，传 1 返 400。两处都是实测结论，不是取舍。

### 5.2 判定口径：2xx + 结构符合，不要求内容非空

`max_tokens:1` 会让成功响应的内容体为空（anthropic `content: []`、兼容端点
`content: ""`）。以「有内容」为判据会把全部成功探针判成 `bad_response`。

`validateBody` 需按三路各自校验结构存在性：anthropic 看 `content` 键存在且
`type == "message"`；兼容端点看 `choices` 数组非空；responses 看
`status == "completed"` 或 `output` 存在。

### 5.3 `client_profile: claude_code`

`tier2-g1` 的上游渠道要求四信号同时满足，缺一即 `400 Client not allowed`：

1. `User-Agent` 前缀 `claude-cli/`
2. `Anthropic-Beta` 头存在
3. `X-App: cli`
4. 请求体 `metadata.user_id` 非空

逐项加减已验证四项全必需；`system` / `tools` / content 数组 / `stream:true` /
`max_tokens:20` 均**非**放行条件。详见契约文档 §4。

**做成分组级可选配置而非对所有 claude 分组无条件附加。** 判据是目标站策略，
会变；其余 22 个分组不需要它，无条件带上会在上游调策略时让 23 个分组同时
受影响，也让探针流量更难与真实客户端区分。

`client_profile` 只有两个取值：空（默认）与 `claude_code`。不做成自由
header 映射——那会把一个有明确语义的开关变成一个需要文档的配置语言。

## 6. 节奏与超时

| 参数 | 原值 | 新值 | 依据 |
|---|---|---|---|
| cron | `*/5` | `*/15` | 一轮 349 组合并发 16 跑 113 秒，`*/5` 余量太薄 |
| probe_timeout | 30s | 90s | p95 11.5s、max 60.5s，30s 会把慢而可用的判成失败 |
| concurrency | 4 | 16 | 实测值；并发 8 时一轮约 4 分钟 |

调度器已有「跳过正在运行的轮」逻辑，`*/15` 下一轮 113 秒不会叠轮。

## 7. 轮判定粒度下移到分组

### 7.1 为什么要改

现有规则：同轮 ≥2 个组合全是 `transport_error` → 整轮判为探针侧异常。

一轮现在是 349 个跨 23 个分组。当前成功率 63.9%，「整轮全失败」几乎永不
触发，该豁免在实践中等于失效。而故障的实际边界是分组——渠道按分组配置，
一个分组的上游挂了只影响它自己。

### 7.2 新规则

- **分组级**：某分组内 ≥2 个组合且全部 `transport_error` → 该分组本轮判为
  探针侧异常，其探针记录 `round_verdict = 'probe_side'`，不计入可用率分母
- **全局级**：全部 23 个分组都被判为探针侧异常 → 整轮判为探针侧，与原语义
  一致（我们自己断网）
- 分组内只有 1 个组合时不豁免——单点失败分不清是谁的问题，宁可报故障

`IsProbeSideRound` 的入参从 `[]Outcome` 改为按分组分片的结果，返回
`map[groupID]bool`。

### 7.3 `tier2-g1` 不再需要特殊态

带上四信号后该分组从 0/20 变 11/20，剩余 9 个是真实渠道故障
（`No available providers` / `model_not_found`）。无需「探针不可达」这个
第五态——它当初是为绕不过客户端限制准备的，现在能绕过了。

## 8. API 与前端

### 8.1 端点

4 个端点全部加 `group` 维度：

- `GET /api/availability` — 响应结构从 `tiers[].models[]` 改为
  `tiers[].groups[].models[]`
- `GET /api/availability/probes?tier=&group=&model=` — 加 `group` 参数
- `POST /api/availability/probe` — body 加 `group`
- `POST /api/availability/probe-all` — 不变

`ProbeView` 加 `GroupID`。`availModelView` 不变，新增 `availGroupView`
夹在 tier 与 model 之间。

脱敏出口 `SanitizeProbe` 照旧是唯一出口。`group_id` 与 `name`（中文分组名）
**对两种角色都下发**：客户需要看懂自己用的是哪条线路，而分组名正是他们
在商务沟通里听到的那个名字，只给 `tier1-g1` 对外没有意义。

代价是公开页会同时暴露全部 23 条线路的渠道来源（「AWS直连」「Anthropic直连」
「智谱官网」「火山引擎」）与商务分层（「优质」「普通」「特价」「独享」）。
这是知情接受的取舍——可用率看板本就是对外的信任背书，遮掉线路名会让它
变成一堆无法对应到自己套餐的数字。

sk 仍然不下发（凭据与结构信息的界线在这里，不在中文名上）。

### 8.2 看板

两级分区：档位 → 分组 → 卡片网格。23 个分组、349 张卡片一屏铺不开，
分组默认折叠，折叠头显示该分组的聚合状态（n 个正常 / m 个故障 / 可用率）。
展开状态记在 URL query 里，便于分享某个分组的视图。

详情仍是 hover 气泡，不开详情页（与上期一致）。

### 8.3 配置页

可用性段从「按档位列两个字段」改为「按分组列」。23 个分组需要折叠与
按档位筛选，否则配置页又会变成上次那个滚不到底的形状。

sk 不出现在配置页（与现状一致，凭据不过浏览器）。分组的 `models` 可编辑，
`id` / `tier` / `sk` / `client_profile` 只能改 yaml——前三者是结构与凭据，
后者是目标站策略，都不该热改。

模型候选下拉复用 `ModelSelect` 组件，但候选源要改：可用性侧的
`/v1/models` 要用**分组 sk** 打**可用性 base_url**。实测该站的 `/v1/models`
与表格完全一致（9/9），比质量侧可信，但仍保留手输。

## 9. 迁移：清空重建

两张可用性表直接清空，不保留两层时代的数据：

```sql
DELETE FROM availability_probes;
DELETE FROM availability_state;
```

理由：那 8 个组合的记录推断不出真实分组，留着就得在每个查询里排除
`group_id = ''`，而它们的分析价值为零（目标站都换了，旧站的可用率说明不了
新站的任何事）。

**质量检测的数据一行都不动**（`probe_runs` 等表不受影响）——那是付费产生的，
与本次改造无关。

迁移脚本要点：

- 清空语句放在 `applyMigrations` 里，且必须**只执行一次**。用一条标记行
  （如 `schema_meta` 表记 `avail_v2_reset = 1`）守住，否则每次重启都清空，
  看板会在每次部署后变空。
- `availability_state` 建新表搬主键（SQLite 不支持 ALTER 主键）。既然要
  清空，直接 `DROP TABLE` 再 `CREATE` 最简单，不必搬数据。
- `availability_probes` 用 `ALTER TABLE ADD COLUMN group_id`（已有的加列
  模式，幂等忽略 duplicate column），加完再清空。

## 10. 不变量

1. sk 不入库、不过浏览器、不进日志（沿用）
2. 探针错因入库前必过 `redactCredentials`（沿用）
3. 所有对外探针记录经 `SanitizeProbe` 单一出口（沿用）
4. 一个 (tier, group, model) 三元组在库中最多一行 state（新增）
5. `base_url` 缺失则启动失败，不回落质量侧站点（新增）
6. 可用性表的清空迁移只执行一次，由标记行守住（新增）
7. 质量检测的表与行为零改动（沿用自上期 §13）

## 11. 风险

- **23 个 env 变量**是配置负担，漏一个则该分组启动失败（已有校验）。接受：
  替代方案是 sk 入库，违反不变量 1。
- **349 组合 × 每 15 分钟**会在目标站产生规律性请求流量，计入各分组令牌
  额度与主站消费日志。与上期同一性质的知情接受。
- **`client_profile` 的四信号会随上游策略变化失效**，失效表现为该分组整组
  400。分组级豁免（§7.2）会把它判成探针侧异常而非故障，不会污染可用率，
  但需要人看日志才知道要更新 profile。
- **前端两级折叠**是新交互，23 个分组的默认折叠态若选错会让人找不到数据。
  折叠态与筛选记进 URL 以缓解。
