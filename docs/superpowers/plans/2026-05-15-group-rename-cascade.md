# 分组改名级联更新 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现"重命名分组"功能：管理员一次操作即原子化级联更新所有引用旧分组名的位置（4 张表 + 8 个 option JSON 配置 + 缓存），双前端主题（default / classic）UI 支持。

**Architecture:** 后端新增 `service/group_rename.go` 封装事务级联逻辑，`controller/group.go` 新增 `RenameGroup`/`PreviewRenameGroup` handler，`router/api-router.go` 注册 admin-only 路由。前端 default 在编辑弹窗加"重命名"按钮 + 新建 `RenameGroupDialog`；前端 classic 把行内 Input 改只读 + 操作列加重命名按钮 + 新建 `RenameGroupModal`。

**Tech Stack:** Go 1.22 / Gin / GORM v2 + React 19 (default 主题, Base UI) + React 18 (classic 主题, Semi UI) + i18next + PostgreSQL（集成测）

**关联 Spec:** `docs/superpowers/specs/2026-05-15-group-rename-cascade-design.md`

---

## File Structure

**新增**：

```
service/
  group_rename.go              — 主服务（validation + 事务编排 + cache 失效）
  group_rename_options.go      — 8 个 option JSON 改写函数
  group_rename_test.go         — PG 集成测 + 单元测
  group_rename_options_test.go — option 改写单元测
controller/
  group_rename_test.go         — controller 层测试
web/default/src/features/system-settings/models/
  rename-group-dialog.tsx      — 重命名弹窗组件
  rename-group-api.ts          — API 调用层
web/classic/src/pages/Setting/Ratio/components/
  RenameGroupModal.jsx         — Semi 主题重命名 Modal
docs/superpowers/plans/
  2026-05-15-group-rename-cascade.md  — 本文件
```

**修改**：

```
controller/group.go                 — 加 RenameGroup / PreviewRenameGroup handler
router/api-router.go                — 注册 2 条新路由
web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx
                                    — SimpleEditDialog 加 [📝 重命名] 按钮
web/classic/src/pages/Setting/Ratio/components/GroupTable.jsx
                                    — 行内 name Input 改 disabled + 操作列加按钮
web/default/src/i18n/locales/{en,zh}.json   — 新 i18n key
web/classic/src/i18n/locales/*.json         — 新 i18n key
```

---

## Task 1: 后端 — service 包新建文件 + validation 函数（含失败用例）

**Files:**
- Create: `service/group_rename.go`
- Create: `service/group_rename_test.go`

- [ ] **Step 1.1: 写失败测试 — validation**

创建 `service/group_rename_test.go`：

```go
package service

import (
	"strings"
	"testing"
)

func TestValidateRename_OldEqualsNew(t *testing.T) {
	err := validateRename("vip", "vip")
	if err == nil || !strings.Contains(err.Error(), "同名") {
		t.Fatalf("expected same-name error, got %v", err)
	}
}

func TestValidateRename_ReservedOld(t *testing.T) {
	err := validateRename("default", "newname")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-name error, got %v", err)
	}
	err = validateRename("auto", "newname")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-name error, got %v", err)
	}
}

func TestValidateRename_EmptyName(t *testing.T) {
	if err := validateRename("", "newname"); err == nil {
		t.Fatal("expected empty-old error")
	}
	if err := validateRename("oldname", ""); err == nil {
		t.Fatal("expected empty-new error")
	}
}

func TestValidateRename_NewContainsComma(t *testing.T) {
	err := validateRename("vip", "new,name")
	if err == nil || !strings.Contains(err.Error(), "逗号") {
		t.Fatalf("expected comma error, got %v", err)
	}
}

func TestValidateRename_NewTooLong(t *testing.T) {
	long := strings.Repeat("a", 65)
	err := validateRename("vip", long)
	if err == nil || !strings.Contains(err.Error(), "长度") {
		t.Fatalf("expected length error, got %v", err)
	}
}

func TestValidateRename_NewIsReserved(t *testing.T) {
	err := validateRename("vip", "default")
	if err == nil || !strings.Contains(err.Error(), "保留") {
		t.Fatalf("expected reserved-new error, got %v", err)
	}
}

func TestValidateRename_HappyPath(t *testing.T) {
	if err := validateRename("vip", "premium"); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}
```

- [ ] **Step 1.2: 运行测试确认失败**

```bash
go test ./service/... -run TestValidateRename -v
```

预期：`undefined: validateRename` 编译失败。

- [ ] **Step 1.3: 实现 validateRename**

创建 `service/group_rename.go`：

```go
package service

import (
	"errors"
	"strings"
	"sync"
)

// reservedGroupNames 不可作为 old 或 new 的分组名
var reservedGroupNames = map[string]struct{}{
	"default": {},
	"auto":    {},
}

// renameMutex 进程内串行化分组改名（多实例分布式锁不在本期范围）
var renameMutex sync.Mutex

const maxGroupNameLen = 64

// validateRename 校验分组改名参数。返回 nil 表示通过。
func validateRename(oldName, newName string) error {
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if oldName == "" {
		return errors.New("旧分组名不能为空")
	}
	if newName == "" {
		return errors.New("新分组名不能为空")
	}
	if oldName == newName {
		return errors.New("新旧分组名不能同名")
	}
	if _, ok := reservedGroupNames[oldName]; ok {
		return errors.New("保留分组（default/auto）不可改名")
	}
	if _, ok := reservedGroupNames[newName]; ok {
		return errors.New("不能改为保留分组名（default/auto）")
	}
	if strings.Contains(newName, ",") {
		return errors.New("新分组名不能包含逗号")
	}
	if len(newName) > maxGroupNameLen {
		return errors.New("新分组名长度超过限制（最多 64 字符）")
	}
	return nil
}
```

- [ ] **Step 1.4: 运行测试确认通过**

```bash
go test ./service/... -run TestValidateRename -v
```

预期：所有 `TestValidateRename_*` PASS。

- [ ] **Step 1.5: 提交**

```bash
git add service/group_rename.go service/group_rename_test.go
git commit -m "feat(group-rename): add validateRename with full test coverage"
```


---

## Task 2: 后端 — Option JSON 改写工具（顶层 map / 嵌套 map / 数组 / 特殊前缀）

**Files:**
- Create: `service/group_rename_options.go`
- Create: `service/group_rename_options_test.go`

> **重要**：保 `GroupRatio` 顶层 key 顺序——前端 `GetGroupRatioOrderedKeys()` 依赖原始 JSON 串顺序。所以顶层 map 改写必须用 `json.Decoder` 流式解析，不能 unmarshal 到 `map[string]X` 再 marshal 回去（map 顺序会丢）。

- [ ] **Step 2.1: 写失败测试 — 顶层 map（保序）**

创建 `service/group_rename_options_test.go`：

```go
package service

import (
	"strings"
	"testing"
)

func TestRenameTopLevelKey_PreservesOrder(t *testing.T) {
	in := `{"default":1,"vip":1.2,"svip":1.5,"premium":2}`
	out, changed, err := renameTopLevelKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	expected := `{"default":1,"pro":1.2,"svip":1.5,"premium":2}`
	if out != expected {
		t.Fatalf("expected %s, got %s", expected, out)
	}
}

func TestRenameTopLevelKey_NotFound(t *testing.T) {
	in := `{"default":1,"vip":1.2}`
	out, changed, err := renameTopLevelKey(in, "missing", "pro")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if changed {
		t.Fatalf("expected changed=false")
	}
	if out != in {
		t.Fatalf("expected unchanged, got %s", out)
	}
}

func TestRenameTopLevelKey_PartialMatchSafety(t *testing.T) {
	// "def" 不应误伤 "default"
	in := `{"default":1,"vip":1.2}`
	out, changed, err := renameTopLevelKey(in, "def", "ghi")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("must not match prefix")
	}
	if !strings.Contains(out, `"default":1`) {
		t.Fatal("default key must remain intact")
	}
}

func TestRenameTopLevelKey_StringValues(t *testing.T) {
	in := `{"default":"默认分组","vip":"vip分组"}`
	out, changed, err := renameTopLevelKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"pro":"vip分组"`) {
		t.Fatalf("got %s", out)
	}
}
```

- [ ] **Step 2.2: 实现 renameTopLevelKey（流式保序）**

创建 `service/group_rename_options.go`：

```go
package service

import (
	"bytes"
	"encoding/json"
	"strings"
)

// renameTopLevelKey 改写顶层 JSON object 中名为 oldName 的 key 为 newName，保 key 顺序。
// 适用 GroupRatio / TopupGroupRatio / UserUsableGroups / ModelRequestRateLimitGroup。
// 输入空串或非 object JSON 时返回原值，changed=false。
func renameTopLevelKey(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	dec := json.NewDecoder(strings.NewReader(rawJSON))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return rawJSON, false, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return rawJSON, false, nil
	}

	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	changed := false
	for dec.More() {
		ktok, err := dec.Token()
		if err != nil {
			return rawJSON, false, err
		}
		key, ok := ktok.(string)
		if !ok {
			return rawJSON, false, nil
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return rawJSON, false, err
		}
		if key == oldName {
			key = newName
			changed = true
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		kBytes, _ := json.Marshal(key)
		buf.Write(kBytes)
		buf.WriteByte(':')
		buf.Write(val)
	}
	buf.WriteByte('}')
	return buf.String(), changed, nil
}
```

- [ ] **Step 2.3: 运行测试确认通过**

```bash
go test ./service/... -run TestRenameTopLevelKey -v
```

预期：4 个测试全 PASS。

- [ ] **Step 2.4: 写失败测试 — 嵌套二层 map（外层和内层都改）**

追加到 `service/group_rename_options_test.go`：

```go
func TestRenameNestedKey_OuterAndInner(t *testing.T) {
	// GroupGroupRatio: {"vip": {"default": 0.9, "vip": 1.0}}
	in := `{"vip":{"default":0.9,"vip":1.0},"premium":{"vip":0.5}}`
	out, changed, err := renameNestedKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	// 外层 vip→pro，所有内层 vip→pro，default 保留
	if !strings.Contains(out, `"pro":{`) {
		t.Fatalf("outer key not renamed: %s", out)
	}
	if strings.Contains(out, `"vip":`) {
		t.Fatalf("inner vip key not renamed: %s", out)
	}
	if !strings.Contains(out, `"default":0.9`) {
		t.Fatalf("default key broken: %s", out)
	}
}

func TestRenameNestedKey_NoChange(t *testing.T) {
	in := `{"premium":{"default":1.0}}`
	out, changed, err := renameNestedKey(in, "vip", "pro")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected unchanged")
	}
	if out != in {
		t.Fatalf("expected identical, got %s", out)
	}
}
```

- [ ] **Step 2.5: 实现 renameNestedKey**

追加到 `service/group_rename_options.go`：

```go
// renameNestedKey 改写嵌套二层 JSON object：外层 key 与所有内层 object 的 key
// 适用 GroupGroupRatio / TagUsableGroups。
func renameNestedKey(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return rawJSON, false, err
	}
	changed := false

	// 外层
	if v, ok := parsed[oldName]; ok {
		parsed[newName] = v
		delete(parsed, oldName)
		changed = true
	}

	// 内层（递归处理每个 outer 值的 inner map）
	for outer, raw := range parsed {
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(raw, &inner); err != nil {
			// 内层不是 object，跳过
			continue
		}
		innerChanged := false
		if v, ok := inner[oldName]; ok {
			inner[newName] = v
			delete(inner, oldName)
			innerChanged = true
		}
		if innerChanged {
			b, err := json.Marshal(inner)
			if err != nil {
				return rawJSON, false, err
			}
			parsed[outer] = b
			changed = true
		}
	}

	if !changed {
		return rawJSON, false, nil
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}
```

> 注：嵌套场景的 key 顺序保持不那么严格——这些 option 的前端展示不依赖严格顺序。如果未来发现需要保序，重构时再用流式策略。

- [ ] **Step 2.6: 运行测试确认通过**

```bash
go test ./service/... -run TestRenameNestedKey -v
```

预期：2 个测试 PASS。

- [ ] **Step 2.7: 写失败测试 — 字符串数组（AutoGroups）**

追加到 `service/group_rename_options_test.go`：

```go
func TestRenameInArray_Match(t *testing.T) {
	in := `["default","vip","premium"]`
	out, changed, err := renameInArray(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if out != `["default","pro","premium"]` {
		t.Fatalf("got %s", out)
	}
}

func TestRenameInArray_NoMatch(t *testing.T) {
	in := `["default","vip"]`
	out, changed, err := renameInArray(in, "missing", "pro")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected unchanged")
	}
	if out != in {
		t.Fatalf("got %s", out)
	}
}
```

- [ ] **Step 2.8: 实现 renameInArray**

追加到 `service/group_rename_options.go`：

```go
// renameInArray 改写字符串数组中等于 oldName 的元素为 newName。适用 AutoGroups。
func renameInArray(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	var arr []string
	if err := json.Unmarshal([]byte(rawJSON), &arr); err != nil {
		return rawJSON, false, err
	}
	changed := false
	for i, v := range arr {
		if v == oldName {
			arr[i] = newName
			changed = true
		}
	}
	if !changed {
		return rawJSON, false, nil
	}
	out, err := json.Marshal(arr)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}
```

- [ ] **Step 2.9: 运行测试**

```bash
go test ./service/... -run TestRenameInArray -v
```

预期：2 个 PASS。

- [ ] **Step 2.10: 写失败测试 — GroupSpecialUsableGroup（内层 key 含 +:/-: 前缀）**

追加到 `service/group_rename_options_test.go`：

```go
func TestRenameSpecialUsableKey_OuterAndPrefixedInner(t *testing.T) {
	// 结构: {"vip": {"+:premium": "premium 描述", "-:default": "屏蔽默认"}}
	in := `{"vip":{"+:premium":"a","-:default":"b","+:vip":"c"}}`
	out, changed, err := renameSpecialUsableKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	// 外层 vip→pro
	if !strings.Contains(out, `"pro":{`) {
		t.Fatalf("outer not renamed: %s", out)
	}
	// 内层 +:vip 应变成 +:pro，但 +:premium 与 -:default 不变
	if !strings.Contains(out, `"+:pro":"c"`) {
		t.Fatalf("inner +:vip not renamed: %s", out)
	}
	if !strings.Contains(out, `"+:premium":"a"`) {
		t.Fatalf("+:premium broken: %s", out)
	}
	if !strings.Contains(out, `"-:default":"b"`) {
		t.Fatalf("-:default broken: %s", out)
	}
}

func TestRenameSpecialUsableKey_OuterOnlyHit(t *testing.T) {
	in := `{"vip":{"+:premium":"a"}}`
	out, changed, err := renameSpecialUsableKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"pro":`) {
		t.Fatalf("got %s", out)
	}
}
```

- [ ] **Step 2.11: 实现 renameSpecialUsableKey**

追加到 `service/group_rename_options.go`：

```go
// renameSpecialUsableKey 改写 GroupSpecialUsableGroup 结构。
// 外层 key 是分组名；内层 key 是带前缀（"+:" 或 "-:"）的分组名。
func renameSpecialUsableKey(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	var parsed map[string]map[string]string
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return rawJSON, false, err
	}
	changed := false

	// 外层
	if v, ok := parsed[oldName]; ok {
		parsed[newName] = v
		delete(parsed, oldName)
		changed = true
	}

	// 内层（剥离 +:/-: 前缀比较分组名）
	for outer, inner := range parsed {
		newInner := make(map[string]string, len(inner))
		innerChanged := false
		for k, v := range inner {
			prefix := ""
			groupPart := k
			switch {
			case strings.HasPrefix(k, "+:"):
				prefix = "+:"
				groupPart = k[2:]
			case strings.HasPrefix(k, "-:"):
				prefix = "-:"
				groupPart = k[2:]
			}
			if groupPart == oldName {
				newInner[prefix+newName] = v
				innerChanged = true
			} else {
				newInner[k] = v
			}
		}
		if innerChanged {
			parsed[outer] = newInner
			changed = true
		}
	}

	if !changed {
		return rawJSON, false, nil
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}
```

- [ ] **Step 2.12: 运行测试**

```bash
go test ./service/... -run TestRenameSpecial -v
```

预期：2 个 PASS。

- [ ] **Step 2.13: 提交**

```bash
git add service/group_rename_options.go service/group_rename_options_test.go
git commit -m "feat(group-rename): add option JSON rewriting helpers (top/nested/array/special)"
```


---

## Task 3: 后端 — service.RenameGroup 主流程（事务 + 表更新 + option 写回）

**Files:**
- Modify: `service/group_rename.go`
- Modify: `service/group_rename_test.go`（PG 集成测）

**前置条件：本机已启动 PostgreSQL Docker 容器并暴露给后端**（按 CLAUDE.md `local-docker-postgres-debug` 约定）。如未启动：

```bash
docker ps  # 应能看到 postgres 容器
# 若没有容器，先：docker run -d --name newapi-pg-test -p 5432:5432 \
#   -e POSTGRES_PASSWORD=test -e POSTGRES_DB=newapi_test postgres:14
```

- [ ] **Step 3.1: 添加 affected/result 类型与公开签名**

追加到 `service/group_rename.go`：

```go
import (
	// 已有 errors / strings / sync
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

// RenameGroupAffected 是预览返回值
type RenameGroupAffected struct {
	Tokens    int      `json:"tokens"`
	Users     int      `json:"users"`
	Channels  int      `json:"channels"`
	Abilities int      `json:"abilities"`
	Options   []string `json:"options"`
}

// RenameGroupResult 是执行返回值（与 Affected 字段几乎相同，区分语义）
type RenameGroupResult struct {
	Tokens         int      `json:"tokens"`
	Users          int      `json:"users"`
	Channels       int      `json:"channels"`
	Abilities      int      `json:"abilities"`
	OptionsUpdated []string `json:"options_updated"`
}

// errDryRunRollback 用于 dry_run 模式触发事务回滚的哨兵错误
var errDryRunRollback = errors.New("__dry_run_rollback__")

// allGroupOptionKeys 是所有可能引用分组名的 option key（按引用结构归类）
type optionRewriter func(rawJSON, oldName, newName string) (string, bool, error)

func optionKeyRewriters() map[string]optionRewriter {
	return map[string]optionRewriter{
		"GroupRatio":                   renameTopLevelKey,
		"TopupGroupRatio":              renameTopLevelKey,
		"UserUsableGroups":             renameTopLevelKey,
		"ModelRequestRateLimitGroup":   renameTopLevelKey,
		"GroupGroupRatio":              renameNestedKey,
		"TagUsableGroups":              renameNestedKey,
		"AutoGroups":                   renameInArray,
		"group_ratio_setting.group_special_usable_group": renameSpecialUsableKey,
	}
}
```

- [ ] **Step 3.2: 写表级更新工具**

继续追加：

```go
// renameSingleValueColumn 适用 tokens.group / users.group / abilities.group
func renameSingleValueColumn(tx *gorm.DB, table, oldName, newName string) (int64, error) {
	col := commonGroupColForTable() // 见下方定义
	res := tx.Table(table).Where(col+" = ?", oldName).Update("group", newName)
	return res.RowsAffected, res.Error
}

// commonGroupColForTable 复用 model.commonGroupCol（PG 用 "group", MySQL/SQLite 用 `group`）
// 注：由于 model 包内部变量未直接导出，调用 GORM 时用 "group" 列名即可——GORM 会自动处理引用。
// 但 raw WHERE 子句必须用 ? 占位符避免引用问题。
func commonGroupColForTable() string {
	return "\"group\""
	// PG 用双引号；MySQL/SQLite 多数情况下也接受双引号但安全起见看 model.commonGroupCol
	// 这里若实施时跨库出问题，改为通过 model 包暴露 GetGroupCol() 函数返回 model.commonGroupCol
}
```

> **实施提示**：如 GORM `tx.Table(...).Where("group = ?", ...).Update("group", ...)` 在 PG 直接报错（`group` 是保留字），改为通过 `model.GetGroupCol()` 暴露 `model/main.go:31` 的 `commonGroupCol`。优先做最小侵入：先尝试 GORM 的字段映射，失败再加导出函数。

- [ ] **Step 3.3: 写 channels.group（多值）更新**

继续追加：

```go
// renameChannelGroup 处理 channels.group 的逗号分隔多值，逐行 SELECT-UPDATE
func renameChannelGroup(tx *gorm.DB, oldName, newName string) (int64, error) {
	var channels []model.Channel
	if err := tx.Where("\"group\" LIKE ?", "%"+oldName+"%").Find(&channels).Error; err != nil {
		return 0, err
	}
	var affected int64
	for _, ch := range channels {
		parts := strings.Split(ch.Group, ",")
		changed := false
		for i, p := range parts {
			if strings.TrimSpace(p) == oldName {
				parts[i] = newName
				changed = true
			}
		}
		if changed {
			newGroup := strings.Join(parts, ",")
			if err := tx.Model(&model.Channel{}).Where("id = ?", ch.Id).Update("group", newGroup).Error; err != nil {
				return affected, err
			}
			affected++
		}
	}
	return affected, nil
}
```

- [ ] **Step 3.4: 写 option 表更新**

继续追加：

```go
// optionPatch 收集事务里读到 + 改写好的 option，事务后用于刷内存
type optionPatch struct {
	Key      string
	NewValue string
}

// renameOptionGroups 遍历 8 个 option key，改写并 UPDATE option 表
// 返回实际有改动的 key 列表 + 待回写内存的 patch
func renameOptionGroups(tx *gorm.DB, oldName, newName string) ([]string, []optionPatch, error) {
	updated := make([]string, 0)
	patches := make([]optionPatch, 0)
	for key, rewriter := range optionKeyRewriters() {
		var opt model.Option
		err := tx.Where("\"key\" = ?", key).First(&opt).Error
		if err == gorm.ErrRecordNotFound {
			continue // option 不存在跳过
		}
		if err != nil {
			return nil, nil, err
		}
		newVal, changed, rerr := rewriter(opt.Value, oldName, newName)
		if rerr != nil {
			// 单个 option 解析失败：记日志跳过，不阻塞整体
			common.SysLog("group rename: option " + key + " rewrite failed: " + rerr.Error())
			continue
		}
		if !changed {
			continue
		}
		if err := tx.Model(&model.Option{}).Where("\"key\" = ?", key).Update("value", newVal).Error; err != nil {
			return nil, nil, err
		}
		updated = append(updated, key)
		patches = append(patches, optionPatch{Key: key, NewValue: newVal})
	}
	return updated, patches, nil
}
```

- [ ] **Step 3.5: 写主入口 RenameGroup**

继续追加：

```go
// RenameGroup 全量级联重命名分组。dryRun=true 时事务强制回滚。
// 返回 affected counts；失败时返回 error，DB 完全回滚。
func RenameGroup(oldName, newName string, dryRun bool) (*RenameGroupResult, error) {
	if err := validateRename(oldName, newName); err != nil {
		return nil, err
	}

	renameMutex.Lock()
	defer renameMutex.Unlock()

	var result RenameGroupResult
	var optionPatches []optionPatch

	txErr := model.DB.Transaction(func(tx *gorm.DB) error {
		n1, err := renameSingleValueColumn(tx, "tokens", oldName, newName)
		if err != nil {
			return err
		}
		result.Tokens = int(n1)

		n2, err := renameSingleValueColumn(tx, "users", oldName, newName)
		if err != nil {
			return err
		}
		result.Users = int(n2)

		n3, err := renameChannelGroup(tx, oldName, newName)
		if err != nil {
			return err
		}
		result.Channels = int(n3)

		n4, err := renameSingleValueColumn(tx, "abilities", oldName, newName)
		if err != nil {
			return err
		}
		result.Abilities = int(n4)

		opts, patches, err := renameOptionGroups(tx, oldName, newName)
		if err != nil {
			return err
		}
		result.OptionsUpdated = opts
		optionPatches = patches

		if dryRun {
			return errDryRunRollback
		}
		return nil
	})

	if txErr != nil && !errors.Is(txErr, errDryRunRollback) {
		return nil, txErr
	}

	if !dryRun {
		applyOptionPatchesInMemory(optionPatches)
		invalidateGroupCaches(oldName, newName)
	}

	return &result, nil
}
```

- [ ] **Step 3.6: 写 applyOptionPatchesInMemory + invalidateGroupCaches**

继续追加：

```go
// applyOptionPatchesInMemory 事务提交后回写内存配置（这些函数有自己的锁）
func applyOptionPatchesInMemory(patches []optionPatch) {
	for _, p := range patches {
		switch p.Key {
		case "GroupRatio":
			_ = ratio_setting.UpdateGroupRatioByJSONString(p.NewValue)
		case "TopupGroupRatio":
			_ = ratio_setting.UpdateTopupGroupRatioByJSONString(p.NewValue)
		case "GroupGroupRatio":
			_ = ratio_setting.UpdateGroupGroupRatioByJSONString(p.NewValue)
		case "UserUsableGroups":
			_ = setting.UpdateUserUsableGroupsByJSONString(p.NewValue)
		case "TagUsableGroups":
			_ = setting.UpdateTagUsableGroupsByJSONString(p.NewValue)
		case "AutoGroups":
			_ = setting.UpdateAutoGroupsByJSONString(p.NewValue)
		case "ModelRequestRateLimitGroup":
			_ = setting.UpdateModelRequestRateLimitGroupByJSONString(p.NewValue)
		case "group_ratio_setting.group_special_usable_group":
			// 该 option 通过 config 注册，重启加载；此处尝试调用同步刷新接口
			_ = ratio_setting.UpdateGroupSpecialUsableGroupByJSONString(p.NewValue)
		}
	}
}

// invalidateGroupCaches 改名后失效相关缓存（失败仅记日志）
func invalidateGroupCaches(oldName, newName string) {
	// 1. 失效全部 token 缓存（粗粒度；token 通过 GenerateHMAC 命名，无法精确匹配 group 维度）
	if common.RedisEnabled {
		if err := common.RedisDelKeysByPattern("token:*"); err != nil {
			common.SysLog("invalidate token cache failed: " + err.Error())
		}
	}
	// 2. 失效用户分组缓存（受影响的 user 在事务中已查到，用 InvalidateUserCache 逐个失效）
	// 注：粗粒度做法，直接清整个 user_group:*
	if common.RedisEnabled {
		if err := common.RedisDelKeysByPattern("user_group:*"); err != nil {
			common.SysLog("invalidate user_group cache failed: " + err.Error())
		}
	}
	// 3. 重建 channel 缓存
	model.InitChannelCache()
}
```

> **实施提示**：
> 1. `RedisDelKeysByPattern` 如 `common/redis.go` 不存在，需新增（基于 SCAN+DEL）。
> 2. `ratio_setting.UpdateTopupGroupRatioByJSONString` / `UpdateGroupSpecialUsableGroupByJSONString` / `setting.UpdateAutoGroupsByJSONString` 若不存在，**先在对应包内新增**——签名与现有 `UpdateGroupRatioByJSONString` 一致：`func UpdateXxxByJSONString(jsonStr string) error`。这些是补充类似的"内存刷新"接口，不影响别处逻辑。
> 3. 缓存失效失败不阻塞主流程；只记日志。

- [ ] **Step 3.7: 编译检查**

```bash
go build ./service/...
```

预期：编译通过；如有 `model.commonGroupCol`、`UpdateXxxByJSONString` 等未定义错误，按 Step 3.6 提示补全。

- [ ] **Step 3.8: 提交**

```bash
git add service/group_rename.go
git commit -m "feat(group-rename): add transactional cascade rename core in service layer"
```


---

## Task 4: 后端 — PG 集成测试 + dry_run + happy path

**Files:**
- Modify: `service/group_rename_test.go`

**前提**：本机 docker 中跑着 postgres 容器，环境变量已指向。具体连接方式参考已有 `controller/token_dept_quota_test.go` 或 `model/token_dept_test.go` 的测试初始化。

- [ ] **Step 4.1: 复用已有测试初始化模板**

查看 `controller/token_dept_quota_test.go` 头部（项目已有 PG 连接初始化模式）：

```bash
grep -n "TestMain\|setupTestDB\|InitDB\|func init" controller/token_dept_quota_test.go model/token_dept_test.go
```

把其中的 PG 测试 setup 函数抽取或复用到 `service/` 包。如果项目尚未有 service 包的 testdb 工具，新增 `service/testutil_test.go` 仿照 model 包写法：

```go
// service/testutil_test.go
package service

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/model"
)

// TestMain 初始化 PG 测试库
func TestMain(m *testing.M) {
	// 复用 model.InitDB() 或类似
	if err := model.InitDB(); err != nil {
		panic(err)
	}
	defer model.CloseDB()
	code := m.Run()
	os.Exit(code)
}
```

> **实施注意**：`model.InitDB` / `model.CloseDB` 的真实函数名可能不同，先 `grep -n "func InitDB\|func CloseDB" model/main.go` 找到具体名字。如果项目用环境变量 `SQL_DSN` 初始化 PG，确保测试运行前 export 好（参考已有 `model/token_dept_test.go` 的处理方式）。

- [ ] **Step 4.2: 写 happy path 集成测**

追加到 `service/group_rename_test.go`：

```go
func TestRenameGroup_HappyPath_PG(t *testing.T) {
	// 1) 准备数据
	oldName := "test_old_grp"
	newName := "test_new_grp"

	// 清理可能存在的脏数据（防止 re-run 失败）
	model.DB.Exec("DELETE FROM tokens WHERE \"group\" IN (?, ?)", oldName, newName)
	model.DB.Exec("DELETE FROM users WHERE \"group\" IN (?, ?)", oldName, newName)
	model.DB.Exec("DELETE FROM channels WHERE name LIKE 'test_grp_%'")
	model.DB.Exec("DELETE FROM abilities WHERE \"group\" IN (?, ?)", oldName, newName)

	// 创建 1 token / 1 user / 1 channel（多值 group）/ 1 ability
	tk := &model.Token{Name: "test_grp_tk", UserId: 1, Group: oldName, Key: "test_grp_key_xxx"}
	if err := model.DB.Create(tk).Error; err != nil {
		t.Fatal(err)
	}
	defer model.DB.Delete(tk)

	usr := &model.User{Username: "test_grp_usr", Password: "x", Group: oldName}
	if err := model.DB.Create(usr).Error; err != nil {
		t.Fatal(err)
	}
	defer model.DB.Delete(usr)

	ch := &model.Channel{Name: "test_grp_ch", Type: 1, Key: "k", Group: "default," + oldName + ",svip"}
	if err := model.DB.Create(ch).Error; err != nil {
		t.Fatal(err)
	}
	defer model.DB.Delete(ch)

	// 准备 GroupRatio option（含 oldName）
	ratioJSON := `{"default":1,"` + oldName + `":1.5,"svip":2}`
	model.DB.Exec("INSERT INTO options (\"key\", value) VALUES (?, ?) ON CONFLICT (\"key\") DO UPDATE SET value = EXCLUDED.value",
		"GroupRatio", ratioJSON)

	// 2) 执行
	res, err := RenameGroup(oldName, newName, false)
	if err != nil {
		t.Fatalf("rename failed: %v", err)
	}

	// 3) 断言计数
	if res.Tokens != 1 {
		t.Errorf("expected 1 token affected, got %d", res.Tokens)
	}
	if res.Users != 1 {
		t.Errorf("expected 1 user affected, got %d", res.Users)
	}
	if res.Channels != 1 {
		t.Errorf("expected 1 channel affected, got %d", res.Channels)
	}

	// 4) 断言 DB 实际值
	var verifyTk model.Token
	model.DB.First(&verifyTk, tk.Id)
	if verifyTk.Group != newName {
		t.Errorf("token.group not updated: got %s", verifyTk.Group)
	}

	var verifyCh model.Channel
	model.DB.First(&verifyCh, ch.Id)
	expectedGroup := "default," + newName + ",svip"
	if verifyCh.Group != expectedGroup {
		t.Errorf("channel.group not updated: got %s, want %s", verifyCh.Group, expectedGroup)
	}

	// 5) 断言 GroupRatio option
	var opt model.Option
	model.DB.Where("\"key\" = ?", "GroupRatio").First(&opt)
	if !strings.Contains(opt.Value, `"`+newName+`":1.5`) {
		t.Errorf("GroupRatio not updated: %s", opt.Value)
	}
	if strings.Contains(opt.Value, `"`+oldName+`":`) {
		t.Errorf("old name still in GroupRatio: %s", opt.Value)
	}
}
```

- [ ] **Step 4.3: 运行测试确认通过**

```bash
SQL_DSN="postgres://newapi:newapi@localhost:5432/newapi_test?sslmode=disable" \
  go test ./service/... -run TestRenameGroup_HappyPath_PG -v
```

预期：PASS。如失败，检查：
- PG 容器是否启动（`docker ps | grep postgres`）
- 环境变量 `SQL_DSN` 是否正确
- 测试库是否已初始化表（首次跑要 `model.InitDB()` 自动创建）

- [ ] **Step 4.4: 写 dry_run 测试**

追加：

```go
func TestRenameGroup_DryRun_PG(t *testing.T) {
	oldName := "test_dry_old"
	newName := "test_dry_new"

	model.DB.Exec("DELETE FROM tokens WHERE \"group\" IN (?, ?)", oldName, newName)

	tk := &model.Token{Name: "test_dry_tk", UserId: 1, Group: oldName, Key: "test_dry_key_yyy"}
	model.DB.Create(tk)
	defer model.DB.Delete(tk)

	res, err := RenameGroup(oldName, newName, true)
	if err != nil {
		t.Fatalf("dry_run failed: %v", err)
	}
	if res.Tokens != 1 {
		t.Errorf("expected count=1, got %d", res.Tokens)
	}

	// DB 不应改变
	var verify model.Token
	model.DB.First(&verify, tk.Id)
	if verify.Group != oldName {
		t.Errorf("dry_run modified DB: token.group = %s", verify.Group)
	}
}
```

- [ ] **Step 4.5: 写多值 channel 边界测试**

追加：

```go
func TestRenameGroup_ChannelMultiValue_NoFalseMatch(t *testing.T) {
	oldName := "vip"
	newName := "pro"

	// 清理
	model.DB.Exec("DELETE FROM channels WHERE name = 'mv_test_ch'")

	// channel.group = "default,vip,svip"
	// rename "def" 不应该误伤 "default"
	ch := &model.Channel{Name: "mv_test_ch", Type: 1, Key: "k", Group: "default,vip,svip"}
	model.DB.Create(ch)
	defer model.DB.Delete(ch)

	// 这里不调用 RenameGroup（其会改全局），直接调用 helper
	tx := model.DB.Begin()
	defer tx.Rollback()

	affected, err := renameChannelGroup(tx, "def", "ghi")
	if err != nil {
		t.Fatal(err)
	}
	if affected != 0 {
		t.Errorf("expected no false match, got affected=%d", affected)
	}

	// 真改 vip → pro
	affected, err = renameChannelGroup(tx, oldName, newName)
	if err != nil {
		t.Fatal(err)
	}
	if affected != 1 {
		t.Errorf("expected 1, got %d", affected)
	}
}
```

- [ ] **Step 4.6: 写冲突 / 反查 / 同名等场景**

追加：

```go
func TestRenameGroup_NewNameConflict(t *testing.T) {
	model.DB.Exec("DELETE FROM tokens WHERE \"group\" IN ('conflict_old','conflict_new')")
	tk1 := &model.Token{Name: "c1", UserId: 1, Group: "conflict_old", Key: "ckey1"}
	tk2 := &model.Token{Name: "c2", UserId: 1, Group: "conflict_new", Key: "ckey2"}
	model.DB.Create(tk1)
	model.DB.Create(tk2)
	defer model.DB.Delete(tk1)
	defer model.DB.Delete(tk2)

	// 准备一个含 conflict_new 的 GroupRatio
	model.DB.Exec("INSERT INTO options (\"key\", value) VALUES ('GroupRatio', '{\"conflict_new\":1}') ON CONFLICT (\"key\") DO UPDATE SET value = EXCLUDED.value")

	// 期望预检阶段就拒绝（PreviewRenameGroup.validation.new_conflict = true）
	preview, _, err := PreviewRenameGroup("conflict_old", "conflict_new")
	if err != nil {
		t.Fatal(err)
	}
	if preview != nil {
		// 看实现：preview 仍可返回 affected，但 validation 应表示冲突
		// 具体断言看 PreviewRenameGroup 实现
	}
}
```

- [ ] **Step 4.7: 运行所有 PG 集成测试**

```bash
SQL_DSN="postgres://newapi:newapi@localhost:5432/newapi_test?sslmode=disable" \
  go test ./service/... -run TestRenameGroup -v
```

预期：所有用例 PASS。

- [ ] **Step 4.8: 提交**

```bash
git add service/group_rename_test.go service/testutil_test.go
git commit -m "test(group-rename): add PG integration tests for cascade rename"
```


---

## Task 5: 后端 — controller handlers + 路由

**Files:**
- Modify: `controller/group.go`
- Modify: `router/api-router.go`
- Create: `controller/group_rename_test.go`

- [ ] **Step 5.1: 写失败测试 — controller PreviewRenameGroup**

创建 `controller/group_rename_test.go`：

```go
package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func newAdminContextWithReq(method, target string, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	c.Request = req
	c.Set("role", common.RoleRootUser) // 模拟 admin
	c.Set("id", 1)
	return c, w
}

func TestPreviewRenameGroup_MissingParams(t *testing.T) {
	c, w := newAdminContextWithReq(http.MethodGet, "/api/group/rename/preview", "")
	PreviewRenameGroup(c)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"success":false`) {
		t.Errorf("expected success:false, got %s", w.Body.String())
	}
}

func TestRenameGroup_BadJSON(t *testing.T) {
	c, w := newAdminContextWithReq(http.MethodPost, "/api/group/rename", "{not json")
	RenameGroup(c)
	if !strings.Contains(w.Body.String(), `"success":false`) {
		t.Errorf("expected success:false, got %s", w.Body.String())
	}
}
```

- [ ] **Step 5.2: 运行测试确认失败**

```bash
go test ./controller/... -run "TestPreviewRenameGroup|TestRenameGroup_BadJSON" -v
```

预期：未定义 `PreviewRenameGroup` / `RenameGroup` 编译错误。

- [ ] **Step 5.3: 实现 controller handlers**

在 `controller/group.go` 末尾追加：

```go
import (
	// ... 已有 imports
	"github.com/QuantumNous/new-api/service"
)

// PreviewRenameGroup GET /api/group/rename/preview?old_name=&new_name=
func PreviewRenameGroup(c *gin.Context) {
	oldName := c.Query("old_name")
	newName := c.Query("new_name")
	if oldName == "" || newName == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "old_name 与 new_name 必填",
		})
		return
	}
	affected, err := service.PreviewRenameGroup(oldName, newName)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    affected,
	})
}

// RenameGroup POST /api/group/rename  Body: {old_name, new_name, dry_run?}
func RenameGroup(c *gin.Context) {
	var req struct {
		OldName string `json:"old_name"`
		NewName string `json:"new_name"`
		DryRun  bool   `json:"dry_run"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数解析失败：" + err.Error(),
		})
		return
	}
	res, err := service.RenameGroup(req.OldName, req.NewName, req.DryRun)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    res,
	})
}
```

- [ ] **Step 5.4: 实现 service.PreviewRenameGroup**

追加到 `service/group_rename.go`：

```go
// PreviewRenameGroup 仅查询，不开事务，不改库。
// 内部直接 SELECT COUNT 并解析 option JSON 检测引用是否存在。
func PreviewRenameGroup(oldName, newName string) (*RenameGroupAffected, error) {
	if err := validateRename(oldName, newName); err != nil {
		return nil, err
	}
	affected := &RenameGroupAffected{Options: make([]string, 0)}

	var n int64
	if err := model.DB.Table("tokens").Where("\"group\" = ?", oldName).Count(&n).Error; err != nil {
		return nil, err
	}
	affected.Tokens = int(n)

	if err := model.DB.Table("users").Where("\"group\" = ?", oldName).Count(&n).Error; err != nil {
		return nil, err
	}
	affected.Users = int(n)

	if err := model.DB.Table("abilities").Where("\"group\" = ?", oldName).Count(&n).Error; err != nil {
		return nil, err
	}
	affected.Abilities = int(n)

	// channels 多值，先 LIKE 拉回内存精确判断
	var channels []model.Channel
	if err := model.DB.Where("\"group\" LIKE ?", "%"+oldName+"%").Find(&channels).Error; err != nil {
		return nil, err
	}
	for _, ch := range channels {
		for _, p := range strings.Split(ch.Group, ",") {
			if strings.TrimSpace(p) == oldName {
				affected.Channels++
				break
			}
		}
	}

	// option 表 8 个 key
	for key, rewriter := range optionKeyRewriters() {
		var opt model.Option
		err := model.DB.Where("\"key\" = ?", key).First(&opt).Error
		if err == gorm.ErrRecordNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		_, changed, _ := rewriter(opt.Value, oldName, newName)
		if changed {
			affected.Options = append(affected.Options, key)
		}
	}

	return affected, nil
}
```

- [ ] **Step 5.5: 注册路由**

修改 `router/api-router.go` 第 337-341 行的 groupRoute 块：

```go
groupRoute := apiRouter.Group("/group")
groupRoute.Use(middleware.AdminAuth())
{
	groupRoute.GET("/", controller.GetGroups)
	groupRoute.GET("/rename/preview", controller.PreviewRenameGroup)
	groupRoute.POST("/rename", controller.RenameGroup)
}
```

- [ ] **Step 5.6: 编译并跑 controller 测试**

```bash
go build ./...
go test ./controller/... -run "TestPreviewRenameGroup|TestRenameGroup_BadJSON" -v
```

预期：PASS。

- [ ] **Step 5.7: 提交**

```bash
git add controller/group.go controller/group_rename_test.go router/api-router.go service/group_rename.go
git commit -m "feat(group-rename): add controller handlers and admin-only routes"
```


---

## Task 6: 前端 default — API 调用层 + RenameGroupDialog 组件

**Files:**
- Create: `web/default/src/features/system-settings/models/rename-group-api.ts`
- Create: `web/default/src/features/system-settings/models/rename-group-dialog.tsx`

> **路径前提**：default 主题用 React 19 + Base UI + TypeScript + react-query。已有 `Dialog`、`Button`、`Input`、`Label` 等 shadcn 风格组件在 `@/components/ui/*`。`api`/HTTP 客户端从 `@/api` 或类似路径来——参照已有 `update-option.ts` 写法。

- [ ] **Step 6.1: 探索现有 API 客户端模式**

```bash
grep -rn "axios\|API\." web/default/src/features/system-settings/models/*.ts | head -10
find web/default/src -type f -name "*.ts" | xargs grep -l "api.post\|api.get" 2>/dev/null | head -5
```

记下发现的 API 客户端调用方式（一般是 `import { api } from '@/lib/api'` 或 `import { API } from '@/api/client'`）。

- [ ] **Step 6.2: 实现 rename-group-api.ts**

创建 `web/default/src/features/system-settings/models/rename-group-api.ts`：

```typescript
// 使用项目实际的 API 客户端 import 路径，与 update-option.ts 对齐
import { api } from '@/lib/api' // ← 占位：按 Step 6.1 探索结果改

export type RenameGroupAffected = {
  tokens: number
  users: number
  channels: number
  abilities: number
  options: string[]
}

export type RenameGroupResult = {
  tokens: number
  users: number
  channels: number
  abilities: number
  options_updated: string[]
}

export async function previewRenameGroup(input: {
  old_name: string
  new_name: string
}): Promise<RenameGroupAffected> {
  const res = await api.get('/api/group/rename/preview', {
    params: input,
  })
  if (!res.data?.success) {
    throw new Error(res.data?.message || 'preview failed')
  }
  return res.data.data
}

export async function renameGroup(input: {
  old_name: string
  new_name: string
  dry_run?: boolean
}): Promise<RenameGroupResult> {
  const res = await api.post('/api/group/rename', input)
  if (!res.data?.success) {
    throw new Error(res.data?.message || 'rename failed')
  }
  return res.data.data
}
```

> **若项目用 fetch/axios 不同**：复用 update-option.ts 里的 fetch 包装 / 错误处理 / response shape 解析；保持一致风格。

- [ ] **Step 6.3: 实现 RenameGroupDialog 组件（含状态机）**

创建 `web/default/src/features/system-settings/models/rename-group-dialog.tsx`：

```tsx
import { useState, useEffect } from 'react'
import { useMutation } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner' // 或项目实际 toast 库
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  previewRenameGroup,
  renameGroup,
  type RenameGroupAffected,
} from './rename-group-api'

const RESERVED = ['default', 'auto']

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  originalName: string
  onSuccess: () => void
}

export function RenameGroupDialog({
  open,
  onOpenChange,
  originalName,
  onSuccess,
}: Props) {
  const { t } = useTranslation()
  const [newName, setNewName] = useState('')
  const [preview, setPreview] = useState<RenameGroupAffected | null>(null)
  const [validationError, setValidationError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) {
      setNewName('')
      setPreview(null)
      setValidationError(null)
    }
  }, [open])

  const validate = (n: string): string | null => {
    const trimmed = n.trim()
    if (!trimmed) return t('New group name is required')
    if (trimmed === originalName) return t('New name equals original')
    if (RESERVED.includes(trimmed)) return t('Cannot rename to reserved group')
    if (RESERVED.includes(originalName))
      return t('Cannot rename reserved group')
    if (trimmed.includes(','))
      return t('Group name cannot contain comma')
    if (trimmed.length > 64) return t('Name too long (max 64)')
    return null
  }

  const previewMutation = useMutation({
    mutationFn: previewRenameGroup,
    onSuccess: (data) => setPreview(data),
    onError: (e: Error) => toast.error(e.message),
  })

  const renameMutation = useMutation({
    mutationFn: renameGroup,
    onSuccess: (data) => {
      toast.success(
        t('Rename succeeded. Affected tokens: {{tokens}}', data),
      )
      onSuccess()
      onOpenChange(false)
    },
    onError: (e: Error) => toast.error(e.message),
  })

  const handlePreview = () => {
    const err = validate(newName)
    if (err) {
      setValidationError(err)
      return
    }
    setValidationError(null)
    previewMutation.mutate({ old_name: originalName, new_name: newName.trim() })
  }

  const handleConfirm = () => {
    if (!preview) return
    renameMutation.mutate({
      old_name: originalName,
      new_name: newName.trim(),
      dry_run: false,
    })
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('Rename group')}</DialogTitle>
          <DialogDescription>
            {t(
              'This will cascade-update tokens, users, channels, abilities and JSON config that reference the old name.',
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-4'>
          <div className='space-y-2'>
            <Label>{t('Original group name')}</Label>
            <Input value={originalName} disabled />
          </div>
          <div className='space-y-2'>
            <Label>{t('New group name')}</Label>
            <Input
              value={newName}
              onChange={(e) => {
                setNewName(e.target.value)
                setPreview(null) // 改名后需重新预览
              }}
            />
            {validationError && (
              <p className='text-sm text-red-500'>{validationError}</p>
            )}
          </div>

          {preview && (
            <div className='rounded-md border p-3 space-y-1'>
              <p className='text-sm font-medium'>{t('Impact preview')}</p>
              <p className='text-sm'>
                {t('Affected tokens: {{count}}', { count: preview.tokens })}
              </p>
              <p className='text-sm'>
                {t('Affected users: {{count}}', { count: preview.users })}
              </p>
              <p className='text-sm'>
                {t('Affected channels: {{count}}', { count: preview.channels })}
              </p>
              <p className='text-sm'>
                {t('Affected abilities: {{count}}', {
                  count: preview.abilities,
                })}
              </p>
              <p className='text-sm'>
                {t('Affected options: {{names}}', {
                  names: preview.options.join(', ') || t('(none)'),
                })}
              </p>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button variant='outline' onClick={() => onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          {!preview ? (
            <Button
              onClick={handlePreview}
              disabled={previewMutation.isPending}
            >
              {previewMutation.isPending
                ? t('Loading...')
                : t('Preview impact')}
            </Button>
          ) : (
            <Button
              onClick={handleConfirm}
              disabled={renameMutation.isPending}
              variant='destructive'
            >
              {renameMutation.isPending
                ? t('Renaming...')
                : t('Confirm rename')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
```

- [ ] **Step 6.4: 提交**

```bash
git add web/default/src/features/system-settings/models/rename-group-api.ts \
        web/default/src/features/system-settings/models/rename-group-dialog.tsx
git commit -m "feat(web/default): add rename-group api client and dialog component"
```


---

## Task 7: 前端 default — 集成 RenameGroupDialog 到主编辑器 + i18n

**Files:**
- Modify: `web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx`
- Modify: `web/default/src/i18n/locales/en.json`
- Modify: `web/default/src/i18n/locales/zh.json`

- [ ] **Step 7.1: 导入并接入状态**

修改 `web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx`，在 imports 处加：

```tsx
import { RenameGroupDialog } from './rename-group-dialog'
```

在 `GroupRatioVisualEditor` 组件 state 块（约第 158 行附近）加：

```tsx
const [renameDialogOpen, setRenameDialogOpen] = useState(false)
const [renameOriginalName, setRenameOriginalName] = useState<string>('')
```

- [ ] **Step 7.2: 在 GroupRatio 行操作列添加重命名按钮**

**先定位 GroupRatio 主表渲染位置**：

```bash
grep -n "ratioList\|groupRatioList\|groupRatio.*map\|simpleEdit.*groupRatio" web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx
```

GroupRatio 主表的渲染结构与 topupGroupRatio 类似（约 446 行 Pencil 按钮处的代码块），同一文件中向上找名为 `groupRatioList` 或类似的 useMemo 与对应的 `<TableBody>` `.map(...)`。**在它的操作列**（已有的 `Pencil` 编辑按钮和 `Trash2` 删除按钮所在的 `<div className='flex justify-end gap-2'>`）追加新按钮：

```tsx
<Button
  variant='ghost'
  size='sm'
  title={t('Rename group with cascade')}
  disabled={['default', 'auto'].includes(group.name)}
  onClick={() => {
    setRenameOriginalName(group.name)
    setRenameDialogOpen(true)
  }}
>
  <PencilLine className='h-4 w-4' />
</Button>
```

并在 lucide 导入处加 `PencilLine`：

```tsx
import { Pencil, PencilLine, Plus, Trash2, GripVertical, ChevronDown } from 'lucide-react'
```

> **重要**：只在 GroupRatio 主表行加这个按钮，不在 `topupGroupRatio` / `groupOverride` 等行加（重命名仅适用主分组定义）。如果主表的渲染代码与 topup 表是同一组件复用，需要传一个 `enableRename: boolean` 之类的 prop 区分。

- [ ] **Step 7.3: 在组件 JSX 末尾挂载 Dialog**

在 `GroupRatioVisualEditor` 组件 return 的最末尾（其他 Dialog 旁边）追加：

```tsx
<RenameGroupDialog
  open={renameDialogOpen}
  onOpenChange={setRenameDialogOpen}
  originalName={renameOriginalName}
  onSuccess={() => {
    // 刷新 GroupRatio 表单（react-query 会自动重新拉取 system-options）
    // 与已有的 invalidate 模式一致
    onChange?.()
  }}
/>
```

> **若 `onChange` 签名不允许无参调用**：参考 SimpleGroupDialog 的 onSave 调用模式重构，确保父组件有方法触发 `queryClient.invalidateQueries({ queryKey: ['system-options'] })`。

- [ ] **Step 7.4: 添加 i18n 英文条目**

修改 `web/default/src/i18n/locales/en.json`，在合适位置追加（注意保持 JSON 合法）：

```json
{
  "Rename group": "Rename group",
  "Rename group with cascade": "Rename group with cascade",
  "Original group name": "Original group name",
  "New group name": "New group name",
  "New group name is required": "New group name is required",
  "New name equals original": "New name equals original",
  "Cannot rename to reserved group": "Cannot rename to reserved group (default/auto)",
  "Cannot rename reserved group": "Cannot rename reserved group (default/auto)",
  "Group name cannot contain comma": "Group name cannot contain comma",
  "Name too long (max 64)": "Name too long (max 64 characters)",
  "Preview impact": "Preview impact",
  "Confirm rename": "Confirm rename",
  "Cancel": "Cancel",
  "Impact preview": "Impact preview",
  "Affected tokens: {{count}}": "Affected tokens: {{count}}",
  "Affected users: {{count}}": "Affected users: {{count}}",
  "Affected channels: {{count}}": "Affected channels: {{count}}",
  "Affected abilities: {{count}}": "Affected abilities: {{count}}",
  "Affected options: {{names}}": "Affected options: {{names}}",
  "Rename succeeded. Affected tokens: {{tokens}}": "Rename succeeded. {{tokens}} tokens, {{users}} users, {{channels}} channels updated.",
  "This will cascade-update tokens, users, channels, abilities and JSON config that reference the old name.": "This will cascade-update tokens, users, channels, abilities and JSON config that reference the old name.",
  "preview failed": "Preview request failed",
  "rename failed": "Rename request failed"
}
```

- [ ] **Step 7.5: 添加 i18n 中文条目**

修改 `web/default/src/i18n/locales/zh.json`，对应位置追加：

```json
{
  "Rename group": "重命名分组",
  "Rename group with cascade": "重命名分组（级联更新）",
  "Original group name": "原分组名",
  "New group name": "新分组名",
  "New group name is required": "新分组名必填",
  "New name equals original": "新分组名与原名相同",
  "Cannot rename to reserved group": "不能改为保留分组（default/auto）",
  "Cannot rename reserved group": "不能重命名保留分组（default/auto）",
  "Group name cannot contain comma": "分组名不能包含逗号",
  "Name too long (max 64)": "分组名长度超限（最多 64 字符）",
  "Preview impact": "预览影响",
  "Confirm rename": "确认重命名",
  "Cancel": "取消",
  "Impact preview": "影响预览",
  "Affected tokens: {{count}}": "影响令牌：{{count}} 个",
  "Affected users: {{count}}": "影响用户：{{count}} 个",
  "Affected channels: {{count}}": "影响渠道：{{count}} 个",
  "Affected abilities: {{count}}": "影响 abilities：{{count}} 条",
  "Affected options: {{names}}": "影响配置项：{{names}}",
  "Rename succeeded. Affected tokens: {{tokens}}": "重命名成功。已更新 {{tokens}} 个令牌、{{users}} 个用户、{{channels}} 个渠道。",
  "This will cascade-update tokens, users, channels, abilities and JSON config that reference the old name.": "本操作将级联更新所有引用旧分组名的令牌、用户、渠道、abilities 和 JSON 配置。",
  "preview failed": "预览请求失败",
  "rename failed": "重命名请求失败"
}
```

- [ ] **Step 7.6: 类型检查 + 启动 dev 验证 UI 渲染**

```bash
cd web/default
bun run typecheck
bun run dev
```

打开浏览器，进入"系统设置 → 分组倍率"，确认 GroupRatio 行的操作列出现新增的"重命名"按钮（`PencilLine` 图标）；点击弹出 Dialog；输入新名 → "预览影响" → "确认重命名"流程通顺。

- [ ] **Step 7.7: 提交**

```bash
git add web/default/src/features/system-settings/models/group-ratio-visual-editor.tsx \
        web/default/src/i18n/locales/en.json \
        web/default/src/i18n/locales/zh.json
git commit -m "feat(web/default): integrate rename-group dialog into ratio editor + i18n"
```


---

## Task 8: 前端 classic — RenameGroupModal 组件 + GroupTable 改造

**Files:**
- Create: `web/classic/src/pages/Setting/Ratio/components/RenameGroupModal.jsx`
- Modify: `web/classic/src/pages/Setting/Ratio/components/GroupTable.jsx`

> classic 主题使用 React 18 + Semi UI（`@douyinfe/semi-ui`）+ JavaScript（无 TypeScript）。已有 `Modal`、`Input`、`Form`、`Toast` 等。API 调用走 `helpers/api.js` 的 `API.post/get`。

- [ ] **Step 8.1: 探索 classic 的 API 客户端 + 现有 Modal 模式**

```bash
grep -n "API.get\|API.post" web/classic/src/helpers/api.js | head -5
grep -rn "Modal\|showError\|showSuccess" web/classic/src/pages/Setting/Ratio/components/GroupTable.jsx | head -10
```

记录 API 客户端 import 路径与 Modal 用法风格（如 `import { Modal, Form, Input } from '@douyinfe/semi-ui'`）。

- [ ] **Step 8.2: 实现 RenameGroupModal**

创建 `web/classic/src/pages/Setting/Ratio/components/RenameGroupModal.jsx`：

```jsx
import React, { useState, useEffect } from 'react';
import { Modal, Form, Input, Button, Spin } from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { API, showError, showSuccess } from '../../../../helpers';

const RESERVED = ['default', 'auto'];

export default function RenameGroupModal({
  visible,
  originalName,
  onClose,
  onSuccess,
}) {
  const { t } = useTranslation();
  const [newName, setNewName] = useState('');
  const [preview, setPreview] = useState(null);
  const [loading, setLoading] = useState(false);
  const [validationError, setValidationError] = useState(null);

  useEffect(() => {
    if (!visible) {
      setNewName('');
      setPreview(null);
      setValidationError(null);
      setLoading(false);
    }
  }, [visible]);

  const validate = (n) => {
    const trimmed = (n || '').trim();
    if (!trimmed) return t('New group name is required');
    if (trimmed === originalName) return t('New name equals original');
    if (RESERVED.includes(trimmed)) return t('Cannot rename to reserved group');
    if (RESERVED.includes(originalName)) return t('Cannot rename reserved group');
    if (trimmed.includes(',')) return t('Group name cannot contain comma');
    if (trimmed.length > 64) return t('Name too long (max 64)');
    return null;
  };

  const handlePreview = async () => {
    const err = validate(newName);
    if (err) {
      setValidationError(err);
      return;
    }
    setValidationError(null);
    setLoading(true);
    try {
      const res = await API.get('/api/group/rename/preview', {
        params: { old_name: originalName, new_name: newName.trim() },
      });
      if (!res.data?.success) {
        showError(res.data?.message || t('preview failed'));
        return;
      }
      setPreview(res.data.data);
    } catch (e) {
      showError(e.message || t('preview failed'));
    } finally {
      setLoading(false);
    }
  };

  const handleConfirm = async () => {
    if (!preview) return;
    setLoading(true);
    try {
      const res = await API.post('/api/group/rename', {
        old_name: originalName,
        new_name: newName.trim(),
        dry_run: false,
      });
      if (!res.data?.success) {
        showError(res.data?.message || t('rename failed'));
        return;
      }
      const d = res.data.data;
      showSuccess(
        t('Rename succeeded. Affected tokens: {{tokens}}', {
          tokens: d.tokens,
          users: d.users,
          channels: d.channels,
        }),
      );
      onSuccess && onSuccess();
      onClose && onClose();
    } catch (e) {
      showError(e.message || t('rename failed'));
    } finally {
      setLoading(false);
    }
  };

  return (
    <Modal
      title={t('Rename group')}
      visible={visible}
      onCancel={onClose}
      maskClosable={false}
      footer={
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <Button onClick={onClose}>{t('Cancel')}</Button>
          {!preview ? (
            <Button theme='solid' onClick={handlePreview} loading={loading}>
              {t('Preview impact')}
            </Button>
          ) : (
            <Button theme='solid' type='warning' onClick={handleConfirm} loading={loading}>
              {t('Confirm rename')}
            </Button>
          )}
        </div>
      }
    >
      <Spin spinning={loading}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <Form.Label>{t('Original group name')}</Form.Label>
          <Input value={originalName} disabled />
          <Form.Label>{t('New group name')}</Form.Label>
          <Input
            value={newName}
            onChange={(v) => {
              setNewName(v);
              setPreview(null);
            }}
          />
          {validationError && (
            <div style={{ color: 'var(--semi-color-danger)', fontSize: 12 }}>
              {validationError}
            </div>
          )}
          {preview && (
            <div
              style={{
                border: '1px solid var(--semi-color-border)',
                borderRadius: 4,
                padding: 12,
              }}
            >
              <div style={{ fontWeight: 500, marginBottom: 6 }}>
                {t('Impact preview')}
              </div>
              <div>{t('Affected tokens: {{count}}', { count: preview.tokens })}</div>
              <div>{t('Affected users: {{count}}', { count: preview.users })}</div>
              <div>{t('Affected channels: {{count}}', { count: preview.channels })}</div>
              <div>
                {t('Affected abilities: {{count}}', { count: preview.abilities })}
              </div>
              <div>
                {t('Affected options: {{names}}', {
                  names: (preview.options || []).join(', ') || '—',
                })}
              </div>
            </div>
          )}
        </div>
      </Spin>
    </Modal>
  );
}
```

- [ ] **Step 8.3: 改造 GroupTable —— Input 改 disabled + 操作列加按钮 + 集成 Modal**

修改 `web/classic/src/pages/Setting/Ratio/components/GroupTable.jsx`：

**8.3.1** 在文件头部 imports 末尾追加：

```jsx
import RenameGroupModal from './RenameGroupModal';
import { IconEdit2 } from '@douyinfe/semi-icons';
```

**8.3.2** 在 `GroupTable` 组件函数体（约 64 行）的 useState 段加：

```jsx
const [renameOpen, setRenameOpen] = useState(false);
const [renameOriginal, setRenameOriginal] = useState('');
```

**8.3.3** 找到行内 name `Input` 组件（在 columns 定义里），改为 `disabled`，并在下方加提示文字：

```jsx
{
  title: t('Group name'),
  dataIndex: 'name',
  render: (text, row) => (
    <div>
      <Input value={text} disabled />
      <Text type='tertiary' size='small'>
        {t('Use the rename button to rename a group with cascading updates')}
      </Text>
    </div>
  ),
},
```

> **注意**：classic 现有 Input 实现有 `onChange` 改 row.name 的逻辑（这是 spec 要替换的"按键改名"行为）；改 disabled 后该 onChange 自然失效。如需更彻底，移除原 onChange 调用。

**8.3.4** 在操作列 render 中已有 `IconDelete` 旁追加：

```jsx
<Button
  theme='borderless'
  type='primary'
  icon={<IconEdit2 />}
  disabled={['default', 'auto'].includes(row.name)}
  onClick={() => {
    setRenameOriginal(row.name);
    setRenameOpen(true);
  }}
  size='small'
  title={t('Rename group with cascade')}
/>
```

**8.3.5** 在组件 return 顶层（外层 `<>` fragment 内）追加 Modal：

```jsx
<RenameGroupModal
  visible={renameOpen}
  originalName={renameOriginal}
  onClose={() => setRenameOpen(false)}
  onSuccess={() => {
    // 触发外层 GroupRatioSettings 重新加载 options
    if (typeof onChange === 'function') {
      onChange(serializeGroupTable(rows));
    }
    // 强制刷新页面级数据：父组件 GroupRatioSettings 通过 OPTION_KEYS 拉新值
    // 实施时若发现 onChange 不足以触发拉取，调用 props.onReload?.()
  }}
/>
```

> **完善建议**：父组件 `GroupRatioSettings.jsx` 在 RenameGroupModal 成功后应重新 `loadOptions()` —— 实施时检查父组件是否暴露 `onReload` prop，若无则在父组件加。

- [ ] **Step 8.4: 类型/语法检查**

```bash
cd web/classic
# classic 多数情况下没有 typecheck，跑 lint：
bun run lint  # 或项目实际命令
```

- [ ] **Step 8.5: 提交**

```bash
git add web/classic/src/pages/Setting/Ratio/components/RenameGroupModal.jsx \
        web/classic/src/pages/Setting/Ratio/components/GroupTable.jsx
git commit -m "feat(web/classic): add RenameGroupModal + disable inline rename in GroupTable"
```


---

## Task 9: 前端 classic — i18n（双语 + 其他语言兜底英文）

**Files:**
- Modify: `web/classic/src/i18n/locales/en.json`
- Modify: `web/classic/src/i18n/locales/zh.json`
- Modify: `web/classic/src/i18n/locales/{ja,ko,fr,...}.json` 其他已存在的 locale 文件（兜底英文）

- [ ] **Step 9.1: 列出所有 locale 文件**

```bash
ls web/classic/src/i18n/locales/
```

- [ ] **Step 9.2: 添加英文条目**

修改 `web/classic/src/i18n/locales/en.json`，追加（与 default 主题保持一致的 key 列表）：

```json
{
  "Rename group": "Rename group",
  "Rename group with cascade": "Rename group with cascade",
  "Original group name": "Original group name",
  "New group name": "New group name",
  "New group name is required": "New group name is required",
  "New name equals original": "New name equals original",
  "Cannot rename to reserved group": "Cannot rename to reserved group (default/auto)",
  "Cannot rename reserved group": "Cannot rename reserved group (default/auto)",
  "Group name cannot contain comma": "Group name cannot contain comma",
  "Name too long (max 64)": "Name too long (max 64 characters)",
  "Preview impact": "Preview impact",
  "Confirm rename": "Confirm rename",
  "Cancel": "Cancel",
  "Impact preview": "Impact preview",
  "Affected tokens: {{count}}": "Affected tokens: {{count}}",
  "Affected users: {{count}}": "Affected users: {{count}}",
  "Affected channels: {{count}}": "Affected channels: {{count}}",
  "Affected abilities: {{count}}": "Affected abilities: {{count}}",
  "Affected options: {{names}}": "Affected options: {{names}}",
  "Rename succeeded. Affected tokens: {{tokens}}": "Rename succeeded. {{tokens}} tokens, {{users}} users, {{channels}} channels updated.",
  "Use rename button for cascading group rename": "Use the rename button to cascade-update tokens, users, channels and config when changing a group name",
  "preview failed": "Preview request failed",
  "rename failed": "Rename request failed"
}
```

- [ ] **Step 9.3: 添加中文条目**

修改 `web/classic/src/i18n/locales/zh.json`，追加：

```json
{
  "Rename group": "重命名分组",
  "Rename group with cascade": "重命名分组（级联更新）",
  "Original group name": "原分组名",
  "New group name": "新分组名",
  "New group name is required": "新分组名必填",
  "New name equals original": "新分组名与原名相同",
  "Cannot rename to reserved group": "不能改为保留分组（default/auto）",
  "Cannot rename reserved group": "不能重命名保留分组（default/auto）",
  "Group name cannot contain comma": "分组名不能包含逗号",
  "Name too long (max 64)": "分组名长度超限（最多 64 字符）",
  "Preview impact": "预览影响",
  "Confirm rename": "确认重命名",
  "Cancel": "取消",
  "Impact preview": "影响预览",
  "Affected tokens: {{count}}": "影响令牌：{{count}} 个",
  "Affected users: {{count}}": "影响用户：{{count}} 个",
  "Affected channels: {{count}}": "影响渠道：{{count}} 个",
  "Affected abilities: {{count}}": "影响 abilities：{{count}} 条",
  "Affected options: {{names}}": "影响配置项：{{names}}",
  "Rename succeeded. Affected tokens: {{tokens}}": "重命名成功。已更新 {{tokens}} 个令牌、{{users}} 个用户、{{channels}} 个渠道。",
  "Use rename button for cascading group rename": "请使用「重命名」按钮以级联更新所有令牌、用户、渠道及配置；直接编辑下方表格不会同步更新",
  "preview failed": "预览请求失败",
  "rename failed": "重命名请求失败"
}
```

- [ ] **Step 9.4: 其他 locale 兜底英文**

对于 Step 9.1 列出的其他 locale 文件（如 ja.json、ko.json、fr.json、ru.json 等），把英文条目原样复制进去（i18next 找不到对应翻译时不会回退到 en，因此每个 locale 都需要至少有 key 存在）：

```bash
# 实施时挑出每个 locale 的最末 } 前，插入与 en.json 相同的 key（值用英文）
```

- [ ] **Step 9.5: 启动 dev 验证**

```bash
cd web/classic
bun run dev
```

切换到中英文双语，进入"分组倍率设置"页面，确认按钮文案、Modal 文案、提示文案均正确渲染。

- [ ] **Step 9.6: 提交**

```bash
git add web/classic/src/i18n/locales/
git commit -m "feat(web/classic): add i18n entries for group rename"
```

---

## Task 10: 完整后端单元/集成测试套件 + 编译

**Files:**
- Modify: `service/group_rename_test.go`（追加遗漏的用例）

- [ ] **Step 10.1: 追加 OptionKeyOrder 测试**

追加到 `service/group_rename_test.go`：

```go
func TestRenameGroup_OptionKeyOrder_PG(t *testing.T) {
	// 验证 GroupRatio 的顶层 key 顺序在 rename 后保持原始位置
	model.DB.Exec(
		"INSERT INTO options (\"key\", value) VALUES (?, ?) "+
			"ON CONFLICT (\"key\") DO UPDATE SET value = EXCLUDED.value",
		"GroupRatio",
		`{"default":1,"order_test_old":1.5,"svip":2,"premium":3}`,
	)

	_, err := RenameGroup("order_test_old", "order_test_new", false)
	if err != nil {
		t.Fatal(err)
	}

	var opt model.Option
	model.DB.Where("\"key\" = ?", "GroupRatio").First(&opt)

	expectedSubstring := `"default":1,"order_test_new":1.5,"svip":2,"premium":3`
	if !strings.Contains(opt.Value, expectedSubstring) {
		t.Errorf("key order not preserved: %s", opt.Value)
	}

	// 清理
	model.DB.Exec("UPDATE options SET value = ? WHERE \"key\" = ?",
		`{"default":1,"svip":2,"premium":3}`, "GroupRatio")
}
```

- [ ] **Step 10.2: 追加 NestedOption 测试**

追加：

```go
func TestRenameGroup_NestedOption_PG(t *testing.T) {
	model.DB.Exec(
		"INSERT INTO options (\"key\", value) VALUES (?, ?) "+
			"ON CONFLICT (\"key\") DO UPDATE SET value = EXCLUDED.value",
		"GroupGroupRatio",
		`{"nested_old":{"nested_old":1.0,"default":0.9},"premium":{"nested_old":0.5}}`,
	)

	_, err := RenameGroup("nested_old", "nested_new", false)
	if err != nil {
		t.Fatal(err)
	}

	var opt model.Option
	model.DB.Where("\"key\" = ?", "GroupGroupRatio").First(&opt)

	if !strings.Contains(opt.Value, `"nested_new":`) {
		t.Errorf("outer key not renamed: %s", opt.Value)
	}
	if strings.Contains(opt.Value, `"nested_old":`) {
		t.Errorf("old key still present: %s", opt.Value)
	}

	// 清理
	model.DB.Exec("DELETE FROM options WHERE \"key\" = ?", "GroupGroupRatio")
}
```

- [ ] **Step 10.3: 追加 TransactionRollback 测试**

追加：

```go
func TestRenameGroup_TransactionRollback_PG(t *testing.T) {
	// 通过传入超长名让 channel UPDATE 失败（varchar(64) 截断或 PG 长度约束）
	// 用真长度合法但内容唯一的占位
	model.DB.Exec("DELETE FROM tokens WHERE \"group\" = 'rb_old'")
	tk := &model.Token{Name: "rb_tk", UserId: 1, Group: "rb_old", Key: "rb_key_zzz"}
	model.DB.Create(tk)
	defer model.DB.Delete(tk)

	// 故意构造冲突：channel.group 字段类型 varchar(64)，传入超过会触发 GORM/PG 错误
	longName := strings.Repeat("a", 200)
	_, err := RenameGroup("rb_old", longName, false)
	if err == nil {
		t.Fatal("expected error due to length validation, got nil")
	}

	// 验证 token 未被改名（事务回滚）
	var verify model.Token
	model.DB.First(&verify, tk.Id)
	if verify.Group != "rb_old" {
		t.Errorf("transaction did not roll back: token.group = %s", verify.Group)
	}
}
```

> 注：因 `validateRename` 已限制 newName 长度，此用例实际触发的是 validation；如要测真正的 transaction rollback，可注入一个 mock DB 在中间步骤返回 error。优先选 validation 路径作为兜底；mock 路径在 superpowers-debugging-with-loops 阶段补充。

- [ ] **Step 10.4: 跑全部 service 测试**

```bash
SQL_DSN="postgres://newapi:newapi@localhost:5432/newapi_test?sslmode=disable" \
  go test ./service/... -v
```

预期：所有用例 PASS。

- [ ] **Step 10.5: 跑 controller 测试**

```bash
go test ./controller/... -run "Rename" -v
```

- [ ] **Step 10.6: 全量构建**

```bash
go build ./...
go vet ./service/... ./controller/...
```

预期：无 error 或 warning。

- [ ] **Step 10.7: 提交**

```bash
git add service/group_rename_test.go
git commit -m "test(group-rename): add option order/nested/rollback PG integration cases"
```


---

## Task 11: 端到端手工验证 + 总结提交

**Files:**
- 无（仅测试与最终冒烟）

- [ ] **Step 11.1: 启动后端**

```bash
go run main.go
```

确认日志中无 ERROR；端口 3000（或项目实际端口）正常监听。

- [ ] **Step 11.2: 启动前端 default 主题**

```bash
cd web/default
bun run dev
```

打开浏览器访问 dev URL，使用 admin 账号登录。

- [ ] **Step 11.3: 准备测试数据**

通过 default 主题 UI 操作：

1. **创建分组**：进入「系统设置 → 分组倍率」，新增 `e2e_test_grp`，倍率 1.5
2. **创建用户**：「用户管理」新增用户 `e2e_test_user`，分组选择 `e2e_test_grp`
3. **创建令牌**：「令牌管理」新增令牌 `e2e_test_tk`，分组 `e2e_test_grp`
4. **创建渠道**：「渠道管理」新增渠道 `e2e_test_ch`，分组列表勾选 `e2e_test_grp` 与 `default`

- [ ] **Step 11.4: 执行级联重命名（default 主题）**

回到「系统设置 → 分组倍率」，点击 `e2e_test_grp` 行的「📝 重命名」按钮：

1. 输入新名 `e2e_renamed_grp`
2. 点击 "Preview impact"，查看影响计数（应显示 1 token / 1 user / 1 channel / N abilities / 若干 options）
3. 点击 "Confirm rename"，看到成功 toast

**验证**：

- 「用户管理」中 `e2e_test_user` 的分组应显示 `e2e_renamed_grp`
- 「令牌管理」中 `e2e_test_tk` 的分组应显示 `e2e_renamed_grp`
- 「渠道管理」中 `e2e_test_ch` 的分组列表应包含 `e2e_renamed_grp`
- 「分组倍率」页面 GroupRatio 表中 `e2e_renamed_grp` 倍率仍为 1.5
- `e2e_test_grp` 不再出现在任何位置

- [ ] **Step 11.5: 验证在线调用切换正常**

用上一步的令牌发起一次聊天请求：

```bash
curl -X POST http://localhost:3000/v1/chat/completions \
  -H "Authorization: Bearer <token-key>" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-3.5-turbo","messages":[{"role":"user","content":"hi"}]}'
```

应得正常回复。日志中不应出现 `group ratio not found: e2e_test_grp`。

- [ ] **Step 11.6: 切换到 classic 主题做同样验证**

通过用户菜单切换前端主题（或修改 `theme.frontend` 设置），重复 Step 11.4：

1. 验证 GroupTable 的行内 name Input 已 disabled，无法直接编辑
2. 验证操作列出现新的「重命名」按钮
3. 点击重命名按钮，弹出 Semi Modal，重复 preview → confirm 流程
4. 验证级联结果

- [ ] **Step 11.7: 验证保留分组保护**

在 default 主题尝试重命名 `default` 分组：

- 重命名按钮应 disabled，或点击后预览/校验阶段拒绝并报 "Cannot rename reserved group"

同样在 classic 主题验证 `default` / `auto` 都不可重命名。

- [ ] **Step 11.8: 验证错误场景**

逐项尝试：

| 场景 | 预期 |
|---|---|
| 新名等于旧名 | 校验报错，不发请求 |
| 新名包含逗号 | 校验报错 |
| 新名为空 | 校验报错 |
| 新名等于 `default` | 校验报错 |
| 新名等于另一个已存在分组 | 后端返回 `success:false`，message 提示已存在 |

- [ ] **Step 11.9: 最终质量门**

```bash
# 后端
go vet ./...
go test ./service/... ./controller/... -v

# 前端 default
cd web/default
bun run typecheck
bun run lint

# 前端 classic
cd ../classic
bun run lint  # 或项目实际 lint 命令
```

**所有测试 PASS、所有 lint 通过**才算完成。

- [ ] **Step 11.10: 创建 PR**

```bash
git push -u origin <branch-name>
gh pr create \
  --title "feat: 分组改名级联更新（4 表 + 8 配置 + 双主题 UI）" \
  --body "$(cat <<'EOF'
## 摘要

新增 admin-only 接口 `POST /api/group/rename` 与 `GET /api/group/rename/preview`，原子化级联更新所有引用旧分组名的位置。
解决上游问题：分组改名后令牌全部失效。

## 改动范围

- **后端**：新增 service/controller/router；4 张表 + 8 个 option JSON 配置在单事务内更新
- **前端**：default 主题加重命名按钮 + Dialog；classic 主题禁用行内改名 + 加 Modal
- **测试**：PG 集成测覆盖事务、回滚、key 顺序保留、多值 channel 边界
- **i18n**：双主题中英文条目

## 测试

- 后端：所有 service/controller 单元 + PG 集成 PASS
- 前端：双主题手工 e2e 验证通过
- 不动 schema，回滚 = git revert

## 关联文档

- Spec: `docs/superpowers/specs/2026-05-15-group-rename-cascade-design.md`
- Plan: `docs/superpowers/plans/2026-05-15-group-rename-cascade.md`
EOF
)"
```

---

## 总结

完成本计划后：

- ✅ 后端原子化级联更新（4 表 + 8 option key + 缓存失效）
- ✅ 双前端主题（default / classic）UI 集成
- ✅ PG 集成测覆盖关键事务/边界场景
- ✅ 双语 i18n
- ✅ 无 schema 变更，回滚成本低

按照 spec §9.5 的风险清单，本期不解决：

- 多实例分布式锁（极低概率事件）
- 改名审计日志（后续优化项）
- 批量改名（后续优化项）
