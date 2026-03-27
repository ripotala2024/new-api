# 用户标签控制可见分组 — 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 新增独立的用户 Tag 字段，控制令牌创建时的可见分组列表，不影响计费和路由。

**Architecture:** User 表加 `tag` 字段，setting 模块加 `TagUsableGroups` 配置，`GetUserUsableGroups` 加 tag 优先判断。前端在分组设置页加 JSON 配置框，用户编辑页加 tag 选择。

**Tech Stack:** Go/Gin/GORM (后端), React/Semi Design (前端), JSON 配置存 option 表

---

### Task 1: 后端 — User 模型加 tag 字段

**Files:**
- Modify: `model/user.go:23-53` (User struct)
- Modify: `model/user.go:55-66` (ToBaseUser)
- Modify: `model/user.go:512-540` (Edit 方法)
- Modify: `model/user_cache.go:17-25` (UserBase struct)
- Modify: `model/user_cache.go:27-34` (WriteContext)
- Modify: `model/user_cache.go:100-113` (GetUserCache 构建缓存对象)

**Step 1: User struct 加 Tag 字段**

在 `model/user.go` 的 User struct 中，`Group` 字段后面加：

```go
Tag string `json:"tag" gorm:"type:varchar(64);default:''"`
```

**Step 2: UserBase struct 加 Tag 字段**

在 `model/user_cache.go` 的 UserBase struct 中加：

```go
Tag string `json:"tag"`
```

**Step 3: ToBaseUser 加 Tag**

在 `model/user.go:55-66` 的 `ToBaseUser` 方法中，cache 初始化加：

```go
Tag: user.Tag,
```

**Step 4: WriteContext 写入 Tag 到 context**

在 `model/user_cache.go:27-34` 的 `WriteContext` 中加一行：

```go
common.SetContextKey(c, constant.ContextKeyUserTag, user.Tag)
```

**Step 5: constant 加 ContextKeyUserTag**

在 `constant/context_key.go` 的 `ContextKeyUserName` 后面加：

```go
ContextKeyUserTag ContextKey = "user_tag"
```

**Step 6: GetUserCache 构建缓存对象加 Tag**

在 `model/user_cache.go:102-110` 的缓存对象构建中加：

```go
Tag: user.Tag,
```

**Step 7: User.Edit 方法加 tag 字段**

在 `model/user.go:522-528` 的 `Edit` 方法 updates map 中加：

```go
"tag": newUser.Tag,
```

**Step 8: 验证编译通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功

**Step 9: Commit**

```bash
git add model/user.go model/user_cache.go constant/context_key.go
git commit -m "feat: add tag field to User model and cache"
```

---

### Task 2: 后端 — TagUsableGroups 配置模块

**Files:**
- Create: `setting/tag_usable_groups.go`
- Modify: `model/option.go:121` (初始化 OptionMap)
- Modify: `model/option.go:423` (updateOptionMap case)

**Step 1: 创建 setting/tag_usable_groups.go**

```go
package setting

import (
	"encoding/json"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

// tagUsableGroups: map[tagName]map[groupName]description
var tagUsableGroups = map[string]map[string]string{}
var tagUsableGroupsMutex sync.RWMutex

func GetTagUsableGroups(tag string) map[string]string {
	tagUsableGroupsMutex.RLock()
	defer tagUsableGroupsMutex.RUnlock()

	groups, ok := tagUsableGroups[tag]
	if !ok {
		return nil
	}
	// 返回副本
	copy := make(map[string]string, len(groups))
	for k, v := range groups {
		copy[k] = v
	}
	return copy
}

func GetTagUsableGroupKeys() []string {
	tagUsableGroupsMutex.RLock()
	defer tagUsableGroupsMutex.RUnlock()

	keys := make([]string, 0, len(tagUsableGroups))
	for k := range tagUsableGroups {
		keys = append(keys, k)
	}
	return keys
}

func TagUsableGroups2JSONString() string {
	tagUsableGroupsMutex.RLock()
	defer tagUsableGroupsMutex.RUnlock()

	jsonBytes, err := json.Marshal(tagUsableGroups)
	if err != nil {
		common.SysLog("error marshalling tag usable groups: " + err.Error())
		return "{}"
	}
	return string(jsonBytes)
}

func UpdateTagUsableGroupsByJSONString(jsonStr string) error {
	tagUsableGroupsMutex.Lock()
	defer tagUsableGroupsMutex.Unlock()

	tagUsableGroups = make(map[string]map[string]string)
	return json.Unmarshal([]byte(jsonStr), &tagUsableGroups)
}
```

**Step 2: model/option.go 初始化加 TagUsableGroups**

在 `model/option.go:121`（`UserUsableGroups` 那行）后面加：

```go
common.OptionMap["TagUsableGroups"] = setting.TagUsableGroups2JSONString()
```

**Step 3: model/option.go updateOptionMap 加 case**

在 `model/option.go` 的 `case "UserUsableGroups":` 块后面加：

```go
case "TagUsableGroups":
	err = setting.UpdateTagUsableGroupsByJSONString(value)
```

**Step 4: 验证编译通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功

**Step 5: Commit**

```bash
git add setting/tag_usable_groups.go model/option.go
git commit -m "feat: add TagUsableGroups setting module"
```

---

### Task 3: 后端 — GetUserUsableGroups 加 tag 过滤

**Files:**
- Modify: `service/group.go:10` (GetUserUsableGroups 签名和逻辑)
- Modify: `controller/group.go:23-54` (GetUserGroups 传 tag)
- Modify: `controller/user.go:523` (GetUserModels 调用)
- Modify: `controller/pricing.go:33` (GetPricing 调用)
- Modify: `middleware/auth.go:350` (token 校验调用)

**Step 1: 修改 GetUserUsableGroups 签名**

将 `service/group.go` 中的函数改为：

```go
func GetUserUsableGroups(userGroup string, userTag ...string) map[string]string {
	// 有 tag 且有配置 → 完全替换默认列表
	if len(userTag) > 0 && userTag[0] != "" {
		tagGroups := setting.GetTagUsableGroups(userTag[0])
		if tagGroups != nil && len(tagGroups) > 0 {
			return tagGroups
		}
	}

	// 无 tag 或 tag 未配置 → 走原有逻辑，完全不变
	groupsCopy := setting.GetUserUsableGroupsCopy()
	if userGroup != "" {
		specialSettings, b := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.Get(userGroup)
		if b {
			for specialGroup, desc := range specialSettings {
				if strings.HasPrefix(specialGroup, "-:") {
					groupToRemove := strings.TrimPrefix(specialGroup, "-:")
					delete(groupsCopy, groupToRemove)
				} else if strings.HasPrefix(specialGroup, "+:") {
					groupToAdd := strings.TrimPrefix(specialGroup, "+:")
					groupsCopy[groupToAdd] = desc
				} else {
					groupsCopy[specialGroup] = desc
				}
			}
		}
		if _, ok := groupsCopy[userGroup]; !ok {
			groupsCopy[userGroup] = "用户分组"
		}
	}
	return groupsCopy
}
```

注意：使用 variadic `userTag ...string` 参数，这样现有调用方（`GetUserAutoGroup`、`GroupInUserUsableGroups`、`middleware/auth.go` 等）**无需任何修改**，它们不传 tag 就走原有逻辑。

**Step 2: controller/group.go — GetUserGroups 传 tag**

修改 `controller/group.go:23-28`：

```go
func GetUserGroups(c *gin.Context) {
	usableGroups := make(map[string]map[string]interface{})
	userGroup := ""
	userTag := ""
	userId := c.GetInt("id")
	userGroup, _ = model.GetUserGroup(userId, false)
	userTag, _ = model.GetUserTag(userId)
	userUsableGroups := service.GetUserUsableGroups(userGroup, userTag)
```

**Step 3: model/user.go — 新增 GetUserTag 函数**

在 `model/user.go` 的 `GetUserGroup` 函数后面加：

```go
func GetUserTag(id int) (string, error) {
	var tag string
	err := DB.Model(&User{}).Where("id = ?", id).Select("tag").Find(&tag).Error
	return tag, err
}
```

**Step 4: controller/pricing.go — GetPricing 传 tag**

修改 `controller/pricing.go:19-33`，在获取 user 后取 tag：

```go
var group string
var tag string
if exists {
	user, err := model.GetUserCache(userId.(int))
	if err == nil {
		group = user.Group
		tag = user.Tag
		for g := range groupRatio {
			ratio, ok := ratio_setting.GetGroupGroupRatio(group, g)
			if ok {
				groupRatio[g] = ratio
			}
		}
	}
}

usableGroup = service.GetUserUsableGroups(group, tag)
```

**Step 5: controller/user.go:523 — GetUserModels 传 tag**

修改为：

```go
groups := service.GetUserUsableGroups(user.Group, user.Tag)
```

注意：这里 `user` 是 `UserBase` 类型（来自 `GetUserCache`），Task 1 已经给 `UserBase` 加了 `Tag` 字段。

**Step 6: middleware/auth.go:350 — 不改**

这里的调用 `service.GetUserUsableGroups(userGroup)` 只传了 userGroup，由于我们用了 variadic 参数，不传 tag 就走原有逻辑。**但需要确认**：这里是 token 鉴权时校验 tokenGroup 是否在用户可用分组中。如果有 tag 的用户创建了一个 tag 范围内的分组令牌，这里校验时不传 tag 会导致校验失败吗？

**分析**：有 tag 的用户创建令牌时选的分组一定在 `GroupRatio` 中存在（设计文档要求）。而 `GetUserUsableGroups(userGroup)` 不传 tag 时走原有逻辑，返回的是默认可用分组 + GroupSpecialUsableGroup 覆盖。如果 tag 用户选的分组不在默认可用列表中，这里会校验失败。

**解决方案**：这里也需要传 tag。修改 `middleware/auth.go:346-350`：

```go
userCache.WriteContext(c)

userGroup := userCache.Group
userTag := userCache.Tag
tokenGroup := token.Group
if tokenGroup != "" {
	if _, ok := service.GetUserUsableGroups(userGroup, userTag)[tokenGroup]; !ok {
		abortWithOpenAiMessage(c, http.StatusForbidden, fmt.Sprintf("无权访问 %s 分组", tokenGroup))
		return
	}
```

注意：`userCache` 是 `UserBase` 类型，Task 1 已加 `Tag` 字段，且 `WriteContext` 已写入 context。

**Step 7: 验证编译通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功

**Step 8: Commit**

```bash
git add service/group.go controller/group.go controller/pricing.go controller/user.go middleware/auth.go model/user.go
git commit -m "feat: integrate tag filtering into GetUserUsableGroups"
```

---

### Task 4: 后端 — 新增获取 tag 列表的 API

**Files:**
- Modify: `controller/group.go` (新增 GetTagList handler)
- Modify: `router/api-router.go` (注册路由)

**Step 1: controller/group.go 加 GetTagList**

在文件末尾加：

```go
func GetTagList(c *gin.Context) {
	tags := setting.GetTagUsableGroupKeys()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    tags,
	})
}
```

**Step 2: router/api-router.go 注册路由**

在管理员路由组中加（找到 `group` 相关路由附近）：

```go
adminRouter.GET("/tag/", controller.GetTagList)
```

**Step 3: 验证编译通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功

**Step 4: Commit**

```bash
git add controller/group.go router/api-router.go
git commit -m "feat: add GET /api/tag/ endpoint for tag list"
```

---

### Task 5: 前端 — 分组设置页加 TagUsableGroups 配置框

**Files:**
- Modify: `web/src/pages/Setting/Ratio/GroupRatioSettings.jsx`

**Step 1: inputs state 加 TagUsableGroups**

在 `GroupRatioSettings.jsx:35-42` 的 inputs 初始化中加：

```js
TagUsableGroups: '',
```

**Step 2: 加 TextArea 表单项**

在 `UserUsableGroups` 的 `</Row>` 后面（约 163 行），加：

```jsx
<Row gutter={16}>
  <Col xs={24} sm={16}>
    <Form.TextArea
      label={t('标签可用分组')}
      placeholder={t('为一个 JSON 文本，键为标签名，值为分组映射')}
      extraText={t(
        '按标签控制用户可见分组。有标签的用户只能看到标签关联的分组，完全替换默认列表。格式：{"tagA": {"分组名": "展示描述"}, "tagB": {...}}',
      )}
      field={'TagUsableGroups'}
      autosize={{ minRows: 6, maxRows: 12 }}
      trigger='blur'
      stopValidateWithError
      rules={[
        {
          validator: (rule, value) => verifyJSON(value),
          message: t('不是合法的 JSON 字符串'),
        },
      ]}
      onChange={(value) =>
        setInputs({ ...inputs, TagUsableGroups: value })
      }
    />
  </Col>
</Row>
```

**Step 3: Commit**

```bash
git add web/src/pages/Setting/Ratio/GroupRatioSettings.jsx
git commit -m "feat: add TagUsableGroups config textarea in group settings"
```

---

### Task 6: 前端 — 用户编辑页加 tag 字段

**Files:**
- Modify: `web/src/components/table/users/modals/EditUserModal.jsx`

**Step 1: getInitValues 加 tag**

在 `EditUserModal.jsx:76-90` 的 `getInitValues` 中加：

```js
tag: '',
```

**Step 2: 加 state 获取 tag 列表**

在 `groupOptions` state 后面加：

```js
const [tagOptions, setTagOptions] = useState([]);
```

**Step 3: fetchGroups 中同时获取 tag 列表**

在 `fetchGroups` 函数中加获取 tag 的逻辑：

```js
const fetchGroups = async () => {
  try {
    let res = await API.get(`/api/group/`);
    setGroupOptions(res.data.data.map((g) => ({ label: g, value: g })));
  } catch (e) {
    showError(e.message);
  }
  try {
    let res = await API.get(`/api/tag/`);
    if (res.data.success) {
      setTagOptions([
        { label: t('无标签'), value: '' },
        ...res.data.data.map((t) => ({ label: t, value: t })),
      ]);
    }
  } catch (_) {}
};
```

**Step 4: 在权限设置 Card 中加 tag 选择器**

在 `group` 的 `Form.Select`（约 295-303 行）后面加：

```jsx
<Col span={24}>
  <Form.Select
    field='tag'
    label={t('用户标签')}
    placeholder={t('选择标签以控制可见分组')}
    optionList={tagOptions}
    showClear
  />
</Col>
```

**Step 5: Commit**

```bash
git add web/src/components/table/users/modals/EditUserModal.jsx
git commit -m "feat: add tag selector in user edit modal"
```

---

### Task 7: 前端 — i18n 翻译 key

**Files:**
- Modify: `web/src/i18n/locales/en.json`

**Step 1: 添加英文翻译**

在 en.json 中加：

```json
"标签可用分组": "Tag Usable Groups",
"为一个 JSON 文本，键为标签名，值为分组映射": "A JSON object, keys are tag names, values are group mappings",
"按标签控制用户可见分组。有标签的用户只能看到标签关联的分组，完全替换默认列表。格式：{\"tagA\": {\"分组名\": \"展示描述\"}, \"tagB\": {...}}": "Control visible groups by tag. Tagged users only see tag-associated groups, fully replacing the default list. Format: {\"tagA\": {\"groupName\": \"display description\"}, \"tagB\": {...}}",
"用户标签": "User Tag",
"选择标签以控制可见分组": "Select tag to control visible groups",
"无标签": "No Tag"
```

**Step 2: Commit**

```bash
git add web/src/i18n/locales/en.json
git commit -m "feat(i18n): add tag usable groups translation keys"
```

---

### Task 8: 端到端验证

**Step 1: 启动后端验证数据库迁移**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译成功，启动后 users 表自动加 tag 列

**Step 2: 验证 API**

1. 配置 `TagUsableGroups`：通过 `PUT /api/option/` 设置
2. 给用户设置 tag：通过 `PUT /api/user/` 编辑用户
3. 用该用户调用 `GET /api/user/self/groups`，验证返回的分组列表是 tag 对应的子集
4. 无 tag 用户调用同一接口，验证返回原有默认列表

**Step 3: 最终 Commit（如有修复）**

```bash
git add -A
git commit -m "fix: address issues found during e2e verification"
```
