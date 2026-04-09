# 令牌定向调度（Token Channel Routing）实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 允许管理员通过系统设置为特定令牌配置固定的主备渠道路由，绕过常规调度流程。

**Architecture:** 在 `options` 表中新增 `TokenChannelRoutes` JSON 配置项，启动时加载到 `types.RWMap` 内存缓存。在 `middleware/distributor.go` 的渠道选择逻辑中，于 `specific_channel_id` 检查之后、affinity 检查之前插入定向调度拦截。重试逻辑中支持主备切换（仅一次）。

**Tech Stack:** Go 1.22+, Gin, GORM, types.RWMap, React 18, Semi Design UI

---

### Task 1: 新增 Context Key 常量

**Files:**
- Modify: `constant/context_key.go:22` (在 `ContextKeyTokenDeptId` 之后)

**Step 1: 添加两个新的 context key**

在 `constant/context_key.go` 的 `ContextKeyTokenDeptId` 行之后添加：

```go
	ContextKeyTokenFixedRoute       ContextKey = "token_fixed_route"        // bool: 是否命中定向调度
	ContextKeyTokenFixedRouteBackup ContextKey = "token_fixed_route_backup" // int: 备用渠道 ID
```

**Step 2: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./constant/...`
Expected: 编译成功，无错误

**Step 3: Commit**

```bash
git add constant/context_key.go
git commit -m "feat(routing): add context keys for token fixed route"
```

---

### Task 2: 新增 setting/operation_setting/token_channel_route.go

**Files:**
- Create: `setting/operation_setting/token_channel_route.go`

**Step 1: 创建定向调度配置管理文件**

```go
package operation_setting

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
)

type TokenChannelRoute struct {
	Primary int  `json:"primary"`
	Backup  *int `json:"backup,omitempty"`
}

var tokenChannelRouteMap = types.NewRWMap[string, TokenChannelRoute]()

func GetTokenChannelRoute(tokenKey string) (TokenChannelRoute, bool) {
	return tokenChannelRouteMap.Get(tokenKey)
}

func GetTokenChannelRoutesJSONString() string {
	return tokenChannelRouteMap.MarshalJSONString()
}

func UpdateTokenChannelRoutes(jsonStr string) error {
	if jsonStr == "" || jsonStr == "{}" {
		tokenChannelRouteMap.Clear()
		return nil
	}
	return types.LoadFromJsonString(tokenChannelRouteMap, jsonStr)
}

func init() {
	// 从 OptionMap 初始化（如果已有值）
	common.OptionMapRWMutex.RLock()
	val, ok := common.OptionMap["TokenChannelRoutes"]
	common.OptionMapRWMutex.RUnlock()
	if ok && val != "" {
		_ = UpdateTokenChannelRoutes(val)
	}
}
```

**Step 2: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./setting/operation_setting/...`
Expected: 编译成功

**Step 3: Commit**

```bash
git add setting/operation_setting/token_channel_route.go
git commit -m "feat(routing): add token channel route setting with RWMap cache"
```

---

### Task 3: 注册 option 更新处理

**Files:**
- Modify: `model/option.go:513` (在 `case "WaffoPayMethods":` 块之后、`}` 之前)

**Step 1: 在 updateOptionMap 的 switch 中添加 case**

在 `model/option.go` 的 `case "WaffoPayMethods":` 块之后（约 line 513），`}` 之前添加：

```go
	case "TokenChannelRoutes":
		err = operation_setting.UpdateTokenChannelRoutes(value)
```

**Step 2: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./model/...`
Expected: 编译成功

**Step 3: 在 InitOptionMap 中添加默认值**

在 `model/option.go` 的 `InitOptionMap` 函数中（约 line 100 附近，其他 OptionMap 初始化之后）添加：

```go
	common.OptionMap["TokenChannelRoutes"] = "{}"
```

**Step 4: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./model/...`
Expected: 编译成功

**Step 5: Commit**

```bash
git add model/option.go
git commit -m "feat(routing): register TokenChannelRoutes in option update dispatcher"
```

---

### Task 4: 修改 distributor 中间件 — 插入定向调度拦截

**Files:**
- Modify: `middleware/distributor.go:54-77` (在 `specific_channel_id` 处理块之后、`shouldSelectChannel` 之前)

**Step 1: 添加 import**

在 `middleware/distributor.go` 的 import 块中确认已有 `"github.com/QuantumNous/new-api/setting/operation_setting"` 导入。如果没有，添加它。

**Step 2: 在 specific_channel_id 处理之后插入定向调度逻辑**

在 `middleware/distributor.go` 中，`} else {` 块的开头（line 54 之后，`// Select a channel for the user` 注释处），在 `// check token model mapping` 之前插入以下代码：

```go
			// 检查令牌定向调度
			tokenKey := common.GetContextKeyString(c, constant.ContextKeyTokenKey)
			if route, found := operation_setting.GetTokenChannelRoute(tokenKey); found {
				fixedChannel, fixedErr := model.GetChannelById(route.Primary, true)
				if fixedErr != nil || fixedChannel.Status != common.ChannelStatusEnabled {
					// 主渠道不可用，尝试备用渠道
					if route.Backup != nil {
						fixedChannel, fixedErr = model.GetChannelById(*route.Backup, true)
						if fixedErr != nil || fixedChannel.Status != common.ChannelStatusEnabled {
							abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "定向调度的主备渠道均不可用")
							return
						}
					} else {
						abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "定向调度的渠道不可用")
						return
					}
				} else {
					// 主渠道可用，记录备用渠道信息供重试使用
					if route.Backup != nil {
						common.SetContextKey(c, constant.ContextKeyTokenFixedRouteBackup, *route.Backup)
					}
				}
				common.SetContextKey(c, constant.ContextKeyTokenFixedRoute, true)
				channel = fixedChannel
				newAPIError := SetupContextForSelectedChannel(c, channel, modelRequest.Model)
				if newAPIError != nil {
					abortWithOpenAiMessage(c, http.StatusServiceUnavailable, newAPIError.Error())
					return
				}
				c.Next()
				return
			}
```

注意：这段代码插入在 `} else {` 之后、`// check token model mapping` 之前。当命中定向调度时，直接设置 channel 并 `c.Next(); return`，跳过后续所有调度逻辑（model limit 检查、affinity、随机选择等）。

**Step 3: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./middleware/...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add middleware/distributor.go
git commit -m "feat(routing): intercept token fixed route in distributor middleware"
```

---

### Task 5: 修改重试逻辑 — 支持主备切换

**Files:**
- Modify: `controller/relay.go:327-357` (`shouldRetry` 函数)
- Modify: `controller/relay.go:198-244` (重试循环中的 `getChannel`)
- Modify: `controller/relay.go:616-628` (`shouldRetryTaskRelay` 函数)

**Step 1: 修改 shouldRetry 函数**

在 `controller/relay.go` 的 `shouldRetry` 函数中，`specific_channel_id` 检查（line 343-345）之后添加定向调度的重试判断：

```go
	// 定向调度：有备用渠道且未使用过时允许一次重试
	if c.GetBool("token_fixed_route") {
		backupId, exists := c.Get("token_fixed_route_backup")
		if exists && backupId != nil {
			return true
		}
		return false
	}
```

**Step 2: 修改重试循环中的 getChannel 函数**

在 `controller/relay.go` 的 `getChannel` 函数（line 295）中，在 `if info.ChannelMeta == nil` 检查之后、`service.CacheGetRandomSatisfiedChannel` 调用之前，添加定向调度的备用渠道切换逻辑：

```go
	// 定向调度重试：切换到备用渠道
	if c.GetBool("token_fixed_route") {
		backupId, exists := c.Get("token_fixed_route_backup")
		if !exists || backupId == nil {
			return nil, types.NewError(fmt.Errorf("定向调度无可用备用渠道"), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
		}
		backupChannel, err := model.GetChannelById(backupId.(int), true)
		if err != nil || backupChannel == nil {
			return nil, types.NewError(fmt.Errorf("定向调度备用渠道不存在: %d", backupId.(int)), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
		}
		if backupChannel.Status != common.ChannelStatusEnabled {
			return nil, types.NewError(fmt.Errorf("定向调度备用渠道已禁用: %d", backupId.(int)), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
		}
		// 清除 backup 标记，防止循环重试
		c.Set("token_fixed_route_backup", nil)
		newAPIError := middleware.SetupContextForSelectedChannel(c, backupChannel, info.OriginModelName)
		if newAPIError != nil {
			return nil, newAPIError
		}
		return backupChannel, nil
	}
```

**Step 3: 修改 shouldRetryTaskRelay 函数**

在 `controller/relay.go` 的 `shouldRetryTaskRelay` 函数中，`specific_channel_id` 检查（line 626-628）之后添加相同的定向调度判断：

```go
	if c.GetBool("token_fixed_route") {
		backupId, exists := c.Get("token_fixed_route_backup")
		if exists && backupId != nil {
			return true
		}
		return false
	}
```

**Step 4: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./controller/...`
Expected: 编译成功

**Step 5: Commit**

```bash
git add controller/relay.go
git commit -m "feat(routing): support primary-backup failover in retry logic"
```

---

### Task 6: 前端 — 新增令牌定向调度配置组件

**Files:**
- Create: `web/src/pages/Setting/Operation/SettingsTokenChannelRoutes.jsx`

**Step 1: 创建配置组件**

```jsx
import React, { useEffect, useState, useRef } from 'react';
import { Button, Form, Spin, Banner } from '@douyinfe/semi-ui';
import { API, compareObjects, showError, showSuccess, showWarning, verifyJSON } from '../../../helpers';
import { useTranslation } from 'react-i18next';

export default function SettingsTokenChannelRoutes(props) {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [inputs, setInputs] = useState({
    TokenChannelRoutes: '{}',
  });
  const refForm = useRef();
  const [inputsRow, setInputsRow] = useState(inputs);

  useEffect(() => {
    if (props.options?.TokenChannelRoutes !== undefined) {
      const val = props.options.TokenChannelRoutes || '{}';
      setInputs({ TokenChannelRoutes: val });
      setInputsRow({ TokenChannelRoutes: val });
    }
  }, [props.options?.TokenChannelRoutes]);

  function onSubmit() {
    const updateArray = compareObjects(inputs, inputsRow);
    if (!updateArray.length) return showWarning(t('你似乎并没有修改什么'));
    const requestQueue = updateArray.map((item) => {
      return API.put('/api/option/', { key: item.key, value: inputs[item.key] });
    });
    setLoading(true);
    Promise.all(requestQueue)
      .then(() => {
        showSuccess(t('保存成功'));
        props.refresh?.();
      })
      .catch((err) => showError(err.message))
      .finally(() => setLoading(false));
  }

  return (
    <Spin spinning={loading}>
      <Form
        getFormApi={(api) => (refForm.current = api)}
        labelPosition='top'
      >
        <Banner
          type='info'
          description={t('为特定令牌配置固定渠道路由。格式：{"token_key": {"primary": 渠道ID, "backup": 备用渠道ID或null}}')}
          style={{ marginBottom: 16 }}
        />
        <Form.TextArea
          label={t('令牌定向调度')}
          field='TokenChannelRoutes'
          placeholder='{"sk-xxx": {"primary": 10, "backup": 12}}'
          initValue={inputs.TokenChannelRoutes}
          autosize={{ minRows: 4, maxRows: 16 }}
          rules={[
            {
              validator: (rule, value) => verifyJSON(value),
              message: t('不是合法的 JSON 字符串'),
            },
          ]}
          onChange={(value) => setInputs({ ...inputs, TokenChannelRoutes: value })}
        />
        <Button type='primary' onClick={onSubmit} style={{ marginTop: 8 }}>
          {t('保存令牌定向调度设置')}
        </Button>
      </Form>
    </Spin>
  );
}
```

**Step 2: 验证文件创建**

Run: `ls web/src/pages/Setting/Operation/SettingsTokenChannelRoutes.jsx`
Expected: 文件存在

**Step 3: Commit**

```bash
git add web/src/pages/Setting/Operation/SettingsTokenChannelRoutes.jsx
git commit -m "feat(routing): add token channel routes settings UI component"
```

---

### Task 7: 前端 — 注册组件到运营设置页面

**Files:**
- Modify: `web/src/components/settings/OperationSetting.jsx`

**Step 1: 添加 import**

在 `OperationSetting.jsx` 的 import 区域（line 29 附近，`SettingsCheckin` import 之后）添加：

```jsx
import SettingsTokenChannelRoutes from '../../pages/Setting/Operation/SettingsTokenChannelRoutes';
```

**Step 2: 在 inputs state 中添加默认值**

在 `OperationSetting.jsx` 的 `inputs` state 中（`'token_setting.max_user_tokens': 1000,` 之后）添加：

```jsx
    /* 令牌定向调度 */
    TokenChannelRoutes: '{}',
```

**Step 3: 在 JSX 中添加组件**

在 `OperationSetting.jsx` 的 JSX 中，`{/* 签到设置 */}` 块之后添加：

```jsx
        {/* 令牌定向调度 */}
        <Card style={{ marginTop: '10px' }}>
          <SettingsTokenChannelRoutes options={inputs} refresh={onRefresh} />
        </Card>
```

**Step 4: 验证前端编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build 2>&1 | tail -5`
Expected: 编译成功（或仅有 warning，无 error）

**Step 5: Commit**

```bash
git add web/src/components/settings/OperationSetting.jsx
git commit -m "feat(routing): register token channel routes in operation settings page"
```

---

### Task 8: 添加 i18n 翻译 key

**Files:**
- Modify: `web/src/i18n/locales/en.json`

**Step 1: 添加英文翻译**

在 `en.json` 中添加以下 key-value（找到合适的位置按字母序插入）：

```json
"令牌定向调度": "Token Channel Routing",
"为特定令牌配置固定渠道路由。格式：{\"token_key\": {\"primary\": 渠道ID, \"backup\": 备用渠道ID或null}}": "Configure fixed channel routing for specific tokens. Format: {\"token_key\": {\"primary\": channelID, \"backup\": backupChannelID or null}}",
"保存令牌定向调度设置": "Save Token Channel Routing",
"定向调度的主备渠道均不可用": "Both primary and backup channels for fixed routing are unavailable",
"定向调度的渠道不可用": "Fixed routing channel is unavailable"
```

**Step 2: Commit**

```bash
git add web/src/i18n/locales/en.json
git commit -m "feat(i18n): add English translations for token channel routing"
```

---

### Task 9: 后端 i18n 消息（可选，如果项目使用 i18n 包装错误消息）

**Files:**
- Check: `i18n/` 目录中是否需要注册新的消息 key

**Step 1: 检查 distributor 中的错误消息是否需要 i18n 包装**

查看 `middleware/distributor.go` 中其他错误消息是否都使用了 `i18n.T()`。如果是，将 Task 4 中的硬编码中文错误消息替换为 i18n 调用：

```go
// 替换:
abortWithOpenAiMessage(c, http.StatusServiceUnavailable, "定向调度的主备渠道均不可用")
// 为:
abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgDistributorFixedRouteBothUnavailable))
```

需要在 `i18n/` 包中注册对应的消息常量和翻译。

**Step 2: Commit**

```bash
git add i18n/
git commit -m "feat(i18n): add backend i18n messages for token channel routing"
```

---

### Task 10: 整体验证

**Step 1: 后端完整编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功

**Step 2: 前端完整编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build 2>&1 | tail -10`
Expected: 编译成功

**Step 3: 手动测试清单**

1. 启动服务，进入系统设置 → 运营设置
2. 找到「令牌定向调度」配置区
3. 输入 JSON 配置：`{"sk-test123...": {"primary": 1, "backup": 2}}`
4. 保存，刷新页面确认配置持久化
5. 使用配置的令牌发送请求，确认走到指定渠道
6. 禁用主渠道，再次请求，确认自动切换到备用渠道
7. 禁用备用渠道，再次请求，确认返回 503 错误
8. 使用未配置的令牌发送请求，确认走正常调度流程

**Step 4: Final commit**

```bash
git add -A
git commit -m "feat(routing): token channel routing - final verification pass"
```
