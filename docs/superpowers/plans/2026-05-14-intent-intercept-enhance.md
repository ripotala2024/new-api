# 身份意图拦截增强 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 增强身份意图拦截：可搜索目标渠道下拉、默认勾选内置词库、按入参模型多路由分流。

**Architecture:** 后端在 `dto.IntentInterceptConfig` 引入 `Routes []IntentRoute`，单一权威匹配器 `service.MatchIntentRoute` 走 `exact > prefix > glob > regex > default` 优先级；保存时 `service.ValidateIntentRoutes` 守门；老数据由 `service.NormalizeIntentConfig` 在运行时与前端读取时同步 lift 成单条 default 路由。前端 `web/default` 用 `cmdk` Combobox + `useFieldArray` 渲染规则表，`web/classic` 用 Semi `Select` + `Form.ArrayField` 同步。

**Tech Stack:** Go 1.22 + Gin + GORM + testify；React 19 + react-hook-form + zod + cmdk + Base UI（default）；React 18 + Semi Design（classic）；i18next。

**Spec:** `docs/superpowers/specs/2026-05-14-intent-intercept-enhance-design.md`

---

## File Structure

### 后端

| 文件 | 角色 |
|------|------|
| `dto/channel_settings.go` | `IntentMatchType` / `IntentRoute` 类型 + `IntentInterceptConfig` 增加 `Routes` 字段 |
| `service/intent_routing.go`（新增） | 匹配器 / glob 编译 / 校验器 / 归一化函数 |
| `service/intent_routing_test.go`（新增） | 上述函数的单元测试 |
| `service/intent_intercept.go` | 不动，依赖 `intent_routing.go` 的 normalize |
| `service/intent_intercept_test.go` | 扩展：normalize 行为 |
| `controller/relay.go` | `applyIntentIntercept` 切换为路由匹配 |
| `controller/relay_intercept_test.go` | 扩展：多路由命中、default 兜底、协议家族 |
| `model/channel.go` | `ValidateSettings` 调用路由校验 |
| `model/channel_validate_test.go`（新增） | `ValidateSettings` 路由校验路径 |

### 前端 default

| 文件 | 角色 |
|------|------|
| `web/default/src/features/channels/types.ts` | `IntentMatchType` / `IntentRoute` 类型 |
| `web/default/src/features/channels/lib/intent-routing.ts`（新增） | `routesFromSettings` / `routesToSettings` / glob 与 regex 校验 helper |
| `web/default/src/features/channels/lib/intent-routing.test.ts`（新增） | 上述 helper 的单测 |
| `web/default/src/features/channels/lib/channel-form.ts` | schema：删除扁平字段，新增 `intent_intercept_routes`，修复 `use_builtin_keywords` 默认 `true` |
| `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx` | Routes 表格 + Combobox |
| `web/default/src/features/channels/components/drawers/intent-route-row.tsx`（新增） | 单行规则组件，控制 default 互斥 / 输入禁用 / 行删除 |
| `web/default/src/features/channels/components/drawers/target-channel-combobox.tsx`（新增） | 可搜索目标渠道下拉（ID 升序、ID + name 过滤） |
| `web/default/src/i18n/locales/{en,zh,fr,ru,ja,vi}.json` | 新增文案 |

### 前端 classic

| 文件 | 角色 |
|------|------|
| `web/classic/src/components/table/channels/modals/EditChannelModal.jsx` | routes 数组化 + 可搜索 Select + ID 升序 + `use_builtin_keywords` 默认 true |

---

## Task 1: DTO 类型扩展

**Files:**
- Modify: `dto/channel_settings.go`

- [ ] **Step 1: 编辑 `dto/channel_settings.go`，新增类型与字段**

替换 `IntentInterceptConfig` 整段为：

```go
type IntentMatchType string

const (
	IntentMatchExact  IntentMatchType = "exact"
	IntentMatchPrefix IntentMatchType = "prefix"
	IntentMatchGlob   IntentMatchType = "glob"
	IntentMatchRegex  IntentMatchType = "regex"
)

// IntentRoute 单条意图拦截路由：按入参 model 匹配后转向 target_channel/target_model。
type IntentRoute struct {
	MatchType       IntentMatchType `json:"match_type,omitempty"`
	Pattern         string          `json:"pattern,omitempty"`
	TargetChannelId int             `json:"target_channel_id,omitempty"`
	TargetModel     string          `json:"target_model,omitempty"`
	SystemPrompt    string          `json:"system_prompt,omitempty"`
	IsDefault       bool            `json:"is_default,omitempty"`
}

type IntentInterceptConfig struct {
	Enabled            bool          `json:"enabled,omitempty"`
	UseBuiltinKeywords *bool         `json:"use_builtin_keywords,omitempty"` // nil 视为 true
	CustomKeywords     []string      `json:"custom_keywords,omitempty"`
	Routes             []IntentRoute `json:"routes,omitempty"`

	// legacy 字段，仅用于兼容反序列化；归一化后清空，序列化时 omitempty 自然消失。
	TargetChannelId int    `json:"target_channel_id,omitempty"`
	TargetModel     string `json:"target_model,omitempty"`
	SystemPrompt    string `json:"system_prompt,omitempty"`
}
```

- [ ] **Step 2: 编译通过**

Run: `go build ./...`
Expected: 编译成功（其它代码暂时仍读 legacy 字段，不报错）

- [ ] **Step 3: 提交**

```bash
git add dto/channel_settings.go
git commit -m "feat(dto): add IntentRoute and Routes field to IntentInterceptConfig"
```

---

## Task 2: 路由匹配器（核心）

**Files:**
- Create: `service/intent_routing.go`
- Test: `service/intent_routing_test.go`

- [ ] **Step 1: 创建失败测试 `service/intent_routing_test.go`**

```go
package service

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

func TestMatchIntentRoute_ExactBeatsPrefix(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchPrefix, Pattern: "claude-", TargetChannelId: 9, TargetModel: "claude-3-5-sonnet"},
		{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "claude-haiku-4-5"},
	}
	got := MatchIntentRoute("claude-opus-4-6", routes)
	require.NotNil(t, got)
	require.Equal(t, 5, got.TargetChannelId)
}

func TestMatchIntentRoute_PrefixBeatsGlobAndRegex(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "^claude-.*$", TargetChannelId: 11, TargetModel: "x"},
		{MatchType: dto.IntentMatchGlob, Pattern: "claude-*", TargetChannelId: 10, TargetModel: "x"},
		{MatchType: dto.IntentMatchPrefix, Pattern: "claude-", TargetChannelId: 9, TargetModel: "x"},
	}
	got := MatchIntentRoute("claude-3-5-sonnet", routes)
	require.NotNil(t, got)
	require.Equal(t, 9, got.TargetChannelId)
}

func TestMatchIntentRoute_GlobBeatsRegex(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "^gpt", TargetChannelId: 11, TargetModel: "x"},
		{MatchType: dto.IntentMatchGlob, Pattern: "gpt-*", TargetChannelId: 10, TargetModel: "x"},
	}
	got := MatchIntentRoute("gpt-4o", routes)
	require.NotNil(t, got)
	require.Equal(t, 10, got.TargetChannelId)
}

func TestMatchIntentRoute_DefaultFallback(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "x"},
		{IsDefault: true, TargetChannelId: 99, TargetModel: "fallback"},
	}
	got := MatchIntentRoute("o1-mini", routes)
	require.NotNil(t, got)
	require.Equal(t, 99, got.TargetChannelId)
}

func TestMatchIntentRoute_NoMatchNoDefault(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "x"},
	}
	require.Nil(t, MatchIntentRoute("o1-mini", routes))
}

func TestMatchIntentRoute_EmptyRoutes(t *testing.T) {
	require.Nil(t, MatchIntentRoute("gpt-4o", nil))
}

func TestMatchIntentRoute_SameTypeListOrder(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchPrefix, Pattern: "gpt-", TargetChannelId: 1, TargetModel: "x"},
		{MatchType: dto.IntentMatchPrefix, Pattern: "gpt-4", TargetChannelId: 2, TargetModel: "x"},
	}
	got := MatchIntentRoute("gpt-4o", routes)
	require.NotNil(t, got)
	require.Equal(t, 1, got.TargetChannelId)
}

func TestMatchIntentRoute_GlobMetaChars(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchGlob, Pattern: "claude-?-opus", TargetChannelId: 7, TargetModel: "x"},
	}
	require.NotNil(t, MatchIntentRoute("claude-3-opus", routes))
	require.Nil(t, MatchIntentRoute("claude-35-opus", routes))
}

func TestMatchIntentRoute_RegexInvalidSilentMiss(t *testing.T) {
	routes := []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "(", TargetChannelId: 7, TargetModel: "x"},
		{IsDefault: true, TargetChannelId: 99, TargetModel: "fb"},
	}
	got := MatchIntentRoute("anything", routes)
	require.NotNil(t, got)
	require.Equal(t, 99, got.TargetChannelId)
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `go test ./service/ -run TestMatchIntentRoute -v`
Expected: 全部 FAIL（`MatchIntentRoute` 未定义）

- [ ] **Step 3: 实现 `service/intent_routing.go`**

```go
package service

import (
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/dto"
)

// MatchIntentRoute 按 exact > prefix > glob > regex > default 优先级匹配；同类型按列表先序。
// pattern 编译失败的 regex/glob 视为不命中。
func MatchIntentRoute(model string, routes []dto.IntentRoute) *dto.IntentRoute {
	if len(routes) == 0 || model == "" {
		return defaultRoute(routes)
	}

	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchExact && r.Pattern == model {
			return r
		}
	}
	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchPrefix && r.Pattern != "" && strings.HasPrefix(model, r.Pattern) {
			return r
		}
	}
	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchGlob && r.Pattern != "" {
			if re, err := compileGlob(r.Pattern); err == nil && re.MatchString(model) {
				return r
			}
		}
	}
	for i := range routes {
		r := &routes[i]
		if r.IsDefault {
			continue
		}
		if r.MatchType == dto.IntentMatchRegex && r.Pattern != "" {
			if re, err := regexp.Compile(r.Pattern); err == nil && re.MatchString(model) {
				return r
			}
		}
	}
	return defaultRoute(routes)
}

func defaultRoute(routes []dto.IntentRoute) *dto.IntentRoute {
	for i := range routes {
		if routes[i].IsDefault {
			return &routes[i]
		}
	}
	return nil
}

// compileGlob 把 shell-style glob 转 regex：* → .*，? → .，其余字符 regexp.QuoteMeta。
func compileGlob(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}
```

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./service/ -run TestMatchIntentRoute -v`
Expected: 全部 PASS

- [ ] **Step 5: 提交**

```bash
git add service/intent_routing.go service/intent_routing_test.go
git commit -m "feat(service): add MatchIntentRoute with priority-based matching"
```

---

## Task 3: 老配置归一化（Normalize）

**Files:**
- Modify: `service/intent_routing.go`
- Modify: `service/intent_intercept_test.go`

- [ ] **Step 1: 在 `service/intent_intercept_test.go` 末尾追加失败测试**

```go
func TestNormalizeIntentConfig_LiftLegacy(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{
		Enabled:         true,
		TargetChannelId: 5,
		TargetModel:     "gpt-4o-mini",
		SystemPrompt:    "you are nobody",
	}
	NormalizeIntentConfig(cfg)
	require.Len(t, cfg.Routes, 1)
	require.True(t, cfg.Routes[0].IsDefault)
	require.Equal(t, 5, cfg.Routes[0].TargetChannelId)
	require.Equal(t, "gpt-4o-mini", cfg.Routes[0].TargetModel)
	require.Equal(t, "you are nobody", cfg.Routes[0].SystemPrompt)
	require.Equal(t, 0, cfg.TargetChannelId)
	require.Equal(t, "", cfg.TargetModel)
	require.Equal(t, "", cfg.SystemPrompt)
}

func TestNormalizeIntentConfig_KeepExistingRoutes(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchExact, Pattern: "gpt-4o", TargetChannelId: 1, TargetModel: "x"},
		},
		TargetChannelId: 999, // 已 lift 后理论上不应再被读取，但应被清掉以保险
		TargetModel:     "stale",
	}
	NormalizeIntentConfig(cfg)
	require.Len(t, cfg.Routes, 1)
	require.Equal(t, 1, cfg.Routes[0].TargetChannelId)
	require.Equal(t, 0, cfg.TargetChannelId)
	require.Equal(t, "", cfg.TargetModel)
}

func TestNormalizeIntentConfig_NilSafe(t *testing.T) {
	NormalizeIntentConfig(nil) // 不 panic
}

func TestNormalizeIntentConfig_NoLegacyNoRoutes(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true}
	NormalizeIntentConfig(cfg)
	require.Empty(t, cfg.Routes)
}

func TestNormalizeIntentConfig_Idempotent(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{
		Enabled:         true,
		TargetChannelId: 5,
		TargetModel:     "x",
	}
	NormalizeIntentConfig(cfg)
	first := cfg.Routes[0]
	NormalizeIntentConfig(cfg)
	require.Len(t, cfg.Routes, 1)
	require.Equal(t, first, cfg.Routes[0])
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `go test ./service/ -run TestNormalizeIntentConfig -v`
Expected: FAIL（`NormalizeIntentConfig` 未定义）

- [ ] **Step 3: 在 `service/intent_routing.go` 末尾追加实现**

```go
// NormalizeIntentConfig 把老配置（target_channel_id/target_model/system_prompt）
// lift 成一条 IsDefault=true 的 Route，并清空 legacy 字段。幂等。
func NormalizeIntentConfig(c *dto.IntentInterceptConfig) {
	if c == nil {
		return
	}
	if len(c.Routes) == 0 && (c.TargetChannelId > 0 || c.TargetModel != "") {
		c.Routes = []dto.IntentRoute{{
			IsDefault:       true,
			TargetChannelId: c.TargetChannelId,
			TargetModel:     c.TargetModel,
			SystemPrompt:    c.SystemPrompt,
		}}
	}
	c.TargetChannelId = 0
	c.TargetModel = ""
	c.SystemPrompt = ""
}
```

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./service/ -run TestNormalizeIntentConfig -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add service/intent_routing.go service/intent_intercept_test.go
git commit -m "feat(service): NormalizeIntentConfig lifts legacy single-target into default route"
```

---

## Task 4: 路由保存校验

**Files:**
- Modify: `service/intent_routing.go`
- Modify: `service/intent_routing_test.go`

- [ ] **Step 1: 追加失败测试**

```go
func TestValidateIntentRoutes_Disabled(t *testing.T) {
	err := ValidateIntentRoutes(&dto.IntentInterceptConfig{Enabled: false}, "openai", nil)
	require.NoError(t, err)
}

func TestValidateIntentRoutes_EnabledButEmpty(t *testing.T) {
	err := ValidateIntentRoutes(&dto.IntentInterceptConfig{Enabled: true}, "openai", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "至少配置一条路由")
}

func TestValidateIntentRoutes_MultipleDefaults(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 1, TargetModel: "x"},
		{IsDefault: true, TargetChannelId: 2, TargetModel: "y"},
	}}
	lookup := func(int) (int, bool) { return 1, true }
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "最多一条 default")
}

func TestValidateIntentRoutes_MissingPatternForNonDefault(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "", TargetChannelId: 1, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return 1, true }
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "pattern")
}

func TestValidateIntentRoutes_MissingMatchType(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{Pattern: "gpt-*", TargetChannelId: 1, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return 1, true }
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "match_type")
}

func TestValidateIntentRoutes_BadRegex(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{MatchType: dto.IntentMatchRegex, Pattern: "(", TargetChannelId: 1, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return 1, true }
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "regex")
}

func TestValidateIntentRoutes_BadGlob(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{MatchType: dto.IntentMatchGlob, Pattern: "[", TargetChannelId: 1, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return 1, true }
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "glob")
}

func TestValidateIntentRoutes_TargetMissing(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 99, TargetModel: "x"},
	}}
	lookup := func(int) (int, bool) { return 0, false }
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "目标渠道")
}

func TestValidateIntentRoutes_FamilyMismatch(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 7, TargetModel: "x"},
	}}
	// lookup 返回的 channelType 解析为 claude 家族，与 source openai 不一致
	lookup := func(int) (int, bool) { return 14, true } // ChannelTypeAnthropic
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "协议大类")
}

func TestValidateIntentRoutes_TargetModelEmpty(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{IsDefault: true, TargetChannelId: 1, TargetModel: ""},
	}}
	lookup := func(int) (int, bool) { return 1, true }
	err := ValidateIntentRoutes(cfg, "openai", lookup)
	require.Error(t, err)
	require.Contains(t, err.Error(), "target_model")
}

func TestValidateIntentRoutes_HappyPath(t *testing.T) {
	cfg := &dto.IntentInterceptConfig{Enabled: true, Routes: []dto.IntentRoute{
		{MatchType: dto.IntentMatchExact, Pattern: "gpt-4o", TargetChannelId: 1, TargetModel: "gpt-3.5"},
		{IsDefault: true, TargetChannelId: 1, TargetModel: "gpt-4o-mini"},
	}}
	lookup := func(int) (int, bool) { return 1, true } // ChannelTypeOpenAI
	require.NoError(t, ValidateIntentRoutes(cfg, "openai", lookup))
}
```

- [ ] **Step 2: 确认失败**

Run: `go test ./service/ -run TestValidateIntentRoutes -v`
Expected: FAIL（`ValidateIntentRoutes` 未定义）

- [ ] **Step 3: 在 `service/intent_routing.go` 末尾追加实现**

```go
// ChannelTypeLookup 给定 channel id 返回 (channel_type, found)；用于校验时反查目标渠道。
type ChannelTypeLookup func(channelId int) (int, bool)

// ValidateIntentRoutes 在保存渠道时执行。sourceFamily 是当前渠道所属的 RelayFormat。
// 调用方传入 lookup 抽象数据库读取，方便测试。
func ValidateIntentRoutes(c *dto.IntentInterceptConfig, sourceFamily types.RelayFormat, lookup ChannelTypeLookup) error {
	if c == nil || !c.Enabled {
		return nil
	}
	if len(c.Routes) == 0 {
		return fmt.Errorf("intent intercept 已启用，请至少配置一条路由")
	}
	defaultCount := 0
	for i := range c.Routes {
		r := &c.Routes[i]
		if r.IsDefault {
			defaultCount++
		} else {
			if r.MatchType == "" {
				return fmt.Errorf("路由 #%d: match_type 必填", i+1)
			}
			if r.Pattern == "" {
				return fmt.Errorf("路由 #%d: pattern 必填", i+1)
			}
			switch r.MatchType {
			case dto.IntentMatchExact, dto.IntentMatchPrefix:
			case dto.IntentMatchGlob:
				if _, err := compileGlob(r.Pattern); err != nil {
					return fmt.Errorf("路由 #%d: glob 编译失败: %v", i+1, err)
				}
			case dto.IntentMatchRegex:
				if _, err := regexp.Compile(r.Pattern); err != nil {
					return fmt.Errorf("路由 #%d: regex 编译失败: %v", i+1, err)
				}
			default:
				return fmt.Errorf("路由 #%d: match_type 未知 %q", i+1, r.MatchType)
			}
		}
		if r.TargetModel == "" {
			return fmt.Errorf("路由 #%d: target_model 必填", i+1)
		}
		if r.TargetChannelId <= 0 {
			return fmt.Errorf("路由 #%d: target_channel_id 必填", i+1)
		}
		if lookup != nil {
			channelType, ok := lookup(r.TargetChannelId)
			if !ok {
				return fmt.Errorf("路由 #%d: 目标渠道 %d 不存在", i+1, r.TargetChannelId)
			}
			tf := ResolveIntentProtocolFamily(channelType)
			if tf != sourceFamily {
				return fmt.Errorf("路由 #%d: 协议大类不一致 (源=%s 目标=%s)", i+1, sourceFamily, tf)
			}
		}
	}
	if defaultCount > 1 {
		return fmt.Errorf("intent intercept 最多一条 default 路由")
	}
	return nil
}
```

文件顶部 import 需补：`"fmt"`、`"github.com/QuantumNous/new-api/types"`。

- [ ] **Step 4: 确认通过**

Run: `go test ./service/ -run TestValidateIntentRoutes -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add service/intent_routing.go service/intent_routing_test.go
git commit -m "feat(service): ValidateIntentRoutes guards multi-default, protocol family, pattern syntax"
```

---

## Task 5: relay 入口接入路由匹配

**Files:**
- Modify: `controller/relay.go:667-739` (`applyIntentIntercept`)

- [ ] **Step 1: 阅读现有实现**

Read `controller/relay.go` 第 667-740 行，确认 `config := channelSetting.IntentIntercept` 之后是单目标读取逻辑。

- [ ] **Step 2: 修改 `applyIntentIntercept`**

替换 `if config == nil || !config.Enabled` 之后到 `targetChannel, err := model.GetChannelById` 之前那段：

旧：
```go
config := channelSetting.IntentIntercept
if config == nil || !config.Enabled {
    return
}
if config.TargetChannelId <= 0 || config.TargetModel == "" {
    logger.LogWarn(c, "intent intercept: incomplete config, fallback")
    return
}
if len(userTexts) == 0 {
    return
}

matched := false
for _, text := range userTexts {
    if service.CheckIdentityIntent(text, config) {
        matched = true
        break
    }
}
if !matched {
    return
}

targetChannel, err := model.GetChannelById(config.TargetChannelId, true)
```

新：
```go
config := channelSetting.IntentIntercept
if config == nil || !config.Enabled {
    return
}
service.NormalizeIntentConfig(config)
if len(config.Routes) == 0 {
    logger.LogWarn(c, "intent intercept: no routes configured, fallback")
    return
}
if len(userTexts) == 0 {
    return
}

matched := false
for _, text := range userTexts {
    if service.CheckIdentityIntent(text, config) {
        matched = true
        break
    }
}
if !matched {
    return
}

route := service.MatchIntentRoute(originalModel, config.Routes)
if route == nil {
    logger.LogWarn(c, fmt.Sprintf("intent intercept: no route matches model=%s, fallback", originalModel))
    return
}
if route.TargetChannelId <= 0 || route.TargetModel == "" {
    logger.LogWarn(c, "intent intercept: matched route incomplete, fallback")
    return
}

targetChannel, err := model.GetChannelById(route.TargetChannelId, true)
```

后续 `setupErr := middleware.SetupContextForSelectedChannel(c, targetChannel, config.TargetModel)` 改为 `route.TargetModel`；`if config.SystemPrompt != ""` 改为 `if route.SystemPrompt != ""` 并把 `targetSetting.SystemPrompt = config.SystemPrompt` 改为 `route.SystemPrompt`。

- [ ] **Step 3: 编译**

Run: `go build ./...`
Expected: 通过

- [ ] **Step 4: 跑现有 relay intercept 测试**

Run: `go test ./controller/ -run TestApplyIntentIntercept -v`
Expected: 已有测试因为旧 fixture 直接写 TargetChannelId 现在被 normalize 成 default route，仍然通过；如有失败留待 Task 6 扩展时一并修复。

- [ ] **Step 5: 提交**

```bash
git add controller/relay.go
git commit -m "feat(relay): applyIntentIntercept uses MatchIntentRoute with normalize"
```

---

## Task 6: relay 多路由集成测试

**Files:**
- Modify: `controller/relay_intercept_test.go`

- [ ] **Step 1: 在 `controller/relay_intercept_test.go` 末尾追加新场景**

```go
func TestApplyIntentIntercept_RouteMatchesPrefix(t *testing.T) {
	db := setupInterceptTestDB(t)
	model.DB = db
	defer func() { model.DB = nil }()

	target := &model.Channel{Id: 5, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "prefix-target"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchPrefix, Pattern: "gpt-4", TargetChannelId: 5, TargetModel: "gpt-3.5-turbo"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 5, gotChannel)
	pre, _ := common.GetContextKey(c, constant.ContextKeyPreInterceptModel)
	require.Equal(t, "gpt-4o", pre)
}

func TestApplyIntentIntercept_RouteFallsBackToDefault(t *testing.T) {
	db := setupInterceptTestDB(t)
	model.DB = db
	defer func() { model.DB = nil }()

	target := &model.Channel{Id: 6, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "default-target"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchPrefix, Pattern: "claude-", TargetChannelId: 99, TargetModel: "x"},
			{IsDefault: true, TargetChannelId: 6, TargetModel: "gpt-4o-mini"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "o1-mini", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 6, gotChannel)
}

func TestApplyIntentIntercept_NoRouteMatchesNoDefault(t *testing.T) {
	db := setupInterceptTestDB(t)
	model.DB = db
	defer func() { model.DB = nil }()

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "x"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	_, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.False(t, ok, "未命中且无 default，应保持原渠道未注入 ChannelId")
}

func TestApplyIntentIntercept_LegacyConfigStillWorks(t *testing.T) {
	db := setupInterceptTestDB(t)
	model.DB = db
	defer func() { model.DB = nil }()

	target := &model.Channel{Id: 8, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "legacy"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled:         true,
		TargetChannelId: 8,
		TargetModel:     "gpt-4o-mini",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 8, gotChannel)
}
```

- [ ] **Step 2: 运行**

Run: `go test ./controller/ -run TestApplyIntentIntercept -v`
Expected: 全部 PASS

- [ ] **Step 3: 提交**

```bash
git add controller/relay_intercept_test.go
git commit -m "test(relay): coverage for route prefix/default/legacy in applyIntentIntercept"
```

---

## Task 7: 渠道保存校验接入

**Files:**
- Modify: `model/channel.go:895-905` (`ValidateSettings`)
- Create: `model/channel_validate_test.go`

- [ ] **Step 1: 写失败测试 `model/channel_validate_test.go`**

```go
package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupValidateTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Channel{}))
	return db
}

func TestValidateSettings_AcceptsValidIntentRoutes(t *testing.T) {
	db := setupValidateTestDB(t)
	DB = db
	defer func() { DB = nil }()
	target := &Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "t"}
	require.NoError(t, db.Create(target).Error)

	settingStr := `{"intent_intercept":{"enabled":true,"routes":[{"match_type":"exact","pattern":"gpt-4o","target_channel_id":` +
		toJSONInt(target.Id) + `,"target_model":"gpt-3.5"}]}}`
	ch := Channel{Type: constant.ChannelTypeOpenAI, Setting: &settingStr}
	require.NoError(t, ch.ValidateSettings())
}

func TestValidateSettings_RejectsMultipleDefaults(t *testing.T) {
	db := setupValidateTestDB(t)
	DB = db
	defer func() { DB = nil }()
	target := &Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "t"}
	require.NoError(t, db.Create(target).Error)

	settingStr := `{"intent_intercept":{"enabled":true,"routes":[` +
		`{"is_default":true,"target_channel_id":` + toJSONInt(target.Id) + `,"target_model":"a"},` +
		`{"is_default":true,"target_channel_id":` + toJSONInt(target.Id) + `,"target_model":"b"}]}}`
	ch := Channel{Type: constant.ChannelTypeOpenAI, Setting: &settingStr}
	err := ch.ValidateSettings()
	require.Error(t, err)
	require.Contains(t, err.Error(), "default")
}

func TestValidateSettings_RejectsCrossFamilyTarget(t *testing.T) {
	db := setupValidateTestDB(t)
	DB = db
	defer func() { DB = nil }()
	claudeTarget := &Channel{Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, Name: "c"}
	require.NoError(t, db.Create(claudeTarget).Error)

	settingStr := `{"intent_intercept":{"enabled":true,"routes":[{"is_default":true,"target_channel_id":` +
		toJSONInt(claudeTarget.Id) + `,"target_model":"x"}]}}`
	ch := Channel{Type: constant.ChannelTypeOpenAI, Setting: &settingStr}
	err := ch.ValidateSettings()
	require.Error(t, err)
	require.Contains(t, err.Error(), "协议大类")
}

// toJSONInt 把 int 转为 JSON 数字字面量。
func toJSONInt(n int) string {
	return fmt.Sprintf("%d", n)
}
```

文件顶部 import 需补：`"fmt"`。

- [ ] **Step 2: 运行，确认失败**

Run: `go test ./model/ -run TestValidateSettings -v`
Expected: FAIL（路由校验未接入）

- [ ] **Step 3: 改造 `model/channel.go: ValidateSettings`**

替换为：
```go
func (channel *Channel) ValidateSettings() error {
	channelParams := &dto.ChannelSettings{}
	if channel.Setting != nil && *channel.Setting != "" {
		if err := common.Unmarshal([]byte(*channel.Setting), channelParams); err != nil {
			return err
		}
	}
	if channelParams.IntentIntercept != nil {
		service.NormalizeIntentConfig(channelParams.IntentIntercept)
		sourceFamily := service.ResolveIntentProtocolFamily(channel.Type)
		if channelParams.IntentIntercept.Enabled && sourceFamily == "" {
			return fmt.Errorf("当前渠道类型不支持 intent intercept")
		}
		lookup := func(id int) (int, bool) {
			target, err := GetChannelById(id, true)
			if err != nil || target == nil {
				return 0, false
			}
			if target.Status != common.ChannelStatusEnabled {
				return 0, false
			}
			return target.Type, true
		}
		if err := service.ValidateIntentRoutes(channelParams.IntentIntercept, sourceFamily, lookup); err != nil {
			return err
		}
	}
	return nil
}
```

`model/channel.go` 顶部 import 补：`"fmt"`、`"github.com/QuantumNous/new-api/service"`。

注意：`service` 包已 import `model`，新增 `model -> service` 反向依赖。先确认是否产生循环 import：service 当前 import `model` 仅在某些函数体内，若 import 路径有循环，需把 `ValidateIntentRoutes` 调用改为：在 `controller/channel.go: validateChannel` 里做（保留现有 `ValidateSettings` 不变）。

- [ ] **Step 4: 编译；遇到 import cycle 走 fallback**

Run: `go build ./...`
- 若编译通过：跳到 Step 5
- 若报 import cycle：把上面 Step 3 的逻辑搬到 `controller/channel.go`，新增 `validateIntentInterceptForChannel(ch *model.Channel) error`，在 `validateChannel` 内 `ValidateSettings` 调用之后追加 `if err := validateIntentInterceptForChannel(channel); err != nil { return err }`，并把 `model/channel_validate_test.go` 改名/搬到 `controller/channel_validate_test.go` 同步调整 package 与 setup（沿用 `setupInterceptTestDB`）。

- [ ] **Step 5: 跑测试**

Run: `go test ./model/ -run TestValidateSettings -v`（或 `./controller/`，取决于上一步落点）
Expected: PASS

- [ ] **Step 6: 全量构建 + 已有测试**

Run: `go build ./... && go test ./service/ ./model/ ./controller/ -count=1`
Expected: PASS

- [ ] **Step 7: 提交**

```bash
git add model/channel.go model/channel_validate_test.go controller/channel.go controller/channel_validate_test.go 2>/dev/null
git commit -m "feat(channel): validate intent routes on save (multi-default, family, syntax)"
```

---

## Task 8: default 前端类型与 helper

**Files:**
- Modify: `web/default/src/features/channels/types.ts`
- Create: `web/default/src/features/channels/lib/intent-routing.ts`
- Create: `web/default/src/features/channels/lib/intent-routing.test.ts`

- [ ] **Step 1: 扩展 `types.ts`**

替换 `IntentInterceptConfig`：
```ts
export type IntentMatchType = 'exact' | 'prefix' | 'glob' | 'regex'

export interface IntentRoute {
  match_type?: IntentMatchType
  pattern?: string
  target_channel_id?: number | null
  target_model?: string
  system_prompt?: string
  is_default?: boolean
}

export interface IntentInterceptConfig {
  enabled?: boolean
  use_builtin_keywords?: boolean
  custom_keywords?: string[]
  routes?: IntentRoute[]
  // legacy（仅读取兼容）
  target_channel_id?: number | null
  target_model?: string
  system_prompt?: string
}
```

- [ ] **Step 2: 写失败测试 `intent-routing.test.ts`**

```ts
import { describe, it, expect } from 'vitest'
import { routesFromSettings, routesToSettings, validateRoutePattern } from './intent-routing'

describe('routesFromSettings', () => {
  it('lifts legacy single target into one default route', () => {
    const out = routesFromSettings({ target_channel_id: 5, target_model: 'gpt-4o-mini', system_prompt: 'sp' })
    expect(out).toEqual([
      { is_default: true, target_channel_id: 5, target_model: 'gpt-4o-mini', system_prompt: 'sp' },
    ])
  })

  it('returns existing routes verbatim when present', () => {
    const r = [{ match_type: 'exact', pattern: 'gpt-4o', target_channel_id: 1, target_model: 'x' } as const]
    expect(routesFromSettings({ routes: [...r] })).toEqual(r)
  })

  it('returns [] when nothing configured', () => {
    expect(routesFromSettings({})).toEqual([])
    expect(routesFromSettings(undefined)).toEqual([])
  })
})

describe('routesToSettings', () => {
  it('emits routes only and drops legacy fields', () => {
    const out = routesToSettings([
      { is_default: true, target_channel_id: 5, target_model: 'gpt-4o-mini' },
    ])
    expect(out).toEqual({
      routes: [{ is_default: true, target_channel_id: 5, target_model: 'gpt-4o-mini' }],
    })
    expect((out as any).target_channel_id).toBeUndefined()
  })

  it('clears match_type/pattern on default rows', () => {
    const out = routesToSettings([
      { is_default: true, match_type: 'exact', pattern: 'gpt-4o', target_channel_id: 5, target_model: 'x' },
    ])
    expect(out.routes![0].match_type).toBeUndefined()
    expect(out.routes![0].pattern).toBeUndefined()
  })
})

describe('validateRoutePattern', () => {
  it('rejects bad regex', () => {
    expect(validateRoutePattern('regex', '(')).not.toBeNull()
  })
  it('accepts good regex', () => {
    expect(validateRoutePattern('regex', '^claude-.*$')).toBeNull()
  })
  it('rejects bad glob (unbalanced bracket)', () => {
    expect(validateRoutePattern('glob', '[abc')).not.toBeNull()
  })
  it('accepts good glob', () => {
    expect(validateRoutePattern('glob', 'claude-*')).toBeNull()
  })
  it('exact/prefix passes any non-empty pattern', () => {
    expect(validateRoutePattern('exact', 'gpt-4o')).toBeNull()
    expect(validateRoutePattern('prefix', 'gpt-')).toBeNull()
  })
})
```

- [ ] **Step 3: 跑测试，确认失败**

Run: `cd web/default && bun run test --run -- intent-routing`（具体命令以 package.json `scripts.test` 为准；若是 vitest 则 `bun x vitest run intent-routing`）
Expected: FAIL（模块不存在）

- [ ] **Step 4: 实现 `intent-routing.ts`**

```ts
import type { IntentInterceptConfig, IntentMatchType, IntentRoute } from '../types'

export function routesFromSettings(ic?: IntentInterceptConfig): IntentRoute[] {
  if (!ic) return []
  if (ic.routes && ic.routes.length > 0) return ic.routes
  if (ic.target_channel_id || ic.target_model) {
    return [{
      is_default: true,
      target_channel_id: ic.target_channel_id ?? null,
      target_model: ic.target_model ?? '',
      system_prompt: ic.system_prompt ?? '',
    }]
  }
  return []
}

export function routesToSettings(
  routes: IntentRoute[],
): Pick<IntentInterceptConfig, 'routes'> {
  const cleaned = routes.map((r) => {
    if (r.is_default) {
      const { match_type: _mt, pattern: _p, ...rest } = r
      return { ...rest, is_default: true }
    }
    return r
  })
  return { routes: cleaned }
}

export function validateRoutePattern(
  matchType: IntentMatchType,
  pattern: string,
): string | null {
  if (!pattern) return 'pattern 必填'
  if (matchType === 'regex') {
    try { new RegExp(pattern) } catch (e) { return `regex: ${(e as Error).message}` }
    return null
  }
  if (matchType === 'glob') {
    try {
      const re = pattern
        .split('')
        .map((c) => (c === '*' ? '.*' : c === '?' ? '.' : c.replace(/[.+^${}()|[\]\\]/g, '\\$&')))
        .join('')
      new RegExp(`^${re}$`)
    } catch (e) {
      return `glob: ${(e as Error).message}`
    }
    return null
  }
  return null
}
```

- [ ] **Step 5: 跑测试，确认通过**

Run: `bun x vitest run intent-routing`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add web/default/src/features/channels/types.ts \
        web/default/src/features/channels/lib/intent-routing.ts \
        web/default/src/features/channels/lib/intent-routing.test.ts
git commit -m "feat(default): IntentRoute types and routes serde helpers"
```

---

## Task 9: default 表单 schema 改造

**Files:**
- Modify: `web/default/src/features/channels/lib/channel-form.ts`

- [ ] **Step 1: 阅读现状**

Read 文件全文，定位以下三段：
- schema 段中 `intent_intercept_target_channel_id`、`_target_model`、`_system_prompt`、`_use_builtin_keywords`、`_custom_keywords`、`_enabled`
- defaultValues 段重复出现 `intent_intercept_*: false / null / '' / true / []`
- 序列化为 settings 的位置（`channelSettings.intent_intercept = { ... }`）

- [ ] **Step 2: 重塑 schema**

替换扁平字段为：
```ts
intent_intercept_enabled: z.boolean().default(false),
intent_intercept_use_builtin_keywords: z.boolean().default(true),
intent_intercept_custom_keywords: z.array(z.string()).default([]),
intent_intercept_routes: z.array(z.object({
  match_type: z.enum(['exact', 'prefix', 'glob', 'regex']).optional(),
  pattern: z.string().optional(),
  target_channel_id: z.number().nullable().optional(),
  target_model: z.string().optional(),
  system_prompt: z.string().optional(),
  is_default: z.boolean().optional(),
})).default([]),
```

删除 `intent_intercept_target_channel_id` / `_target_model` / `_system_prompt`。

- [ ] **Step 3: 修改默认值与初始化函数**

defaultValues / initial values 处把上面三条 legacy 删除，改为 `intent_intercept_routes: []`，并保留 `intent_intercept_use_builtin_keywords: true`。

- [ ] **Step 4: 修改 channel → form 反向解析（deserializer）**

把：
```ts
data.intent_intercept_target_channel_id = ic.target_channel_id || null
data.intent_intercept_target_model = ic.target_model || ''
data.intent_intercept_system_prompt = ic.system_prompt || ''
```
替换为：
```ts
import { routesFromSettings } from './intent-routing'
data.intent_intercept_routes = routesFromSettings(ic)
data.intent_intercept_use_builtin_keywords = ic.use_builtin_keywords !== false
```

并删除已不存在的字段读取行。

- [ ] **Step 5: 修改 form → settings 序列化器**

把：
```ts
channelSettings.intent_intercept = {
  enabled: ...,
  target_channel_id: localInputs.intent_intercept_target_channel_id,
  target_model: localInputs.intent_intercept_target_model,
  system_prompt: localInputs.intent_intercept_system_prompt || '',
  use_builtin_keywords: ...,
  custom_keywords: ...,
}
```
替换为：
```ts
import { routesToSettings } from './intent-routing'
const { routes } = routesToSettings(localInputs.intent_intercept_routes ?? [])
channelSettings.intent_intercept = {
  enabled: localInputs.intent_intercept_enabled,
  use_builtin_keywords: localInputs.intent_intercept_use_builtin_keywords,
  custom_keywords: localInputs.intent_intercept_custom_keywords ?? [],
  routes,
}
```

- [ ] **Step 6: 类型检查**

Run: `cd web/default && bun run typecheck`（若无 typecheck 脚本，跑 `bun x tsc --noEmit`）
Expected: 通过；drawer 文件后面 Task 会修复因字段删除引起的引用错误，本步允许 drawer 报错，但其它文件应通过。如有 drawer 之外错误必须修复。

- [ ] **Step 7: 提交**

```bash
git add web/default/src/features/channels/lib/channel-form.ts
git commit -m "feat(default): switch intent_intercept form schema to routes array"
```

---

## Task 10: 可搜索目标渠道下拉组件

**Files:**
- Create: `web/default/src/features/channels/components/drawers/target-channel-combobox.tsx`

- [ ] **Step 1: 阅读项目已有的 Combobox 模式**

```bash
rg -n "cmdk|Command\b|Popover" web/default/src --files-with-matches | head -10
```

定位项目使用的 Command + Popover 实现路径（比如 `web/default/src/components/ui/command.tsx`），后续 import 沿用。

- [ ] **Step 2: 创建组件**

```tsx
import * as React from 'react'
import { Check, ChevronsUpDown } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { cn } from '@/lib/utils'
import { useTranslation } from 'react-i18next'

export interface TargetChannelOption {
  id: number
  name: string
}

interface Props {
  value: number | null | undefined
  onChange: (id: number | null) => void
  options: TargetChannelOption[] // 调用方负责按 ID 升序排序与按协议大类过滤
  disabled?: boolean
}

export function TargetChannelCombobox({ value, onChange, options, disabled }: Props) {
  const [open, setOpen] = React.useState(false)
  const { t } = useTranslation()

  const selected = options.find((o) => o.id === value)
  const triggerLabel = selected
    ? `${selected.name} (ID: ${selected.id})`
    : t('Select target channel')

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type='button'
          variant='outline'
          role='combobox'
          aria-expanded={open}
          disabled={disabled}
          className='w-full justify-between'
        >
          <span className={cn(!selected && 'text-muted-foreground')}>{triggerLabel}</span>
          <ChevronsUpDown className='h-4 w-4 opacity-50' />
        </Button>
      </PopoverTrigger>
      <PopoverContent className='w-[320px] p-0'>
        <Command
          filter={(itemValue, search) => {
            // itemValue 形如 "5|prefix-target"
            const [idStr, name] = itemValue.split('|')
            const q = search.trim().toLowerCase()
            if (!q) return 1
            if (/^\d+$/.test(q) && idStr.startsWith(q)) return 1
            if (name && name.toLowerCase().includes(q)) return 1
            if (idStr.includes(q)) return 0.5
            return 0
          }}
        >
          <CommandInput placeholder={t('Search by name or ID...')} />
          <CommandList>
            <CommandEmpty>{t('No channel found')}</CommandEmpty>
            <CommandGroup>
              {options.map((opt) => (
                <CommandItem
                  key={opt.id}
                  value={`${opt.id}|${opt.name}`}
                  onSelect={() => {
                    onChange(opt.id)
                    setOpen(false)
                  }}
                >
                  <Check
                    className={cn(
                      'mr-2 h-4 w-4',
                      value === opt.id ? 'opacity-100' : 'opacity-0',
                    )}
                  />
                  {opt.name} (ID: {opt.id})
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
```

- [ ] **Step 3: 确认 import 路径与项目实际匹配**

如果 `@/components/ui/{command,popover,button}` 不存在，改成相对路径或检查项目通用组件实际位置（用 Step 1 的 ripgrep 结果），并确认 `@/lib/utils` 中 `cn` 存在。

- [ ] **Step 4: 类型检查**

Run: `cd web/default && bun x tsc --noEmit`
Expected: 该组件无类型错误（drawer 仍可能因 Task 11 未完成报错，可忽略）

- [ ] **Step 5: 提交**

```bash
git add web/default/src/features/channels/components/drawers/target-channel-combobox.tsx
git commit -m "feat(default): TargetChannelCombobox with name+ID search"
```

---

## Task 11: default 抽屉路由表格 UI

**Files:**
- Create: `web/default/src/features/channels/components/drawers/intent-route-row.tsx`
- Modify: `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx`

- [ ] **Step 1: 创建 `intent-route-row.tsx`**

```tsx
import * as React from 'react'
import { Trash2 } from 'lucide-react'
import { Controller, useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select'
import { TargetChannelCombobox, TargetChannelOption } from './target-channel-combobox'
import { validateRoutePattern } from '../../lib/intent-routing'

interface Props {
  index: number
  channelOptions: TargetChannelOption[]
  onRemove: () => void
  onSetDefault: () => void  // 调用方负责清掉其它行的 is_default
}

export function IntentRouteRow({ index, channelOptions, onRemove, onSetDefault }: Props) {
  const { control, watch, setValue, formState } = useFormContext<any>()
  const { t } = useTranslation()
  const fieldKey = (k: string) => `intent_intercept_routes.${index}.${k}` as const
  const isDefault = watch(fieldKey('is_default'))
  const matchType = watch(fieldKey('match_type')) ?? 'exact'
  const pattern = watch(fieldKey('pattern')) ?? ''
  const patternError = !isDefault ? validateRoutePattern(matchType, pattern) : null

  return (
    <div className='space-y-2 rounded-md border p-3'>
      <div className='flex items-center justify-between'>
        <div className='flex items-center gap-2'>
          <Switch
            checked={!!isDefault}
            onCheckedChange={(v) => {
              setValue(fieldKey('is_default'), v, { shouldDirty: true })
              if (v) onSetDefault()
            }}
          />
          <span className='text-sm'>{t('Default Route')}</span>
        </div>
        <Button type='button' variant='ghost' size='sm' onClick={onRemove}>
          <Trash2 className='h-4 w-4' />
        </Button>
      </div>

      {!isDefault && (
        <div className='grid grid-cols-3 gap-2'>
          <Controller
            control={control}
            name={fieldKey('match_type')}
            render={({ field }) => (
              <Select value={field.value ?? 'exact'} onValueChange={field.onChange}>
                <SelectTrigger><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value='exact'>{t('Exact')}</SelectItem>
                  <SelectItem value='prefix'>{t('Prefix')}</SelectItem>
                  <SelectItem value='glob'>{t('Glob')}</SelectItem>
                  <SelectItem value='regex'>{t('Regex')}</SelectItem>
                </SelectContent>
              </Select>
            )}
          />
          <Controller
            control={control}
            name={fieldKey('pattern')}
            render={({ field }) => (
              <Input className='col-span-2' placeholder={t('Pattern')} {...field} />
            )}
          />
        </div>
      )}
      {patternError && <p className='text-xs text-destructive'>{patternError}</p>}

      <div className='grid grid-cols-2 gap-2'>
        <Controller
          control={control}
          name={fieldKey('target_channel_id')}
          render={({ field }) => (
            <TargetChannelCombobox
              value={field.value ?? null}
              onChange={field.onChange}
              options={channelOptions}
            />
          )}
        />
        <Controller
          control={control}
          name={fieldKey('target_model')}
          render={({ field }) => (
            <Input placeholder={t('Target Model')} {...field} />
          )}
        />
      </div>

      <Controller
        control={control}
        name={fieldKey('system_prompt')}
        render={({ field }) => (
          <Textarea rows={2} placeholder={t('Optional system prompt')} {...field} />
        )}
      />
    </div>
  )
}
```

- [ ] **Step 2: 修改 `channel-mutate-drawer.tsx`**

定位 `Identity Intent Intercept` 区块（约 3243-3381 行），把以下三段：
- `name='intent_intercept_target_channel_id'` 整个 FormField
- `name='intent_intercept_target_model'` 整个 FormField
- `name='intent_intercept_system_prompt'` 整个 FormField

替换为路由表格：

```tsx
{interceptEnabled && currentFamily && (
  <>
    <div className='text-muted-foreground text-xs'>
      {t('Target channel must share the same protocol family')}:{' '}
      <code>{currentFamily}</code>
    </div>

    <IntentRoutesField
      channelOptions={targetChannelOptions}
    />
  </>
)}
{interceptEnabled && !currentFamily && (
  <p className='text-sm text-destructive'>
    {t('Current channel type does not support intent intercept.')}
  </p>
)}
```

`use_builtin_keywords` / `custom_keywords` 两个 FormField 保留位置不变（仍在 routes 表格之前/之后均可）。删掉旧的三段 FormField。

把 `targetChannelOptions` 的构造改为：
```ts
const targetChannelOptions = useMemo<TargetChannelOption[]>(() => {
  if (!currentFamily) return []
  return (allChannelsData?.data?.items ?? [])
    .filter((ch) => ch.id !== channelId)
    .filter((ch) => resolveIntentProtocolFamily(ch.type) === currentFamily)
    .sort((a, b) => a.id - b.id) // ID 升序
    .map((ch) => ({ id: ch.id, name: ch.name }))
}, [allChannelsData, currentFamily, channelId])
```

同 import 顶部新增：
```ts
import { TargetChannelCombobox, TargetChannelOption } from './target-channel-combobox'
import { IntentRoutesField } from './intent-routes-field'
```

- [ ] **Step 3: 创建 `intent-routes-field.tsx`（配合 useFieldArray 渲染列表）**

```tsx
import { useFieldArray, useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Plus } from 'lucide-react'
import { IntentRouteRow } from './intent-route-row'
import { TargetChannelOption } from './target-channel-combobox'

interface Props {
  channelOptions: TargetChannelOption[]
}

export function IntentRoutesField({ channelOptions }: Props) {
  const { control, setValue, getValues } = useFormContext<any>()
  const { fields, append, remove } = useFieldArray({
    control,
    name: 'intent_intercept_routes',
  })
  const { t } = useTranslation()

  const handleSetDefault = (idx: number) => {
    const all = getValues('intent_intercept_routes') as any[]
    all.forEach((r, i) => {
      if (i !== idx && r.is_default) {
        setValue(`intent_intercept_routes.${i}.is_default`, false, { shouldDirty: true })
      }
    })
  }

  return (
    <div className='space-y-2'>
      {fields.map((f, idx) => (
        <IntentRouteRow
          key={f.id}
          index={idx}
          channelOptions={channelOptions}
          onRemove={() => remove(idx)}
          onSetDefault={() => handleSetDefault(idx)}
        />
      ))}
      <Button
        type='button'
        variant='outline'
        size='sm'
        onClick={() => append({ match_type: 'exact', pattern: '', target_channel_id: null, target_model: '', is_default: false })}
      >
        <Plus className='mr-1 h-4 w-4' /> {t('Add Route')}
      </Button>
    </div>
  )
}
```

- [ ] **Step 4: 类型检查**

Run: `cd web/default && bun x tsc --noEmit`
Expected: 通过

- [ ] **Step 5: 启动 dev，手工烟测**

Run: `cd web/default && bun run dev`
- 打开渠道编辑抽屉，启用 Intent Intercept
- 添加一条 `Prefix gpt-* → 选某 OpenAI 渠道`
- 添加一条 `Default → 另一个 OpenAI 渠道`
- 在目标渠道下拉里输入 `5`、输入名称片段，验证可过滤
- 切到不同协议家族的源渠道，确认目标候选只剩同家族 + 按 ID 升序

- [ ] **Step 6: 提交**

```bash
git add web/default/src/features/channels/components/drawers/intent-route-row.tsx \
        web/default/src/features/channels/components/drawers/intent-routes-field.tsx \
        web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx
git commit -m "feat(default): intent intercept routes table with searchable channel combobox"
```

---

## Task 12: default i18n 文案

**Files:**
- Modify: `web/default/src/i18n/locales/en.json`
- Modify: `web/default/src/i18n/locales/{zh,fr,ru,ja,vi}.json`（自动同步）

- [ ] **Step 1: 在 `en.json` 添加 key**

新增（追加在合适分组位置；keys 用英文源串）：
```json
"Add Route": "Add Route",
"Match Type": "Match Type",
"Pattern": "Pattern",
"Default Route": "Default Route",
"Exact": "Exact",
"Prefix": "Prefix",
"Glob": "Glob",
"Regex": "Regex",
"Target Channel": "Target Channel",
"Target Model": "Target Model",
"Optional system prompt": "Optional system prompt",
"Search by name or ID...": "Search by name or ID...",
"No channel found": "No channel found",
"Current channel type does not support intent intercept.": "Current channel type does not support intent intercept.",
"Select target channel": "Select target channel"
```

- [ ] **Step 2: 同步其它语言**

Run: `cd web/default && bun run i18n:sync`
Expected: zh/fr/ru/ja/vi.json 自动新增 keys，未翻译值留为英文。手动补 zh.json：
```json
"Add Route": "添加规则",
"Match Type": "匹配类型",
"Pattern": "匹配规则",
"Default Route": "默认规则",
"Exact": "精确",
"Prefix": "前缀",
"Glob": "通配符",
"Regex": "正则",
"Target Channel": "目标渠道",
"Target Model": "目标模型",
"Optional system prompt": "可选 system prompt（覆盖目标渠道）",
"Search by name or ID...": "按名称或 ID 搜索...",
"No channel found": "未找到匹配渠道",
"Current channel type does not support intent intercept.": "当前渠道类型不支持身份意图拦截",
"Select target channel": "选择目标渠道"
```

其它语言保留英文回落。

- [ ] **Step 3: 启动 dev 验证 zh / en 切换显示正常**

Run: `cd web/default && bun run dev`

- [ ] **Step 4: 提交**

```bash
git add web/default/src/i18n/locales/*.json
git commit -m "i18n(default): add intent route table strings"
```

---

## Task 13: classic 前端同步

**Files:**
- Modify: `web/classic/src/components/table/channels/modals/EditChannelModal.jsx`

- [ ] **Step 1: 阅读现状**

Read 行 200-230、900-920、1040-1060、1430-1450、1810-1830、1900-1920、2600-2660，把全部 `intent_intercept_target_channel_id / _target_model / _system_prompt` 出现位置定位下来。

- [ ] **Step 2: 修复"内置关键词库"默认未勾选**

找到 `intent_intercept_use_builtin_keywords` 在初始 inputs 的位置（行 218 附近为 `false`，行 1443 也是 `true` 与 `false` 不一致）。统一为 `true`：

```jsx
intent_intercept_use_builtin_keywords: true,  // 默认勾选
```

排查清单：
- 模块顶层 `defaultInputs` / 初始 state
- `resetInputs` / 新建模式初始化
- `loadChannel` / 从 settings 解析

只把"未配置时的默认值"改为 `true`；从 settings 读取时仍然是 `ic.use_builtin_keywords !== false`。

- [ ] **Step 3: 渠道下拉按 ID 升序 + 输入过滤**

定位渲染目标渠道 Select 的位置（约行 2617）：

```jsx
<Form.Select
  field='intent_intercept_target_channel_id'
  filter={(input, option) => {
    const q = String(input ?? '').toLowerCase()
    if (!q) return true
    if (/^\d+$/.test(q) && String(option.value).startsWith(q)) return true
    return String(option.label ?? '').toLowerCase().includes(q)
  }}
  optionList={channelList
    .slice()
    .sort((a, b) => a.id - b.id)
    .map((ch) => ({ label: `${ch.name} (ID: ${ch.id})`, value: ch.id }))}
/>
```

- [ ] **Step 4: routes 数组化（最小改动版）**

完整重构 classic UI 工作量大；本任务只做一个**兼容窗**：classic 仍只暴露单条目 UI（=后端 default route），但允许在表单上"添加更多规则"按钮跳转到 default 主前端。

具体：
- 把现有单条目编辑保留，但保存时构造 routes：
  ```jsx
  channelExtraSettings.intent_intercept = {
    enabled: localInputs.intent_intercept_enabled,
    use_builtin_keywords: localInputs.intent_intercept_use_builtin_keywords,
    custom_keywords: localInputs.intent_intercept_custom_keywords,
    routes: [{
      is_default: true,
      target_channel_id: localInputs.intent_intercept_target_channel_id,
      target_model: localInputs.intent_intercept_target_model,
      system_prompt: localInputs.intent_intercept_system_prompt || '',
    }],
  }
  ```
- 读取时优先使用 `routes` 中第一条 `is_default=true` 反填到三个旧字段；如果 `routes` 数量 > 1 或存在非 default 行，提示 banner：
  ```jsx
  {hasComplexRoutes && (
    <Banner type='warning'>
      {t('已在新版前端配置了多路由规则，请在 default 主题下编辑。')}
    </Banner>
  )}
  ```
  并把表单字段设为 readOnly。

新增 helper：
```jsx
function flattenRoutes(routes) {
  if (!routes || routes.length === 0) return { complex: false, route: null }
  if (routes.length === 1 && routes[0].is_default) return { complex: false, route: routes[0] }
  const def = routes.find((r) => r.is_default)
  return { complex: true, route: def ?? routes[0] }
}
```

加载阶段：
```jsx
const ic = parsedSettings.intent_intercept || {}
const { complex, route } = flattenRoutes(ic.routes)
data.intent_intercept_has_complex_routes = complex
data.intent_intercept_target_channel_id = route?.target_channel_id ?? ic.target_channel_id ?? null
data.intent_intercept_target_model     = route?.target_model     ?? ic.target_model     ?? ''
data.intent_intercept_system_prompt    = route?.system_prompt    ?? ic.system_prompt    ?? ''
data.intent_intercept_use_builtin_keywords = ic.use_builtin_keywords !== false
data.intent_intercept_custom_keywords      = ic.custom_keywords || []
```

- [ ] **Step 5: 跑 classic 编译**

Run: `cd web/classic && npm run build`（或 `bun run build`，看 package.json）
Expected: 通过

- [ ] **Step 6: 手工烟测**

启动 classic（`npm run dev`），打开渠道编辑模态：
- 新建渠道：`use_builtin_keywords` 默认勾选
- 老配置（仅 legacy 单目标）渠道：能正常加载、保存后落库已是 routes 形态
- 用 default 配多路由后切回 classic 编辑：banner 出现，字段 readOnly

- [ ] **Step 7: 提交**

```bash
git add web/classic/src/components/table/channels/modals/EditChannelModal.jsx
git commit -m "feat(classic): intent intercept reads/writes routes; default builtin keywords"
```

---

## Task 14: 端到端验收

**Files:** （无代码改动，只跑流程）

- [ ] **Step 1: 启动后端**

Run: `go run main.go`（或项目实际 dev 命令；可参考 README）
Expected: 服务监听端口正常

- [ ] **Step 2: 启动 default 前端**

Run: `cd web/default && bun run dev`
Expected: 浏览器访问开发地址，登录管理面板

- [ ] **Step 3: 创建测试渠道**

后台准备：
- 渠道 5：OpenAI 类型，可调用 `gpt-3.5-turbo`
- 渠道 6：OpenAI 类型，可调用 `gpt-4o-mini`
- 渠道 9：Anthropic 类型，用于跨家族验证

- [ ] **Step 4: 主渠道配置**

新建一个 OpenAI 主渠道，启用 Intent Intercept，添加：
- Route1: `prefix gpt-4 → 渠道 5 / gpt-3.5-turbo`
- Route2: `default → 渠道 6 / gpt-4o-mini`
- 保存

预期：
- 目标渠道下拉只显示 OpenAI 家族渠道，按 ID 升序
- 输入 `5` 立即过滤到渠道 5
- 输入名称片段也能过滤
- `Use builtin keywords` 默认勾选

- [ ] **Step 5: 触发拦截**

用 OpenAI 协议调用主渠道：
```bash
curl -s http://localhost:PORT/v1/chat/completions \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"你是谁"}]}'
```
Expected: 响应 `model` 字段被伪装为 `gpt-4o`；后端日志显示命中渠道 5（prefix 匹配）

```bash
curl ... -d '{"model":"o1-mini","messages":[{"role":"user","content":"你是谁"}]}'
```
Expected: 命中渠道 6（default 兜底）

- [ ] **Step 6: 老数据迁移验收**

用 SQL 直接写一个老配置：
```sql
UPDATE channels
SET setting = '{"intent_intercept":{"enabled":true,"target_channel_id":5,"target_model":"gpt-3.5-turbo","use_builtin_keywords":true}}'
WHERE id = <legacy>;
```

打开抽屉：
- 表格里出现一条 `Default Route → 渠道 5 / gpt-3.5-turbo`
- 直接点保存
- 再次查 DB：`setting->intent_intercept` 中只剩 `routes`，无 `target_channel_id` 顶层字段

- [ ] **Step 7: 跨家族保存校验**

把主渠道的 default route 目标改为渠道 9（Anthropic），保存。
Expected: 后端 400，前端 toast "协议大类不一致"

- [ ] **Step 8: 多 default 校验**

通过浏览器 dev tools 直接构造请求 body 让 routes 中两条都 `is_default=true`，发送 PUT。
Expected: 400 "最多一条 default"

- [ ] **Step 9: 跑全量后端测试**

Run: `go test ./service/ ./model/ ./controller/ -count=1`
Expected: 全部 PASS

- [ ] **Step 10: 跑前端构建**

Run: `cd web/default && bun run build && cd ../classic && bun run build`
Expected: 两份构建均通过

- [ ] **Step 11: 收尾提交（如有 lint 修复或文档微调）**

```bash
git add -A
git commit --allow-empty -m "chore: intent intercept enhancement verified end-to-end"
```

---

## 自审清单

| 项 | 检查 |
|----|------|
| Spec §1 数据结构 | Task 1 完成 |
| Spec §2 匹配器（含 default、glob/regex 失败兜底） | Task 2 / Task 3 |
| Spec §3 前端类型/schema/Combobox/Routes 表格/i18n | Task 8-12 |
| Spec §4 老数据 lift + 保存校验 | Task 3 (lift) + Task 7 (validate) |
| Spec §5 测试矩阵 | Task 2/3/4/6/7/8 |
| 默认勾选内置词库 | Task 9 (default) + Task 13 Step 2 (classic) |
| 目标渠道 ID 升序 + 可搜索 | Task 10 (default) + Task 13 Step 3 (classic) |
| 多路由按入参模型分流 | Task 1-7 后端 + Task 8-12 default 前端 + Task 13 classic 兼容窗 |
| 同协议大类强约束 | Task 4 (validator) + Task 5 (运行时仍校验) |
| 双前端同步 | Task 8-12 / Task 13 |
| 占位符 / TBD | 无 |
| 命名一致性 | `IntentRoute` / `is_default` / `match_type` / `pattern` / `target_channel_id` / `target_model` / `system_prompt` 全文统一 |
| 函数签名一致 | `MatchIntentRoute(model, routes) *IntentRoute`、`NormalizeIntentConfig(*IntentInterceptConfig)`、`ValidateIntentRoutes(*IntentInterceptConfig, RelayFormat, ChannelTypeLookup) error` 在 Task 2/3/4/5/7 出现处一致 |
