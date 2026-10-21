# 可用性检测独立站点与分组维度 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把可用性检测从质量检测里拆出来——独立 base_url 与分组 sk，存储主键加 group_id，探针按协议三路分流，看板与配置页承载 23 个分组 349 个组合。

**Architecture:** 配置层新增 `availability.groups[]` 承载分组（id/tier/name/sk/models/client_profile），`Tier` 的两个可用性字段移除。存储两张表主键加 `group_id` 并清空重建。探针改为自己的三路分流（不复用 `ResolveProvider`），`client_profile` 按分组可选附加四信号。轮判定粒度从全局下移到分组。前端看板改两级分区（档位→分组→卡片）。

**Tech Stack:** Go 1.25.1，`database/sql` + `glebarez/go-sqlite`，`stretchr/testify`；React 19 + antd 5 + Vite 6 + TypeScript 5.7

**Spec:** `docs/superpowers/specs/2026-10-20-availability-site-split-design.md`
**实测契约:** `cctest-probe/docs/availability-site-contract.md`

## Global Constraints

- **不改主站 new-api 的任何代码。** 改动只在 `cctest-probe/` 下
- **不改质量检测的行为。** `target_url`、档位 sk、`probe_runs` 表、两层结构全部不动；`internal/scheduler`、`internal/cctest` 零改动
- **不新增 cctest.ai 调用。** 可用性仍自己直连，不花 credit
- **sk 不入库、不过浏览器、不进日志。** 23 个 sk 一律 `${CCP_AVAIL_SK_*}` 占位符；`probe.yaml` 进仓且不得含密钥
- **探针错因入库前必过 `redact.Credentials`**
- **所有对外探针记录经 `SanitizeProbe` 单一出口**
- **不要把任何 sk 值写进文件或提交**
- **nеw-аρi / QuаntumΝоuѕ 相关的引用、品牌、元数据、署名严格受保护**，不得修改删除替换
- 测试用 `require` 做 setup 与致命断言、`assert` 做值检查；表驱动、确定性，不写假 fuzz/stress

## Review Focus

这五条是 spec 蕴含但没有任何 task 的测试天然覆盖的失败模式，按「最可能咬到人」排序。每条的测试已挂到拥有该代码的 task。

1. **`base_url` 缺失时静默回落质量侧站点** → 会对着 lingmiaoai 报告 zyapi 的可用率，看板上完全看不出错。测试挂 Task 1。
2. **清空迁移每次重启都执行** → 看板在每次部署后变空，而「空」与「冷启动」在 UI 上同形，没人会立刻发现。测试挂 Task 2。
3. **三路分流误用 `ResolveProvider`** → 75 个归类不出 provider 的模型（gemini/qwen/deepseek/…）全部探不出去，而它们实测都可探通。测试挂 Task 3。
4. **`bad_response` 要求内容非空** → `max_tokens:1` 下成功响应的 content 本就是空的（anthropic `[]`、兼容端点 `""`），会把全部成功判成失败。测试挂 Task 3。
5. **分组级轮判定在单组合分组上误豁免** → 分组内只有 1 个模型时若也豁免，该分组的真故障永久不计入可用率（与上期 C1 同型的缺陷）。测试挂 Task 5。

## File Structure

| 文件 | 责任 | 动作 |
|---|---|---|
| `internal/config/availability.go` | `AvailabilityConfig` + `Group` + 校验 + Effective* | 新建（从 config.go 析出） |
| `internal/config/config.go` | 移除 `Tier` 的两个可用性字段 | 改 |
| `internal/config/override.go` | `TierOverride` 移除可用性字段，新增 `GroupOverride` | 改 |
| `internal/store/migrations.go` | 加列、换主键、一次性清空 | 改 |
| `internal/store/availability.go` | 12 个函数加 group 维度 | 改 |
| `internal/availability/endpoint.go` | 三路分流：前缀 → (path, auth, body) | 新建 |
| `internal/availability/profile.go` | `client_profile` 的四信号附加 | 新建 |
| `internal/availability/prober.go` | `Probe` 改签名收 Group，判定口径 | 改 |
| `internal/availability/state.go` | 轮判定改分组级 | 改 |
| `internal/availability/scheduler.go` | 轮的构成按分组，持久化加 group | 改 |
| `internal/availability/cleanup.go` | 不变（只按时间删） | — |
| `internal/httpapi/availability.go` | 4 端点 + `availGroupView` | 改 |
| `internal/httpapi/settings.go` | 配置页视图按分组 | 改 |
| `internal/httpapi/catalog.go` | 候选源分质量/可用性两套 | 改 |
| `web/src/pages/Availability.tsx` | 两级分区 + 折叠 | 改 |
| `web/src/pages/settings/AvailabilitySection.tsx` | 按分组列 | 改 |
| `web/src/lib/types.ts` / `availability.ts` | 加 group 层类型 | 改 |
| `probe.yaml` / `.env.example` | 23 个分组与变量名 | 改 |

包依赖方向不变：`redact`（叶子）← `availability` ← `httpapi`；`availability` 与 `scheduler` 零依赖。

---

### Task 1: 配置结构与站点分离

**Files:**
- Create: `cctest-probe/internal/config/availability.go`
- Modify: `cctest-probe/internal/config/config.go`（移除 `Tier.AvailabilityModels` / `Tier.AvailabilityCron`）
- Modify: `cctest-probe/probe.yaml`、`cctest-probe/.env.example`
- Test: `cctest-probe/internal/config/availability_test.go`（改写现有）

**Interfaces:**
- Consumes: 无
- Produces:
  - `config.Group{ID, Tier, Name, SK, Models []string, ClientProfile string}`
  - `AvailabilityConfig.BaseURL string`、`.Groups []Group`、`.TierCron map[string]string`
  - `(c *Config) AvailabilityGroups() []Group`
  - `(c *Config) GroupsByTier(tierID string) []Group`
  - `(c *Config) EffectiveAvailabilityCron(tierID string) string`
  - `ClientProfileNone = ""` / `ClientProfileClaudeCode = "claude_code"`

- [ ] **Step 1: 写失败测试**

```go
func TestAvailability_BaseURLRequired(t *testing.T) {
    // Review Focus 1：缺 base_url 必须启动失败，不得回落 target_url
    cfg := minimalConfig()
    cfg.Availability.BaseURL = ""
    err := cfg.Validate()
    require.Error(t, err)
    assert.Contains(t, err.Error(), "base_url")
    // 反向断言：错误信息不能暗示用了回落值
    assert.NotContains(t, err.Error(), cfg.TargetURL)
}

func TestAvailability_BaseURLIsNotTargetURL(t *testing.T) {
    cfg := minimalConfig() // target_url=lingmiaoai, avail base_url=zyapi
    require.NoError(t, cfg.Validate())
    assert.NotEqual(t, cfg.TargetURL, cfg.Availability.BaseURL)
}

func TestGroups_Validation(t *testing.T) {
    for _, tc := range []struct{ name, wantErr string; mutate func(*Config) }{
        {"id 重复", "重复", func(c *Config){ c.Availability.Groups[1].ID = c.Availability.Groups[0].ID }},
        {"id 非法字符", "id", func(c *Config){ c.Availability.Groups[0].ID = "Tier1_G1" }},
        {"tier 不存在", "档位", func(c *Config){ c.Availability.Groups[0].Tier = "tier9" }},
        {"sk 为空", "sk", func(c *Config){ c.Availability.Groups[0].SK = "" }},
        {"client_profile 非法", "client_profile", func(c *Config){ c.Availability.Groups[0].ClientProfile = "bogus" }},
    } { /* 表驱动：mutate 后 Validate 必须报错且点名字段 */ }
}

func TestGroups_EmptyModelsAllowed(t *testing.T) {
    // 与质量侧清空被拒相反：可用性清单为空是"该分组暂不检测"的明确意图
    cfg := minimalConfig()
    cfg.Availability.Groups[0].Models = nil
    require.NoError(t, cfg.Validate())
}

func TestEffectiveAvailabilityCron_TierOverrideThenFallback(t *testing.T) {
    cfg := minimalConfig()
    cfg.Availability.Cron = "*/15 * * * *"
    cfg.Availability.TierCron = map[string]string{"tier3": "*/30 * * * *"}
    assert.Equal(t, "*/30 * * * *", cfg.EffectiveAvailabilityCron("tier3"))
    assert.Equal(t, "*/15 * * * *", cfg.EffectiveAvailabilityCron("tier1"))
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/config/ -run 'TestAvailability_|TestGroups_|TestEffectiveAvailabilityCron' -v`
Expected: FAIL，`Group` / `BaseURL` / `TierCron` 未定义

- [ ] **Step 3: 实现 `internal/config/availability.go`**

把 `AvailabilityConfig` 从 `config.go` 整段搬来并扩展。`Group.ID` 用
`^[a-z0-9-]+$` 校验（要进 SQL 主键与 URL query）。`validateAvailability()`
在原七条之外加五条（见 Step 1 表驱动的五个 case）。

`EffectiveAvailabilityCron(tierID)`：`TierCron[tierID]` 非空则用之，否则
`Availability.Cron`。不再有分组级 cron——分组是渠道边界而非运营粒度。

- [ ] **Step 4: 从 `config.go` 移除 `Tier` 的两个可用性字段**

`Tier.AvailabilityModels` 与 `Tier.AvailabilityCron` 删除，连同
`EffectiveAvailabilityModels()`。编译错误会指出所有引用点（Task 5-8 会逐个
修好）；本 task 只需 `internal/config` 包自身编译通过。

- [ ] **Step 5: 写 `probe.yaml` 的 23 个分组与 `.env.example` 的 23 个变量名**

分组数据见契约文档 §1 的表与 `/Users/sirius/Downloads/模型可用性检测-测试key.xlsx`。
**`probe.yaml` 里 sk 一律写 `${CCP_AVAIL_SK_TIER<N>_G<M>}` 占位符，不写值。**
`.env.example` 只写变量名加 `=`，不写值。

- [ ] **Step 6: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/config/ -v`
Expected: PASS

- [ ] **Step 7: 核实 yaml 与 example 不含凭据**

Run: `cd cctest-probe && grep -c 'sk-' probe.yaml .env.example`
Expected: 两个文件都是 0

- [ ] **Step 8: Commit**

```bash
git add cctest-probe/internal/config/ cctest-probe/probe.yaml cctest-probe/.env.example
git commit -m "feat(cctest-probe): 可用性配置独立站点与分组结构"
```

---

### Task 2: 存储三元主键与一次性清空

**Files:**
- Modify: `cctest-probe/internal/store/migrations.go`
- Modify: `cctest-probe/internal/store/availability.go`
- Test: `cctest-probe/internal/store/availability_test.go`（改写现有 20 个）

**Interfaces:**
- Consumes: 无
- Produces:
  - `store.Probe` 加 `GroupID string`
  - `store.ProbeState` 加 `GroupID string`
  - `InsertProbe(ctx, *Probe) (int64, error)`（签名不变，结构体加字段）
  - `ProbesByCombo(ctx, tierID, groupID, model string, limit int, notBefore int64) ([]Probe, error)`
  - `UptimeStats(ctx, tierID, groupID, model string, notBefore int64) (UptimeStats, error)`
  - `UptimeStatsPerCombo(ctx, notBefore int64) (map[string]UptimeStats, error)`，key 为 `tierID + "|" + groupID + "|" + model`
  - `ComboKey(tierID, groupID, model string) string` — 新增，key 拼接的唯一出口
  - `ProbeState(ctx, tierID, groupID, model string) (*ProbeState, error)`
  - `UpsertProbeState(ctx, *ProbeState) error`

- [ ] **Step 1: 写失败测试**

```go
func TestProbes_SameModelDifferentGroupsAreIndependent(t *testing.T) {
    // 这是加 group_id 的全部理由：同一个 claude-opus-4-6 在 8 个分组里
    // 可用性彼此独立，二元主键会让它们互相覆盖
    s := openTestStore(t)
    for _, g := range []string{"tier1-g2", "tier1-g3"} {
        _, err := s.InsertProbe(ctx, &store.Probe{
            TierID: "tier1", GroupID: g, Model: "claude-opus-4-6",
            Outcome: store.OutcomeOK, ProbedAt: 1000})
        require.NoError(t, err)
    }
    latest, err := s.LatestProbePerCombo(ctx)
    require.NoError(t, err)
    assert.Len(t, latest, 2, "两个分组的同名模型必须是两条独立记录")
}

func TestProbeState_ThreePartPrimaryKey(t *testing.T) {
    s := openTestStore(t)
    a := &store.ProbeState{TierID:"tier1", GroupID:"g1", Model:"m", Status:"up"}
    b := &store.ProbeState{TierID:"tier1", GroupID:"g2", Model:"m", Status:"down"}
    require.NoError(t, s.UpsertProbeState(ctx, a))
    require.NoError(t, s.UpsertProbeState(ctx, b))
    got1, _ := s.ProbeState(ctx, "tier1", "g1", "m")
    got2, _ := s.ProbeState(ctx, "tier1", "g2", "m")
    assert.Equal(t, "up", got1.Status)
    assert.Equal(t, "down", got2.Status, "g2 不能被 g1 覆盖")
}

func TestUptimeStatsPerCombo_KeyIncludesGroup(t *testing.T) {
    // key 漏掉 group 会让看板把两个分组的样本混在一起算可用率
    s := openTestStore(t)
    /* 插入 g1 两条 ok、g2 两条 http_error */
    stats, err := s.UptimeStatsPerCombo(ctx, 0)
    require.NoError(t, err)
    assert.Equal(t, 100.0, stats[store.ComboKey("tier1","g1","m")].UptimePct)
    assert.Equal(t, 0.0,   stats[store.ComboKey("tier1","g2","m")].UptimePct)
}

func TestUptimeStats_ZeroRowsNoNullScan(t *testing.T) {
    // 回归：SUM 在零行时返回 NULL，扫进 int 会报错。"没数据"是最常走到的分支
    s := openTestStore(t)
    st, err := s.UptimeStats(ctx, "tier1", "g1", "never-probed", 0)
    require.NoError(t, err)
    assert.Zero(t, st.Total)
}

func TestMigration_ResetRunsOnlyOnce(t *testing.T) {
    // Review Focus 2：每次重启都清空 → 看板每次部署后变空，而"空"与
    // "冷启动"在 UI 上同形，没人会立刻发现
    path := filepath.Join(t.TempDir(), "probe.db")
    s1, err := store.Open(path); require.NoError(t, err)
    _, err = s1.InsertProbe(ctx, &store.Probe{
        TierID:"tier1", GroupID:"g1", Model:"m", Outcome:store.OutcomeOK, ProbedAt:1000})
    require.NoError(t, err)
    require.NoError(t, s1.Close())

    s2, err := store.Open(path); require.NoError(t, err) // 第二次 Open 跑迁移
    defer s2.Close()
    latest, err := s2.LatestProbePerCombo(ctx)
    require.NoError(t, err)
    assert.Len(t, latest, 1, "重启不得清空已有探针数据")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/store/ -run 'TestProbes_Same|TestProbeState_Three|TestUptimeStatsPerCombo_Key|TestMigration_Reset' -v`
Expected: FAIL，`GroupID` 字段与 `ComboKey` 未定义

- [ ] **Step 3: 迁移：加列、换主键、一次性清空**

`availability_probes`：`ALTER TABLE ... ADD COLUMN group_id TEXT NOT NULL DEFAULT ''`
（沿用既有的 duplicate column 幂等忽略），新建索引
`idx_probes_combo3 ON (tier_id, group_id, model, probed_at DESC)`。

`availability_state`：`DROP TABLE` 后重建带三元主键（SQLite 不支持 ALTER
主键；既然要清空就不必搬数据）。

清空由标记守住：新建 `schema_meta(key TEXT PRIMARY KEY, value TEXT)`，
`avail_v2_reset` 不存在时才执行两条 DELETE 并写入标记。**这个守卫是
Step 1 最后那条测试的被测对象。**

- [ ] **Step 4: 12 个 store 函数加 group 维度**

`ComboKey` 作为 key 拼接的唯一出口——三处用到同一拼法（`UptimeStatsPerCombo`
的 key、看板查找、测试断言），各写一遍必然漂移。

- [ ] **Step 5: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/store/ -v`
Expected: PASS（含改写后的原有 20 个）

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/internal/store/
git commit -m "feat(cctest-probe): 可用性存储三元主键与一次性清空迁移"
```

---

### Task 3: 探针三路分流与判定口径

**Files:**
- Create: `cctest-probe/internal/availability/endpoint.go`
- Modify: `cctest-probe/internal/availability/prober.go`
- Test: `cctest-probe/internal/availability/endpoint_test.go`（新建）、`prober_test.go`（改写现有 12 个）

**Interfaces:**
- Consumes: Task 1 的 `config.Group`
- Produces:
  - `ProtoKind` 枚举：`ProtoAnthropic` / `ProtoResponses` / `ProtoChatCompletions`
  - `ResolveProto(model string) ProtoKind` — **不返回 error**
  - `BuildProbeRequest(ctx, baseURL string, g config.Group, model string) (*http.Request, error)`
  - `(p *Prober) Probe(ctx, g config.Group, model string, timeout time.Duration) (Result, error)`

- [ ] **Step 1: 写失败测试**

```go
func TestResolveProto_NeverErrorsOnUnclassifiableModels(t *testing.T) {
    // Review Focus 3：这 75 个模型用质量侧的 ResolveProvider 会返 error，
    // 而它们实测全部可探通。可用性探针必须有自己的分流。
    for _, m := range []string{
        "gemini-4-argon", "qwen3-max", "deepseek-v4-pro", "glm-5.3",
        "kimi-k2.5", "grok-4.7", "minimax-m3", "doubao-seed-2.0-pro",
        "mco-4", "mcs-1", "mch-1", "mgg-1", "mog-3", "text-embedding-3-small",
    } {
        assert.Equal(t, ProtoChatCompletions, ResolveProto(m), "model=%s", m)
    }
}

func TestResolveProto_ClaudeAndGptGetNativeProtocols(t *testing.T) {
    assert.Equal(t, ProtoAnthropic, ResolveProto("claude-opus-5-5"))
    assert.Equal(t, ProtoResponses, ResolveProto("gpt-6.1-sol"))
    assert.Equal(t, ProtoResponses, ResolveProto("codex-auto-review"))
    // gemini 走兼容端点而非原生：原生 generateContent 在该网关返
    // 500 not implemented（契约 §2.1，四种写法均验证过）
    assert.Equal(t, ProtoChatCompletions, ResolveProto("gemini-3.5-flash"))
}

func TestBuildProbeRequest_PerProtocolShape(t *testing.T) {
    // 三路的 path/认证头/请求体字段，值照契约 §2 写死
    for _, tc := range []struct{
        model, wantPath, wantAuthHeader string
        wantBodyKey string; wantMaxTokens int
    }{
        {"claude-opus-5-5", "/v1/messages", "x-api-key", "max_tokens", 1},
        {"gpt-6.1-sol", "/v1/responses", "Authorization", "max_output_tokens", 16},
        {"gemini-4-argon", "/v1/chat/completions", "Authorization", "max_tokens", 1},
    } { /* 断言 path、认证头存在、body 里该键的值 */ }
}

func TestBuildProbeRequest_ResponsesMinimumIs16(t *testing.T) {
    // 实测：传 1 返 400 integer_below_min_value（契约 §2.2）
    req, err := BuildProbeRequest(ctx, "https://x", config.Group{SK:"sk-x"}, "gpt-6.1-sol")
    require.NoError(t, err)
    var body map[string]any
    require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
    assert.EqualValues(t, 16, body["max_output_tokens"])
}

func TestValidateBody_EmptyContentIsSuccess(t *testing.T) {
    // Review Focus 4：max_tokens:1 下成功响应的 content 本就是空的。
    // 要求非空会把全部成功探针判成 bad_response。
    for _, tc := range []struct{ name string; proto ProtoKind; body string }{
        {"anthropic 空 content 数组", ProtoAnthropic,
         `{"type":"message","content":[],"stop_reason":"max_tokens"}`},
        {"兼容端点空 content 串", ProtoChatCompletions,
         `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`},
        {"responses 有文本", ProtoResponses,
         `{"status":"completed","output":[{"type":"message","content":[{"text":"Hi"}]}]}`},
    } {
        assert.Empty(t, validateBody(tc.proto, []byte(tc.body)), tc.name)
    }
}

func TestValidateBody_StructurallyWrongIsBadResponse(t *testing.T) {
    assert.NotEmpty(t, validateBody(ProtoAnthropic, []byte(`{"foo":1}`)))
    assert.NotEmpty(t, validateBody(ProtoChatCompletions, []byte(`{"choices":[]}`)))
    assert.NotEmpty(t, validateBody(ProtoResponses, []byte(`<html>502</html>`)))
}

func TestProbe_ErrorMessageRedactsSK(t *testing.T) {
    // 沿用上期不变量：错因入库前必过脱敏
    /* httptest 回一个错误体里含 sk 的响应，断言 Result.ErrorMessage 不含该 sk */
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ -run 'TestResolveProto|TestBuildProbeRequest|TestValidateBody' -v`
Expected: FAIL，`ResolveProto` / `ProtoKind` 未定义

- [ ] **Step 3: 实现 `endpoint.go` 的 `ResolveProto` 与 `BuildProbeRequest`**

`ResolveProto` 只认两个前缀，`default` 落到 `ProtoChatCompletions`——
没有 error 返回值，这是与 `config.ResolveProvider` 的关键区别。

三路请求体照契约 §2 的表。`max_output_tokens` 用常量 `responsesMinTokens = 16`
并在注释里写明下限来源。

- [ ] **Step 4: 改 `prober.go`：`Probe` 收 `config.Group`，`validateBody` 按 proto 分支**

`Probe` 的 `tier config.Tier` 参数换成 `g config.Group`（sk 与
client_profile 都从分组取）。`baseURL` 从 `Prober` 字段取，构造时传
`availability.base_url`。

- [ ] **Step 5: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ -v`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/internal/availability/endpoint.go cctest-probe/internal/availability/endpoint_test.go cctest-probe/internal/availability/prober.go cctest-probe/internal/availability/prober_test.go
git commit -m "feat(cctest-probe): 探针按协议三路分流与空内容判定口径"
```

---

### Task 4: `client_profile` 四信号

**Files:**
- Create: `cctest-probe/internal/availability/profile.go`
- Modify: `cctest-probe/internal/availability/endpoint.go`（`BuildProbeRequest` 调用 profile）
- Test: `cctest-probe/internal/availability/profile_test.go`

**Interfaces:**
- Consumes: Task 3 的 `BuildProbeRequest`、Task 1 的 `config.ClientProfileClaudeCode`
- Produces: `applyClientProfile(req *http.Request, body map[string]any, profile string)` — 原地改 header 与 body

- [ ] **Step 1: 写失败测试**

```go
func TestClaudeCodeProfile_AllFourSignals(t *testing.T) {
    // 四项缺一即 400 Client not allowed（契约 §4.1 逐项验证过）
    req, body := buildWithProfile(t, config.ClientProfileClaudeCode)
    assert.True(t, strings.HasPrefix(req.Header.Get("User-Agent"), "claude-cli/"))
    assert.NotEmpty(t, req.Header.Get("Anthropic-Beta"))
    assert.Equal(t, "cli", req.Header.Get("X-App"))
    meta, ok := body["metadata"].(map[string]any)
    require.True(t, ok, "必须有 metadata")
    assert.NotEmpty(t, meta["user_id"], "user_id 非空是第四个信号")
}

func TestNoProfile_AddsNothing(t *testing.T) {
    // 其余 22 个分组不需要，无条件带上会在上游调策略时让 23 个分组同时受影响
    req, body := buildWithProfile(t, config.ClientProfileNone)
    assert.Empty(t, req.Header.Get("X-App"))
    assert.Empty(t, req.Header.Get("Anthropic-Beta"))
    assert.NotContains(t, body, "metadata")
}

func TestClaudeCodeProfile_DoesNotAddUnneededFields(t *testing.T) {
    // 实测 system/tools/content 数组/stream 均非放行条件（契约 §4.2）。
    // 多带会让探针请求与真实客户端流量更难区分。
    _, body := buildWithProfile(t, config.ClientProfileClaudeCode)
    assert.NotContains(t, body, "system")
    assert.NotContains(t, body, "tools")
    assert.NotContains(t, body, "stream")
    assert.EqualValues(t, 1, body["max_tokens"], "仍用最省形态")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ -run TestClaudeCodeProfile -v`
Expected: FAIL，`applyClientProfile` 未定义

- [ ] **Step 3: 实现 `profile.go`**

四个常量值照契约 §4.1 写死。`metadata.user_id` 用固定串 `cctest-probe`——
它只需非空，用固定值便于在目标站日志里辨认探针流量。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ -v`
Expected: PASS

- [ ] **Step 5: 真打一次 `tier2-g1` 核实**

Run: 用 `.env` 的 `CCP_AVAIL_SK_TIER2_G1` 对 `claude-opus-4-6` 发一次探针
Expected: 200（不是 400 Client not allowed）

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/internal/availability/profile.go cctest-probe/internal/availability/profile_test.go cctest-probe/internal/availability/endpoint.go
git commit -m "feat(cctest-probe): CC 专用分组的四信号客户端 profile"
```

---

### Task 5: 分组级轮判定

**Files:**
- Modify: `cctest-probe/internal/availability/state.go`
- Test: `cctest-probe/internal/availability/state_test.go`（改写现有 14 个）、`round_verdict_test.go`（改写现有 15 个）

**Interfaces:**
- Consumes: Task 3 的 `Outcome`
- Produces:
  - `IsTargetFailure(o Outcome) bool`（不变，含 `transport_error`）
  - `ProbeSideGroups(byGroup map[string][]Outcome) map[string]bool` — 替代 `IsProbeSideRound`
  - `ApplyProbe(prev *ProbeState, outcome Outcome, at int64, probeSide bool, failThreshold, recoverThreshold int) ProbeState`（签名不变）

- [ ] **Step 1: 写失败测试**

```go
func TestProbeSideGroups_PerGroupNotGlobal(t *testing.T) {
    // 一轮 349 个跨 23 分组、成功率 63.9%，"整轮全失败"几乎永不触发。
    // 故障的实际边界是分组——渠道按分组配置。
    got := ProbeSideGroups(map[string][]Outcome{
        "g1": {OutcomeTransportError, OutcomeTransportError}, // 全挂 → 豁免
        "g2": {OutcomeTransportError, OutcomeOK},             // 混合 → 不豁免
        "g3": {OutcomeHTTPError, OutcomeHTTPError},           // 非传输错 → 不豁免
    })
    assert.True(t, got["g1"])
    assert.False(t, got["g2"])
    assert.False(t, got["g3"])
}

func TestProbeSideGroups_SingleComboNeverExempt(t *testing.T) {
    // Review Focus 5：分组内只有 1 个模型时若也豁免，该分组的真故障
    // 永久不计入可用率（与上期 C1 同型）
    got := ProbeSideGroups(map[string][]Outcome{"g1": {OutcomeTransportError}})
    assert.False(t, got["g1"], "单组合分不清是谁的问题，宁可报故障")
}

func TestProbeSideGroups_AllGroupsDownStillPerGroup(t *testing.T) {
    // 全站挂掉时每个分组各自判为探针侧，语义与原全局规则一致
    got := ProbeSideGroups(map[string][]Outcome{
        "g1": {OutcomeTransportError, OutcomeTransportError},
        "g2": {OutcomeTransportError, OutcomeTransportError},
    })
    assert.True(t, got["g1"])
    assert.True(t, got["g2"])
}

func TestApplyProbe_TransportErrorCountsWhenNotProbeSide(t *testing.T) {
    // 回归上期 C1：transport_error 不得无条件豁免，豁免由 probeSide 驱动
    st := ApplyProbe(nil, OutcomeTransportError, 1000, false, 2, 2)
    assert.Equal(t, 1, st.ConsecutiveFails)
    st2 := ApplyProbe(&st, OutcomeTransportError, 2000, false, 2, 2)
    assert.Equal(t, StatusDown, st2.Status, "连败达阈值必须判故障")
}

func TestApplyProbe_ProbeSideDoesNotCount(t *testing.T) {
    st := ApplyProbe(nil, OutcomeTransportError, 1000, true, 2, 2)
    assert.Zero(t, st.ConsecutiveFails)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ -run 'TestProbeSideGroups|TestApplyProbe_' -v`
Expected: FAIL，`ProbeSideGroups` 未定义

- [ ] **Step 3: 用 `ProbeSideGroups` 替换 `IsProbeSideRound`**

判据：该分组结果数 `>= 2` 且全部 `OutcomeTransportError`。`ApplyProbe` 不动——
它已经由 `probeSide` 参数驱动豁免（上期 C1 的修复），本 task 只改「谁来算
这个参数」。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/availability/state.go cctest-probe/internal/availability/state_test.go cctest-probe/internal/availability/round_verdict_test.go
git commit -m "feat(cctest-probe): 轮判定粒度下移到分组"
```

---

### Task 6: 调度器按分组组轮

**Files:**
- Modify: `cctest-probe/internal/availability/scheduler.go`
- Test: `cctest-probe/internal/availability/scheduler_test.go`（改写现有 17 个）

**Interfaces:**
- Consumes: Task 1 `config.Group`、Task 3 `Probe`、Task 5 `ProbeSideGroups`、Task 2 store 函数
- Produces:
  - `Tick(ctx, now time.Time) error`（不变）
  - `RunRound(ctx, groups []config.Group, at int64, source string) error`
  - `ProbeCombo(ctx, tierID, groupID, model string, at int64) error`
  - `ProbeAll(ctx, at int64) error`（不变）
  - `ErrTriggerTooSoon` / `ErrAvailabilityDisabled`（不变）

- [ ] **Step 1: 写失败测试**

```go
func TestRunRound_PersistsGroupID(t *testing.T) {
    /* 两个分组各一个同名模型，断言落库两行且 group_id 各自正确 */
}

func TestRunRound_RoundVerdictPerGroup(t *testing.T) {
    // g1 全 transport_error（2 个组合）→ 该组 round_verdict=probe_side
    // g2 混合 → 空串
    /* 断言两组的 round_verdict 不同 */
}

func TestTick_UsesTierCronNotGroupCron(t *testing.T) {
    // 分组不单独配节奏；到点判定按档位
    /* TierCron 只配 tier1，断言 tier1 的分组被探、tier3 的不被探 */
}

func TestProbeCombo_DedupeWindowPerTriple(t *testing.T) {
    // 去重键必须含 group：否则探了 g1 的 m 会挡住 g2 的 m
    s := newTestScheduler(t)
    require.NoError(t, s.ProbeCombo(ctx, "tier1", "g1", "m", 1000))
    assert.ErrorIs(t, s.ProbeCombo(ctx, "tier1", "g1", "m", 1001), ErrTriggerTooSoon)
    assert.NoError(t, s.ProbeCombo(ctx, "tier1", "g2", "m", 1002), "不同分组不该被挡")
}

func TestProbeCombo_RejectsUnconfiguredTriple(t *testing.T) {
    s := newTestScheduler(t)
    assert.Error(t, s.ProbeCombo(ctx, "tier1", "nope", "m", 1000))
}

func TestAllEntrypoints_RejectWhenDisabled(t *testing.T) {
    // 沿用上期 I3：三入口语义统一
    /* enabled=false 时 Tick/ProbeCombo/ProbeAll 均不发请求 */
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/availability/ -run 'TestRunRound|TestTick_|TestProbeCombo' -v`
Expected: FAIL（签名不匹配）

- [ ] **Step 3: 改 `scheduler.go`：轮的构成按分组**

`comboResult` 加 `GroupID`。`persistRound` 先按 `GroupID` 分片结果、调
`ProbeSideGroups` 拿豁免映射，再逐条落库（`round_verdict` 取该分组的判定）。

去重键从 `tierID + "|" + model` 改为 `store.ComboKey(tierID, groupID, model)`
——复用 Task 2 的唯一出口。

并发闸门容量取 `cfg.Availability.Concurrency`（新默认 16）。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/availability/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/availability/scheduler.go cctest-probe/internal/availability/scheduler_test.go
git commit -m "feat(cctest-probe): 调度器按分组组轮与三元去重"
```

---

### Task 7: 端点与脱敏

**Files:**
- Modify: `cctest-probe/internal/httpapi/availability.go`
- Modify: `cctest-probe/internal/httpapi/catalog.go`（候选源分两套）
- Test: `cctest-probe/internal/httpapi/availability_test.go`（改写现有 24 个）

**Interfaces:**
- Consumes: Task 2 store、Task 6 scheduler
- Produces:
  - `ProbeView` 加 `GroupID string` + `GroupName string`
  - `availGroupView{GroupID, GroupName, Models []availModelView, UptimePct, UpCount, DownCount}`
  - `availTierView.Groups []availGroupView`（替代 `.Models`）
  - `GET /api/availability/probes?tier=&group=&model=`
  - `POST /api/availability/probe` body `{tier, group, model}`

- [ ] **Step 1: 写失败测试**

```go
func TestAvailability_GroupNameVisibleToBothRoles(t *testing.T) {
    // 决策：客户要看懂自己用的是哪条线路，只给 tier1-g1 对外没有意义
    for _, admin := range []bool{true, false} {
        rec := f.do(t, "GET", "/api/availability", "", admin)
        /* 断言 groups[].group_name 非空 */
    }
}

func TestAvailability_NeverLeaksSK(t *testing.T) {
    // 凭据与结构信息的界线：中文名可以出去，sk 不行
    rec := f.do(t, "GET", "/api/availability", "", false)
    assert.NotContains(t, rec.Body.String(), "sk-")
}

func TestProbes_RequiresGroupParam(t *testing.T) {
    rec := f.do(t, "GET", "/api/availability/probes?tier=tier1&model=m", "", true)
    assert.Equal(t, http.StatusBadRequest, rec.Code, "缺 group 必须拒绝而非猜一个")
}

func TestProbeView_PublicHidesAdminFields(t *testing.T) {
    // 沿用上期：敏感字段指针 + omitempty 使键整个消失
    /* 断言未登录响应的原始 JSON 不含 http_status / error_message /
       source / round_verdict 这些键 */
}

func TestPublicProbeClass_ProbeSideIsNoData(t *testing.T) {
    assert.Equal(t, ProbeClassNoData, publicProbeClass(store.OutcomeTransportError, store.RoundProbeSide))
    assert.Equal(t, ProbeClassFailed, publicProbeClass(store.OutcomeTransportError, ""))
}

func TestAvailability_SkipsStaleGroupsNotInConfig(t *testing.T) {
    // 库里可能留着已从 yaml 删掉的分组的 state 行，看板不该显示它们
    /* 插入一个 group_id 不在配置里的 state，断言响应里没有它 */
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run 'TestAvailability_|TestProbes_|TestProbeView_' -v`
Expected: FAIL

- [ ] **Step 3: 改 `availability.go`：加 group 层视图**

`handleAvailability` 用 `UptimeStatsPerCombo` 一次取齐（沿用上期 I4 的 N+1
修复），按 `cfg.Availability.Groups` 的顺序组装 tier → group → model 三层。
配置里不存在的 `group_id` 跳过。

分组聚合字段（`UpCount` / `DownCount` / `UptimePct`）在服务端算——前端
折叠头要显示它们，放前端算会让 23 个分组各遍历一遍。

- [ ] **Step 4: 候选清单分两套源**

`catalog.Fetcher` 加 `FetchAvailability(ctx, groups []config.Group)`：用
**分组 sk** 打 **`availability.base_url`**。质量侧的 `Fetch` 不动。

该站的 `/v1/models` 与配置一致（实测 9/9），比质量侧可信，但仍保留手输——
两站共用同一个前端组件。

- [ ] **Step 5: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/httpapi/ -v`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add cctest-probe/internal/httpapi/availability.go cctest-probe/internal/httpapi/catalog.go cctest-probe/internal/httpapi/availability_test.go
git commit -m "feat(cctest-probe): 可用性端点加分组层与双站候选源"
```

---

### Task 8: 配置页视图与覆盖

**Files:**
- Modify: `cctest-probe/internal/httpapi/settings.go`
- Modify: `cctest-probe/internal/config/override.go`
- Test: `cctest-probe/internal/httpapi/settings_availability_test.go`（改写）

**Interfaces:**
- Consumes: Task 1 `config.Group`
- Produces:
  - `GroupOverride{Models *[]string}`（只有 models 可热改）
  - `Override.AvailGroups map[string]GroupOverride`
  - `availGroupSettingsView{ID, Tier, Name, Models, ModelsYAML, ClientProfile, NextRun}`
  - `availabilityView.Groups []availGroupSettingsView`

- [ ] **Step 1: 写失败测试**

```go
func TestSettings_GroupModelsOverridable(t *testing.T) {
    /* POST 覆盖 tier1-g1 的 models，断言 GET 回显生效值且 models_yaml 为初值 */
}

func TestSettings_GroupIDTierSKNotOverridable(t *testing.T) {
    // 结构与凭据只能改 yaml；client_profile 是目标站策略，也不热改
    /* 断言 GroupOverride 结构体没有这些字段（编译期保证），
       且 POST 带未知键时不会静默生效 */
}

func TestSettings_EmptyGroupModelsSerializesAsArray(t *testing.T) {
    // 回归上期：Go nil slice 出 JSON 是 null，前端 [...x] 抛 not iterable
    /* 清空某分组 models，断言原始 JSON 里是 [] 而非 null */
}

func TestSettings_NeverExposesSK(t *testing.T) {
    rec := f.do(t, "GET", "/api/settings", "", true)
    assert.NotContains(t, rec.Body.String(), "sk-")
}

func TestSettings_RejectsOverrideForUnknownGroup(t *testing.T) {
    /* 覆盖一个 yaml 里不存在的 group_id，断言 400 并点名该 id */
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run TestSettings_Group -v`
Expected: FAIL

- [ ] **Step 3: 实现视图与覆盖**

`TierOverride` 移除 `AvailabilityModels` / `AvailabilityCron`（Task 1 已删
对应 config 字段）。新增 `Override.AvailGroups`。

`Models` 用 `*[]string` 区分「没覆盖」与「清空」，且**清空允许**（沿用上期
语义，与质量侧 `Models` 清空被拒相反）。

`emptyIfNil` 沿用——保证空清单序列化成 `[]`。

- [ ] **Step 4: 运行测试确认通过**

Run: `cd cctest-probe && go test ./internal/httpapi/ ./internal/config/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/internal/httpapi/settings.go cctest-probe/internal/config/override.go cctest-probe/internal/httpapi/settings_availability_test.go
git commit -m "feat(cctest-probe): 配置页分组视图与运行时覆盖"
```

---

### Task 9: 装配与启动日志

**Files:**
- Modify: `cctest-probe/cmd/cctest-probe/main.go`
- Modify: `cctest-probe/internal/httpapi/server.go`（如 catalog 接口有变）

**Interfaces:**
- Consumes: Task 1-8 全部
- Produces: 可运行的二进制

- [ ] **Step 1: 装配**

`availability.NewProber` 收 `cfg.Availability.BaseURL`（**不是** `cfg.TargetURL`）。
`catalog.New` 保持质量侧，另造一个可用性侧的 Fetcher 实例。

- [ ] **Step 2: 启动日志打分组摘要**

逐档位一行：档位 id、分组数、组合数、生效 cron、下次探测时刻。再一行全局：
base_url、concurrency、probe_timeout、两个阈值、retention_days。

**不打印 sk 的任何部分**（连后缀都不打）。

- [ ] **Step 3: 编译并跑全量测试**

Run: `cd cctest-probe && go build ./... && go test ./...`
Expected: build ok，全部 PASS

- [ ] **Step 4: 真实启动并核实摘要**

Run: `cd cctest-probe && ./ccp-dev.sh up && ./ccp-dev.sh logs | head -40`
Expected: 23 个分组、349 个组合、base_url 为 zyapi；日志中无 `sk-`

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/cmd/ cctest-probe/internal/httpapi/server.go
git commit -m "feat(cctest-probe): 装配可用性独立站点与分组摘要日志"
```

---

### Task 10: 前端看板两级分区

**Files:**
- Modify: `cctest-probe/web/src/pages/Availability.tsx`
- Modify: `cctest-probe/web/src/lib/types.ts`、`cctest-probe/web/src/lib/availability.ts`
- Modify: `cctest-probe/web/src/components/ProbeTooltip.tsx`

**Interfaces:**
- Consumes: Task 7 的 `AvailabilityResponse`（含 `tiers[].groups[].models[]`）
- Produces: `AvailGroup` 类型、`availDisplayState` 签名不变

- [ ] **Step 1: 类型与状态函数**

`AvailTier.groups: AvailGroup[]`。`availDisplayState` 不变（它只看单个
model 的字段）。`isProbeSideProbe` 改读 `round_verdict`（已是上期行为）。

- [ ] **Step 2: 两级分区 + 折叠**

档位 → 分组（antd `Collapse`）→ 卡片网格。23 个分组默认折叠，折叠头显示
`group_name` 与聚合（n 正常 / m 故障 / 可用率）。

展开状态与档位筛选记进 URL query，便于分享某个分组的视图。

- [ ] **Step 3: 气泡按需加载改三元键**

`fetchProbes(tier, group, model)`。缓存键用三元组——二元会让两个分组的
同名模型共用一份气泡数据。

- [ ] **Step 4: 构建**

Run: `cd cctest-probe/web && npx tsc --noEmit && npm run build`
Expected: 无错，构建通过

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/web/src/pages/Availability.tsx cctest-probe/web/src/lib/ cctest-probe/web/src/components/ProbeTooltip.tsx
git commit -m "feat(cctest-probe): 可用性看板两级分区与分组折叠"
```

---

### Task 11: 前端配置页分组

**Files:**
- Modify: `cctest-probe/web/src/pages/settings/AvailabilitySection.tsx`
- Modify: `cctest-probe/web/src/pages/Settings.tsx`（draft 结构）

- [ ] **Step 1: draft 结构改分组**

`AvailDraft.groups: Record<string, {models: string[]}>`（替代 `.tiers`）。
`toAvailDraft` / `toOverride` 同步改。分段脏标记（上次加的 `diffSections`）
的 `avail` 判据跟着改。

- [ ] **Step 2: 按分组列 + 折叠 + 档位筛选**

23 个分组必须折叠并可按档位筛选，否则配置页又变成滚不到底的形状（上次
刚修掉的问题）。折叠头显示分组名与当前模型数。

`id` / `tier` / `sk` / `client_profile` 只读展示（`client_profile` 显示成
「CC 专用客户端」之类的人话，不显示原始键名）。

- [ ] **Step 3: 候选下拉用可用性侧源**

`ModelSelect` 复用，但 catalog 来自 `/api/model-catalog?scope=availability`。

- [ ] **Step 4: 构建**

Run: `cd cctest-probe/web && npx tsc --noEmit && npm run build`
Expected: 无错

- [ ] **Step 5: Commit**

```bash
git add cctest-probe/web/src/pages/
git commit -m "feat(cctest-probe): 配置页可用性段按分组组织"
```

---

### Task 12: 端到端验收

**Files:** 无代码改动（仅修 bug）

- [ ] **Step 1: 全量测试 + 构建**

Run: `cd cctest-probe && go build ./... && go test ./... && cd web && npx tsc --noEmit && npm run build`
Expected: 全绿

- [ ] **Step 2: 起环境真探一轮**

Run: `./ccp-dev.sh up`，等一轮定时探测或点「立即全探」
Expected: 349 个组合全部落库；一轮耗时约 2 分钟；成功率约 67%

- [ ] **Step 3: 核实分组独立性**

Run: 查库里 `claude-opus-4-6` 的记录
Expected: 8 行（8 个分组各一行），`group_id` 互不相同，状态可以不同

- [ ] **Step 4: 核实 `tier2-g1` 不再全红**

Expected: 该分组约 11/20 为 up，剩余为 503 真故障；**无** `Client not allowed`

- [ ] **Step 5: 双角色核实**

Run: 登出后看 `/availability` 与 `/embed/availability`
Expected: 分组名可见、可用率可见；`http_status` / `error_message` /
`source` / `round_verdict` 键不存在；全文无 `sk-`

- [ ] **Step 6: 浏览器核实前端**

用 agent-browser 核实：两级折叠展开正常、气泡数据按三元键正确、配置页
分组折叠与档位筛选可用、保存后生效。

- [ ] **Step 7: 核实无凭据入仓**

Run: `git diff origin/feat/cctest-probe-portal..HEAD | grep -c 'sk-'`
Expected: 0

- [ ] **Step 8: Commit 修复（若有）**

---

## Self-Review 记录

**Spec 覆盖：** §3 配置→Task 1；§4 存储→Task 2；§5 探针→Task 3,4；§6 节奏→Task 1（配置值）+Task 6（并发）；§7 轮判定→Task 5；§8 API 与前端→Task 7,8,10,11；§9 迁移→Task 2；§10 不变量→分散在各 task 的测试里；§11 风险→无需代码。

**Review Focus 挂载：** 1→Task 1 Step 1；2→Task 2 Step 1；3→Task 3 Step 1；4→Task 3 Step 1；5→Task 5 Step 1。五条都有拥有该代码的 task 的测试。

**类型一致性：** `ComboKey` 在 Task 2 定义、Task 6 使用（去重键）；`config.Group` 在 Task 1 定义、Task 3/6/7/8 使用；`ProbeSideGroups` 在 Task 5 定义、Task 6 使用；`ProtoKind` 在 Task 3 定义、Task 4 使用。

**比例：** 计划 12 个 task，比 spec 略长，主要来自测试断言的具体值——那些值是实测结论，写死在计划里才不会在实施时被重新猜一遍。
