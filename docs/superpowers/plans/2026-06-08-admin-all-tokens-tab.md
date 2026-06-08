# 管理员"所有令牌"Tab 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `/keys` 页面增加"所有令牌"Tab，让管理员（role >= 10）查看和管理所有用户的令牌，支持按用户名/状态/分组搜索，权限三层防护。

**Architecture:** 
- 后端：新增 4 个 admin 专用接口（GET/PUT/DELETE `/api/token/all*`），挂载 `AdminAuth()` 中间件，controller 显式二次校验角色
- Model：批量 `GetUsernamesByIds` 避免 N+1，`SearchAllTokensForAdmin` 支持五维搜索
- 前端：`/keys?view=my|all` 切换模式，管理员显示双 Tab，复用 `ApiKeysTable` 组件，`view=all` 时调 admin 接口并显示 username 列

**Tech Stack:** Go 1.22+ (Gin, GORM), React 19, TypeScript, TanStack Query, Base UI, i18next

## 文件结构映射

### 后端
- **model/token.go**: 新增 `Username string` 字段（非持久化）+ 5 个函数（GetAllTokensForAdmin / CountAllTokens / SearchAllTokensForAdmin / GetTokenByIdForAdmin / GetUsernamesByIds）
- **model/user.go**: 新增 `GetUsernamesByIds([]int) map[int]string` 批量查询
- **controller/token.go**: 新增 4 个 admin controller（GetAllTokensAdmin / SearchAllTokensAdmin / UpdateTokenAdmin / DeleteTokenAdmin）+ `buildMaskedTokenResponsesForAdmin` 辅助函数
- **router/api-router.go**: 新增 `adminTokenRoute` group，挂载 4 个接口
- **controller/token_admin_test.go**: 新建，权限校验 + 跨用户操作 + 多维搜索单测
- **model/token_test.go**: 追加 admin 函数单测

### 前端
- **routes/_authenticated/keys/index.tsx**: `apiKeySearchSchema` 新增 `view/username/group` 字段
- **features/keys/components/api-keys-table.tsx**: 新增 Tabs 组件，条件渲染双 Tab（管理员）
- **features/keys/components/api-keys-columns.tsx**: 改为 `getApiKeyColumns(view, isAdmin, t)` 函数，`view=all` 时插入 username 列
- **features/keys/components/api-keys-provider.tsx**: 根据 `view` 切换 endpoint，请求守卫拦截非管理员
- **features/keys/components/data-table-row-actions.tsx**: 编辑/删除根据 `view` 切换接口
- **features/keys/api.ts**: 新增 `getAllTokensAdmin` / `searchAllTokensAdmin` / `updateTokenAdmin` / `deleteTokenAdmin` API 调用
- **web/default/src/i18n/locales/zh.json**: 新增 6 个键（My Tokens / All Tokens / Owner / Filter by username / Filter by status / Filter by group）
- **web/default/src/i18n/locales/en.json**: 同上英文翻译

---

## Task 1: Model 层 - Token 结构扩展 + 批量查 username

**Files:**
- Modify: `model/token.go:14-36` (Token 结构体定义处)
- Modify: `model/user.go` (文件末尾追加新函数)

- [ ] **Step 1.1: Token 结构体新增 Username 字段**

打开 `model/token.go`，在 `DeptName` 字段下方新增：

```go
type Token struct {
	// ... 现有字段（Id, UserId, Key, Status, Name, etc.）
	DeptId             int            `json:"dept_id" gorm:"type:int;default:0;index"`
	DeptName           string         `json:"dept_name" gorm:"-"`  // 已有
	Username           string         `json:"username" gorm:"-"`   // 新增
	Remark             string         `json:"remark" gorm:"type:varchar(200);default:''"`
	// ... 其余字段
}
```

- [ ] **Step 1.2: 实现 GetUsernamesByIds 批量查询**

在 `model/user.go` 文件末尾追加：

```go
// GetUsernamesByIds 批量查询用户 ID 到用户名的映射，避免 N+1 查询
// 返回 map[userId]username，不存在的 ID 不包含在 map 中
func GetUsernamesByIds(userIds []int) (map[int]string, error) {
	if len(userIds) == 0 {
		return make(map[int]string), nil
	}
	
	var users []struct {
		Id       int    `gorm:"column:id"`
		Username string `gorm:"column:username"`
	}
	
	err := DB.Table("users").Select("id, username").Where("id IN ?", userIds).Find(&users).Error
	if err != nil {
		return nil, err
	}
	
	result := make(map[int]string, len(users))
	for _, u := range users {
		result[u.Id] = u.Username
	}
	return result, nil
}
```

- [ ] **Step 1.3: 编写 GetUsernamesByIds 单测**

在 `model/user.go` 同级目录新建或编辑 `user_test.go`，追加测试：

```go
func TestGetUsernamesByIds(t *testing.T) {
	// 准备测试数据：创建 3 个用户
	user1 := &User{Username: "alice", Password: "12345678", Role: RoleCommonUser}
	user2 := &User{Username: "bob", Password: "12345678", Role: RoleCommonUser}
	user3 := &User{Username: "charlie", Password: "12345678", Role: RoleAdminUser}
	
	_ = user1.Insert()
	_ = user2.Insert()
	_ = user3.Insert()
	defer func() {
		_ = DeleteUserById(user1.Id)
		_ = DeleteUserById(user2.Id)
		_ = DeleteUserById(user3.Id)
	}()
	
	// 测试批量查询
	idToName, err := GetUsernamesByIds([]int{user1.Id, user3.Id})
	if err != nil {
		t.Fatalf("GetUsernamesByIds failed: %v", err)
	}
	if len(idToName) != 2 {
		t.Errorf("Expected 2 results, got %d", len(idToName))
	}
	if idToName[user1.Id] != "alice" {
		t.Errorf("Expected alice, got %s", idToName[user1.Id])
	}
	if idToName[user3.Id] != "charlie" {
		t.Errorf("Expected charlie, got %s", idToName[user3.Id])
	}
	
	// 测试空切片
	emptyMap, err := GetUsernamesByIds([]int{})
	if err != nil {
		t.Fatalf("GetUsernamesByIds with empty slice failed: %v", err)
	}
	if len(emptyMap) != 0 {
		t.Errorf("Expected empty map, got %d items", len(emptyMap))
	}
}
```

- [ ] **Step 1.4: 运行测试验证**

```bash
go test -v ./model -run TestGetUsernamesByIds
```

Expected: `PASS` - 批量查询正确返回 username 映射，空切片返回空 map

- [ ] **Step 1.5: 提交**

```bash
git add model/token.go model/user.go model/user_test.go
git commit -m "feat(model): Token 新增 Username 字段 + GetUsernamesByIds 批量查询

- Token 结构体新增非持久化 Username 字段（与 DeptName 同模式）
- GetUsernamesByIds 一次查询避免 N+1
- 单测覆盖批量查询和空切片场景

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 2: Model 层 - Admin 专用 Token 查询函数

**Files:**
- Modify: `model/token.go` (文件末尾追加)

- [ ] **Step 2.1: 实现 GetAllTokensForAdmin 全量分页**

在 `model/token.go` 末尾追加：

```go
// GetAllTokensForAdmin 查询所有用户的令牌，不带 userId 过滤，按 id desc
func GetAllTokensForAdmin(startIdx int, num int) ([]*Token, error) {
	var tokens []*Token
	err := DB.Order("id desc").Limit(num).Offset(startIdx).Find(&tokens).Error
	return tokens, err
}

// CountAllTokens 统计所有令牌总数
func CountAllTokens() (int64, error) {
	var count int64
	err := DB.Model(&Token{}).Count(&count).Error
	return count, err
}
```

- [ ] **Step 2.2: 实现 GetTokenByIdForAdmin 跨用户读取**

在上方代码后追加：

```go
// GetTokenByIdForAdmin 跨用户读取令牌，不带 userId 约束，仅供 admin controller 调用
func GetTokenByIdForAdmin(id int) (*Token, error) {
	var token Token
	err := DB.Where("id = ?", id).First(&token).Error
	return &token, HandleNotFound(err, "token")
}
```

- [ ] **Step 2.3: 定义 AdminTokenSearchParams 结构体**

在 `GetTokenByIdForAdmin` 函数后追加：

```go
// AdminTokenSearchParams 管理员全局搜索令牌的参数
type AdminTokenSearchParams struct {
	Keyword  string // 令牌名 LIKE（复用 sanitizeLikePattern）
	Token    string // 密钥精确/前缀
	Username string // 用户名 LIKE（join users 表）
	Status   *int   // nil=不过滤，非 nil 按状态筛选
	Group    string // 分组精确匹配
}
```

- [ ] **Step 2.4: 实现 SearchAllTokensForAdmin 多维搜索**

在上方结构体后追加：

```go
// SearchAllTokensForAdmin 管理员多维搜索所有用户令牌
// 支持按 keyword(令牌名) / token(密钥) / username(用户名) / status / group 搜索
func SearchAllTokensForAdmin(params AdminTokenSearchParams, offset int, limit int) ([]*Token, int64, error) {
	// model 层强制截断
	if limit <= 0 || limit > searchHardLimit {
		limit = searchHardLimit
	}
	if offset < 0 {
		offset = 0
	}

	// 去除密钥前缀
	if params.Token != "" {
		params.Token = strings.TrimPrefix(params.Token, "sk-")
	}

	baseQuery := DB.Model(&Token{})

	// 按用户名搜索：先查 users 表得到 userId 列表，再 WHERE user_id IN (...)
	if params.Username != "" {
		usernamePattern, err := sanitizeLikePattern(params.Username)
		if err != nil {
			return nil, 0, err
		}
		var userIds []int
		err = DB.Table("users").Select("id").Where("username LIKE ? ESCAPE '!'", usernamePattern).Pluck("id", &userIds).Error
		if err != nil {
			common.SysLog("failed to search users by username: " + err.Error())
			return nil, 0, errors.New("查询用户失败")
		}
		if len(userIds) == 0 {
			// 无匹配用户，返回空列表
			return []*Token{}, 0, nil
		}
		baseQuery = baseQuery.Where("user_id IN ?", userIds)
	}

	// 令牌名 LIKE
	if params.Keyword != "" {
		keywordPattern, err := sanitizeLikePattern(params.Keyword)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where("name LIKE ? ESCAPE '!'", keywordPattern)
	}

	// 密钥精确/前缀
	if params.Token != "" {
		tokenPattern, err := sanitizeLikePattern(params.Token)
		if err != nil {
			return nil, 0, err
		}
		baseQuery = baseQuery.Where("key LIKE ? ESCAPE '!'", tokenPattern)
	}

	// 状态过滤
	if params.Status != nil {
		baseQuery = baseQuery.Where("status = ?", *params.Status)
	}

	// 分组精确匹配（group 是保留字，使用 commonGroupCol）
	if params.Group != "" {
		baseQuery = baseQuery.Where(commonGroupCol+" = ?", params.Group)
	}

	// 统计总数
	var total int64
	err := baseQuery.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	// 分页查询
	var tokens []*Token
	err = baseQuery.Order("id desc").Limit(limit).Offset(offset).Find(&tokens).Error
	return tokens, total, err
}
```

- [ ] **Step 2.5: 编写 model 层单测**

在 `model/token_test.go` 文件末尾追加：

```go
func TestGetAllTokensForAdmin(t *testing.T) {
	// 创建两个用户和各自的令牌
	user1 := &User{Username: "user1", Password: "12345678", Role: RoleCommonUser}
	user2 := &User{Username: "user2", Password: "12345678", Role: RoleCommonUser}
	_ = user1.Insert()
	_ = user2.Insert()
	defer func() {
		_ = DeleteUserById(user1.Id)
		_ = DeleteUserById(user2.Id)
	}()

	key1, _ := common.GenerateKey()
	key2, _ := common.GenerateKey()
	token1 := &Token{UserId: user1.Id, Name: "token1", Key: key1, Status: TokenStatusEnabled}
	token2 := &Token{UserId: user2.Id, Name: "token2", Key: key2, Status: TokenStatusEnabled}
	_ = token1.Insert()
	_ = token2.Insert()
	defer func() {
		_ = DeleteTokenById(token1.Id, user1.Id)
		_ = DeleteTokenById(token2.Id, user2.Id)
	}()

	// 全量查询
	tokens, err := GetAllTokensForAdmin(0, 10)
	if err != nil {
		t.Fatalf("GetAllTokensForAdmin failed: %v", err)
	}
	if len(tokens) < 2 {
		t.Errorf("Expected at least 2 tokens, got %d", len(tokens))
	}

	// 统计总数
	total, err := CountAllTokens()
	if err != nil {
		t.Fatalf("CountAllTokens failed: %v", err)
	}
	if total < 2 {
		t.Errorf("Expected total >= 2, got %d", total)
	}
}

func TestSearchAllTokensForAdmin(t *testing.T) {
	// 创建测试用户和令牌
	user := &User{Username: "searchtest", Password: "12345678", Role: RoleCommonUser}
	_ = user.Insert()
	defer func() { _ = DeleteUserById(user.Id) }()

	key, _ := common.GenerateKey()
	token := &Token{UserId: user.Id, Name: "test-token", Key: key, Status: TokenStatusEnabled, Group: "test-group"}
	_ = token.Insert()
	defer func() { _ = DeleteTokenById(token.Id, user.Id) }()

	// 按用户名搜索
	status := TokenStatusEnabled
	params := AdminTokenSearchParams{Username: "searchtest", Status: &status}
	tokens, total, err := SearchAllTokensForAdmin(params, 0, 10)
	if err != nil {
		t.Fatalf("SearchAllTokensForAdmin failed: %v", err)
	}
	if total < 1 {
		t.Errorf("Expected at least 1 token, got %d", total)
	}
	if len(tokens) < 1 || tokens[0].UserId != user.Id {
		t.Errorf("Expected token belongs to user %d", user.Id)
	}

	// 按分组搜索
	params2 := AdminTokenSearchParams{Group: "test-group"}
	tokens2, total2, err := SearchAllTokensForAdmin(params2, 0, 10)
	if err != nil {
		t.Fatalf("SearchAllTokensForAdmin by group failed: %v", err)
	}
	if total2 < 1 {
		t.Errorf("Expected at least 1 token in test-group, got %d", total2)
	}

	// username 无匹配返回空
	params3 := AdminTokenSearchParams{Username: "nonexistent"}
	tokens3, total3, err := SearchAllTokensForAdmin(params3, 0, 10)
	if err != nil {
		t.Fatalf("SearchAllTokensForAdmin with no match failed: %v", err)
	}
	if total3 != 0 || len(tokens3) != 0 {
		t.Errorf("Expected empty result, got total=%d, len=%d", total3, len(tokens3))
	}
}
```

- [ ] **Step 2.6: 运行 model 层测试**

```bash
go test -v ./model -run "TestGetAllTokensForAdmin|TestSearchAllTokensForAdmin"
```

Expected: `PASS` - 全量查询、多维搜索、空结果均正确

- [ ] **Step 2.7: 提交**

```bash
git add model/token.go model/token_test.go
git commit -m "feat(model): 管理员专用 Token 查询函数

- GetAllTokensForAdmin / CountAllTokens 全量分页
- GetTokenByIdForAdmin 跨用户读取
- SearchAllTokensForAdmin 五维搜索（keyword/token/username/status/group）
- 单测覆盖查询正确性和边界（无匹配返回空）

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 3: Controller 层 - Admin Token 接口实现

**Files:**
- Modify: `controller/token.go` (文件末尾追加)

- [ ] **Step 3.1: 实现 buildMaskedTokenResponsesForAdmin 填充 username**

在 `controller/token.go` 文件末尾追加：

```go
// buildMaskedTokenResponsesForAdmin 管理员视图：掩码 + 填充 dept_name + 填充 username
func buildMaskedTokenResponsesForAdmin(tokens []*model.Token) []*model.Token {
	if len(tokens) == 0 {
		return []*model.Token{}
	}

	// 先复用现有逻辑填充 dept_name 和掩码
	maskedTokens := buildMaskedTokenResponses(tokens)

	// 收集 userId 去重
	userIds := make(map[int]bool)
	for _, token := range maskedTokens {
		if token.UserId > 0 {
			userIds[token.UserId] = true
		}
	}

	// 批量查 username
	userIdSlice := make([]int, 0, len(userIds))
	for id := range userIds {
		userIdSlice = append(userIdSlice, id)
	}
	idToName, err := model.GetUsernamesByIds(userIdSlice)
	if err != nil {
		common.SysLog("failed to get usernames: " + err.Error())
		// 失败时继续，username 留空
		idToName = make(map[int]string)
	}

	// 填充 username
	for _, token := range maskedTokens {
		if name, ok := idToName[token.UserId]; ok {
			token.Username = name
		}
	}

	return maskedTokens
}
```

- [ ] **Step 3.2: 实现 GetAllTokensAdmin 全量分页接口**

在上方函数后追加：

```go
// GetAllTokensAdmin 管理员查询所有用户的令牌列表（分页）
func GetAllTokensAdmin(c *gin.Context) {
	// 显式校验管理员角色（虽然路由层已校验，仍双重确认）
	if c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorI18n(c, i18n.MsgUnauthorized)
		return
	}

	pageInfo := common.GetPageQuery(c)
	tokens, err := model.GetAllTokensForAdmin(pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	total, _ := model.CountAllTokens()
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(buildMaskedTokenResponsesForAdmin(tokens))
	common.ApiSuccess(c, pageInfo)
}
```

- [ ] **Step 3.3: 实现 SearchAllTokensAdmin 多维搜索接口**

在上方函数后追加：

```go
// SearchAllTokensAdmin 管理员多维搜索所有用户令牌
func SearchAllTokensAdmin(c *gin.Context) {
	if c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorI18n(c, i18n.MsgUnauthorized)
		return
	}

	keyword := c.Query("keyword")
	token := c.Query("token")
	username := c.Query("username")
	group := c.Query("group")

	var status *int
	if statusStr := c.Query("status"); statusStr != "" {
		if s, err := strconv.Atoi(statusStr); err == nil {
			status = &s
		}
	}

	pageInfo := common.GetPageQuery(c)

	params := model.AdminTokenSearchParams{
		Keyword:  keyword,
		Token:    token,
		Username: username,
		Status:   status,
		Group:    group,
	}

	tokens, total, err := model.SearchAllTokensForAdmin(params, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(buildMaskedTokenResponsesForAdmin(tokens))
	common.ApiSuccess(c, pageInfo)
}
```

- [ ] **Step 3.4: 实现 UpdateTokenAdmin 跨用户更新接口**

在上方函数后追加：

```go
// UpdateTokenAdmin 管理员跨用户更新令牌（不校验 userId 匹配）
func UpdateTokenAdmin(c *gin.Context) {
	if c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorI18n(c, i18n.MsgUnauthorized)
		return
	}

	token := model.Token{}
	err := c.ShouldBindJSON(&token)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if len(token.Name) > 50 {
		common.ApiErrorI18n(c, i18n.MsgTokenNameTooLong)
		return
	}

	if !token.UnlimitedQuota {
		if token.RemainQuota < 0 {
			common.ApiErrorI18n(c, i18n.MsgTokenQuotaNegative)
			return
		}
		maxQuotaValue := int((1000000000 * common.QuotaPerUnit))
		if token.RemainQuota > maxQuotaValue {
			common.ApiErrorI18n(c, i18n.MsgTokenQuotaExceedMax, map[string]any{"Max": maxQuotaValue})
			return
		}
	}

	// 跨用户读取（不带 userId 约束）
	cleanToken, err := model.GetTokenByIdForAdmin(token.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 状态校验（复用原有逻辑）
	if token.Status == common.TokenStatusEnabled {
		if cleanToken.Status == common.TokenStatusExpired && cleanToken.ExpiredTime <= common.GetTimestamp() && cleanToken.ExpiredTime != -1 {
			common.ApiErrorI18n(c, i18n.MsgTokenExpiredCannotEnable)
			return
		}
		if cleanToken.Status == common.TokenStatusExhausted && cleanToken.RemainQuota <= 0 && !cleanToken.UnlimitedQuota {
			common.ApiErrorI18n(c, i18n.MsgTokenExhaustedCannotEable)
			return
		}
	}

	// 应用管理员策略（RPMLimit / ChannelRoute）
	if !applyAdminTokenPolicy(c, &token) {
		return
	}

	// 部门额度校验
	deptId := token.DeptId
	if deptId == 0 {
		deptId = cleanToken.DeptId
	}
	if deptId > 0 && !token.UnlimitedQuota && token.RemainQuota > 0 {
		if err := validateTokenQuotaAgainstDept(c, deptId, cleanToken.Id, token.RemainQuota); err != nil {
			return
		}
	}

	// 更新字段（复用原有逻辑）
	cleanToken.Name = token.Name
	cleanToken.ExpiredTime = token.ExpiredTime
	cleanToken.RemainQuota = token.RemainQuota
	cleanToken.UnlimitedQuota = token.UnlimitedQuota
	cleanToken.ModelLimitsEnabled = token.ModelLimitsEnabled
	cleanToken.ModelLimits = token.ModelLimits
	cleanToken.AllowIps = token.AllowIps
	cleanToken.Group = token.Group
	cleanToken.CrossGroupRetry = token.CrossGroupRetry
	cleanToken.DeptId = token.DeptId
	cleanToken.Remark = token.Remark
	cleanToken.RPMLimit = token.RPMLimit
	cleanToken.ChannelRouteEnabled = token.ChannelRouteEnabled
	cleanToken.ChannelRouteId = token.ChannelRouteId

	err = cleanToken.Update()
	if err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    buildMaskedTokenResponse(cleanToken),
	})
}
```

- [ ] **Step 3.5: 实现 DeleteTokenAdmin 跨用户删除接口**

在上方函数后追加：

```go
// DeleteTokenAdmin 管理员跨用户删除令牌
func DeleteTokenAdmin(c *gin.Context) {
	if c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorI18n(c, i18n.MsgUnauthorized)
		return
	}

	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 跨用户读取，确认存在
	token, err := model.GetTokenByIdForAdmin(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 直接删除（不校验 userId）
	err = model.DB.Delete(&model.Token{}, id).Error
	if err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("已删除用户 %d 的令牌 %d", token.UserId, id),
	})
}
```

- [ ] **Step 3.6: 提交 controller 层**

```bash
git add controller/token.go
git commit -m "feat(controller): 管理员 Token 接口实现

- buildMaskedTokenResponsesForAdmin 批量填充 username（避免 N+1）
- GetAllTokensAdmin 全量分页
- SearchAllTokensAdmin 五维搜索
- UpdateTokenAdmin 跨用户更新（复用 validateTokenQuotaAgainstDept）
- DeleteTokenAdmin 跨用户删除
- 每个接口显式二次校验 role >= 10

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 4: 路由挂载 + 后端单测

**Files:**
- Modify: `router/api-router.go:269-292` (在现有 tokenRoute 后追加 adminTokenRoute)
- Create: `controller/token_admin_test.go` (新建完整单测文件)

- [ ] **Step 4.1: 挂载 admin token 路由**

打开 `router/api-router.go`，在现有 `tokenRoute` group（约 269-292 行）后追加：

```go
		// 管理员专用：全局 Token 管理（跨用户查询/编辑/删除）
		adminTokenRoute := apiRouter.Group("/token")
		adminTokenRoute.Use(middleware.AdminAuth())
		{
			adminTokenRoute.GET("/all", controller.GetAllTokensAdmin)
			adminTokenRoute.GET("/all/search", middleware.SearchRateLimit(), controller.SearchAllTokensAdmin)
			adminTokenRoute.PUT("/all", controller.UpdateTokenAdmin)
			adminTokenRoute.DELETE("/all/:id", controller.DeleteTokenAdmin)
		}
```

- [ ] **Step 4.2: 编写 controller 权限校验单测**

新建 `controller/token_admin_test.go`，写入前半部分：

```go
package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// TestGetAllTokensAdmin_PermissionCheck 权限校验：普通用户拒绝，管理员通过
func TestGetAllTokensAdmin_PermissionCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 创建普通用户和管理员
	commonUser := &model.User{Username: "common", Password: "12345678", Role: common.RoleCommonUser}
	adminUser := &model.User{Username: "admin", Password: "12345678", Role: common.RoleAdminUser}
	_ = commonUser.Insert()
	_ = adminUser.Insert()
	defer func() {
		_ = model.DeleteUserById(commonUser.Id)
		_ = model.DeleteUserById(adminUser.Id)
	}()

	// 测试普通用户访问 /api/token/all → 403
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/token/all?page=1&pageSize=10", nil)
	c.Set("id", commonUser.Id)
	c.Set("role", commonUser.Role)

	GetAllTokensAdmin(c)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200 (ApiError writes 200), got %d", w.Code)
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["success"] != false {
		t.Errorf("Expected success=false for common user, got %v", resp["success"])
	}

	// 测试管理员访问 → 200
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest("GET", "/api/token/all?page=1&pageSize=10", nil)
	c2.Set("id", adminUser.Id)
	c2.Set("role", adminUser.Role)

	GetAllTokensAdmin(c2)

	if w2.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w2.Code)
	}
	var resp2 map[string]interface{}
	_ = json.Unmarshal(w2.Body.Bytes(), &resp2)
	if resp2["success"] != true {
		t.Errorf("Expected success=true for admin user, got %v", resp2["success"])
	}
}
```

- [ ] **Step 4.3: 编写跨用户操作和 username 填充单测**

在 `token_admin_test.go` 末尾追加：

```go
// TestSearchAllTokensAdmin_UsernameFilter 按用户名搜索 + username 字段填充
func TestSearchAllTokensAdmin_UsernameFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 创建管理员和两个普通用户
	admin := &model.User{Username: "admin2", Password: "12345678", Role: common.RoleAdminUser}
	user1 := &model.User{Username: "alice", Password: "12345678", Role: common.RoleCommonUser}
	user2 := &model.User{Username: "bob", Password: "12345678", Role: common.RoleCommonUser}
	_ = admin.Insert()
	_ = user1.Insert()
	_ = user2.Insert()
	defer func() {
		_ = model.DeleteUserById(admin.Id)
		_ = model.DeleteUserById(user1.Id)
		_ = model.DeleteUserById(user2.Id)
	}()

	// 为 alice 创建令牌
	key, _ := common.GenerateKey()
	token := &model.Token{UserId: user1.Id, Name: "alice-token", Key: key, Status: common.TokenStatusEnabled}
	_ = token.Insert()
	defer func() { _ = model.DeleteTokenById(token.Id, user1.Id) }()

	// 管理员按 username=alice 搜索
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/token/all/search?username=alice&page=1&pageSize=10", nil)
	c.Set("id", admin.Id)
	c.Set("role", admin.Role)

	SearchAllTokensAdmin(c)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["success"] != true {
		t.Fatalf("Expected success=true, got %v", resp["success"])
	}

	data := resp["data"].(map[string]interface{})
	items := data["items"].([]interface{})
	if len(items) < 1 {
		t.Errorf("Expected at least 1 token for alice, got %d", len(items))
	}

	// 验证 username 字段填充正确
	firstToken := items[0].(map[string]interface{})
	if firstToken["username"] != "alice" {
		t.Errorf("Expected username=alice, got %v", firstToken["username"])
	}
}

// TestUpdateTokenAdmin_CrossUser 管理员更新他人令牌
func TestUpdateTokenAdmin_CrossUser(t *testing.T) {
	gin.SetMode(gin.TestMode)

	admin := &model.User{Username: "admin3", Password: "12345678", Role: common.RoleAdminUser}
	user := &model.User{Username: "target", Password: "12345678", Role: common.RoleCommonUser}
	_ = admin.Insert()
	_ = user.Insert()
	defer func() {
		_ = model.DeleteUserById(admin.Id)
		_ = model.DeleteUserById(user.Id)
	}()

	key, _ := common.GenerateKey()
	token := &model.Token{UserId: user.Id, Name: "old-name", Key: key, Status: common.TokenStatusEnabled, RemainQuota: 1000}
	_ = token.Insert()
	defer func() { _ = model.DeleteTokenById(token.Id, user.Id) }()

	// 管理员更新他人令牌
	updateJSON := `{"id":` + strconv.Itoa(token.Id) + `,"name":"new-name","remain_quota":2000,"unlimited_quota":false,"expired_time":-1}`
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("PUT", "/api/token/all", strings.NewReader(updateJSON))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", admin.Id)
	c.Set("role", admin.Role)

	UpdateTokenAdmin(c)

	if w.Code != http.StatusOK {
		t.Fatalf("Expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["success"] != true {
		t.Fatalf("Expected success=true, got %v", resp["success"])
	}

	// 验证数据库已更新
	updated, _ := model.GetTokenByIdForAdmin(token.Id)
	if updated.Name != "new-name" {
		t.Errorf("Expected name=new-name, got %s", updated.Name)
	}
	if updated.RemainQuota != 2000 {
		t.Errorf("Expected quota=2000, got %d", updated.RemainQuota)
	}
}
```

- [ ] **Step 4.4: 运行后端单测**

```bash
go test -v ./controller -run "TestGetAllTokensAdmin|TestSearchAllTokensAdmin|TestUpdateTokenAdmin"
go test -v ./model -run "TestGetAllTokensForAdmin|TestSearchAllTokensForAdmin"
```

Expected: `PASS` - 权限校验、跨用户操作、username 填充、多维搜索均通过

- [ ] **Step 4.5: 提交路由和单测**

```bash
git add router/api-router.go controller/token_admin_test.go
git commit -m "feat(router+test): 管理员 Token 路由挂载 + 单测

- adminTokenRoute group + AdminAuth 中间件
- 挂载 GET/PUT/DELETE /api/token/all*
- 单测覆盖权限校验、跨用户操作、username 填充、多维搜索

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 5: 前端路由 Schema 扩展

**Files:**
- Modify: `web/default/src/routes/_authenticated/keys/index.tsx:24-32`

- [ ] **Step 5.1: 扩展 apiKeySearchSchema**

打开 `routes/_authenticated/keys/index.tsx`，修改 `apiKeySearchSchema` 定义：

```ts
const apiKeySearchSchema = z.object({
  page: z.number().optional().catch(1),
  pageSize: z.number().optional().catch(10),
  status: z
    .array(z.enum(API_KEY_STATUS_OPTIONS.map((s) => s.value as `${number}`)))
    .optional()
    .catch([]),
  filter: z.string().optional().catch(''),
  // ↓ 新增三个字段
  view: z.enum(['my', 'all']).optional().catch('my'),
  username: z.string().optional().catch(''),
  group: z.string().optional().catch(''),
})
```

- [ ] **Step 5.2: 验证 TypeScript 编译**

```bash
cd web/default
bun run build
```

Expected: 无类型错误，构建通过

- [ ] **Step 5.3: 提交**

```bash
git add web/default/src/routes/_authenticated/keys/index.tsx
git commit -m "feat(routes): keys 路由 schema 新增 view/username/group

- view: 'my' | 'all' 切换模式
- username: 管理员搜索用户名
- group: 管理员按分组筛选

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 6: 前端 API 层新增 Admin 接口

**Files:**
- Modify: `web/default/src/features/keys/api.ts` (文件末尾追加)

- [ ] **Step 6.1: 新增 getAllTokensAdmin 和 searchAllTokensAdmin**

在 `features/keys/api.ts` 文件末尾追加：

```ts
// 管理员专用：查询所有用户令牌
export async function getAllTokensAdmin(params: {
  page: number
  pageSize: number
}) {
  const response = await fetch(
    `/api/token/all?page=${params.page}&pageSize=${params.pageSize}`,
    {
      method: 'GET',
      headers: { 'Content-Type': 'application/json' },
    }
  )
  if (!response.ok) throw new Error('Failed to fetch all tokens')
  return response.json()
}

// 管理员专用：多维搜索所有用户令牌
export async function searchAllTokensAdmin(params: {
  page: number
  pageSize: number
  keyword?: string
  token?: string
  username?: string
  status?: number
  group?: string
}) {
  const query = new URLSearchParams()
  query.append('page', params.page.toString())
  query.append('pageSize', params.pageSize.toString())
  if (params.keyword) query.append('keyword', params.keyword)
  if (params.token) query.append('token', params.token)
  if (params.username) query.append('username', params.username)
  if (params.status !== undefined) query.append('status', params.status.toString())
  if (params.group) query.append('group', params.group)

  const response = await fetch(`/api/token/all/search?${query.toString()}`, {
    method: 'GET',
    headers: { 'Content-Type': 'application/json' },
  })
  if (!response.ok) throw new Error('Failed to search all tokens')
  return response.json()
}

// 管理员专用：跨用户更新令牌
export async function updateTokenAdmin(token: any) {
  const response = await fetch('/api/token/all', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(token),
  })
  if (!response.ok) throw new Error('Failed to update token')
  return response.json()
}

// 管理员专用：跨用户删除令牌
export async function deleteTokenAdmin(tokenId: number) {
  const response = await fetch(`/api/token/all/${tokenId}`, {
    method: 'DELETE',
    headers: { 'Content-Type': 'application/json' },
  })
  if (!response.ok) throw new Error('Failed to delete token')
  return response.json()
}
```

- [ ] **Step 6.2: 验证 TypeScript 编译**

```bash
cd web/default
bun run build
```

Expected: 无错误

- [ ] **Step 6.3: 提交**

```bash
git add web/default/src/features/keys/api.ts
git commit -m "feat(api): 新增管理员 Token API 调用函数

- getAllTokensAdmin / searchAllTokensAdmin 查询
- updateTokenAdmin / deleteTokenAdmin 跨用户操作

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 7: 前端列定义改造（动态列 + Owner 列）

**Files:**
- Modify: `web/default/src/features/keys/components/api-keys-columns.tsx`

- [ ] **Step 7.1: 改为函数形式接受 view 参数**

打开 `api-keys-columns.tsx`，把现有 `export const apiKeysColumns: ColumnDef<ApiKey>[] = [...]` 改造为函数：

```tsx
import type { TFunction } from 'i18next'
import type { ColumnDef } from '@tanstack/react-table'

export function getApiKeyColumns(
  view: 'my' | 'all',
  isAdmin: boolean,
  t: TFunction
): ColumnDef<ApiKey>[] {
  const columns: ColumnDef<ApiKey>[] = [
    // ... 现有列定义（select / name / remark / status / quota / group / dept_name / key 等）
  ]

  // view='all' 时在令牌名（name）列后插入 Owner 列
  if (view === 'all' && isAdmin) {
    const nameIdx = columns.findIndex((c) => (c as any).accessorKey === 'name')
    columns.splice(nameIdx + 1, 0, {
      accessorKey: 'username',
      header: t('Owner'),
      cell: ({ row }) => <span>{row.original.username || '-'}</span>,
      enableSorting: false,
      enableHiding: true,
    })
  }

  return columns
}
```

> **注意**：保留现有所有列定义，仅改为函数形式。`ApiKey` 类型需在 `features/keys/types.ts` 中新增 `username?: string` 字段。

- [ ] **Step 7.2: ApiKey 类型扩展**

打开 `features/keys/types.ts`，找到 `ApiKey` 类型定义，新增字段：

```ts
export type ApiKey = {
  // ... 现有字段
  dept_name?: string
  username?: string  // ← 新增
  // ... 其余字段
}
```

- [ ] **Step 7.3: 替换所有引用旧 columns 的位置**

搜索所有使用 `apiKeysColumns` 的位置：

```bash
grep -rn "apiKeysColumns" web/default/src/features/keys/
```

将每处替换为 `getApiKeyColumns(view, isAdmin, t)`。

- [ ] **Step 7.4: 验证编译**

```bash
cd web/default
bun run build
```

Expected: 无类型错误

- [ ] **Step 7.5: 提交**

```bash
git add web/default/src/features/keys/components/api-keys-columns.tsx web/default/src/features/keys/types.ts
git commit -m "feat(columns): 动态列定义支持 Owner 列

- apiKeysColumns 改为 getApiKeyColumns(view, isAdmin, t)
- view=all 时在令牌名后插入 username 列
- ApiKey 类型新增 username 可选字段

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 8: 前端 Provider 改造（数据请求按 view 切换）

**Files:**
- Modify: `web/default/src/features/keys/components/api-keys-provider.tsx`

- [ ] **Step 8.1: 引入 view 和 isAdmin 状态**

在 `ApiKeysProvider` 组件内部，新增：

```tsx
import { useUserStore } from '@/stores/auth-store'
import { Route as KeysRoute } from '@/routes/_authenticated/keys/'
import {
  getAllTokensAdmin,
  searchAllTokensAdmin,
  updateTokenAdmin,
  deleteTokenAdmin,
} from '../api'

export function ApiKeysProvider({ children }: { children: React.ReactNode }) {
  const userRole = useUserStore((state) => state.user?.role ?? 0)
  const isAdmin = userRole >= 10

  const search = KeysRoute.useSearch()
  // 非管理员强制 my
  const view: 'my' | 'all' = isAdmin ? (search.view ?? 'my') : 'my'

  // ... 原有 useDialogState 等逻辑
}
```

- [ ] **Step 8.2: 改造 useQuery 根据 view 切换 endpoint**

找到现有 `useQuery` 调用，改为：

```tsx
const { data, isLoading } = useQuery({
  queryKey: ['tokens', view, search.page, search.pageSize, search.filter, search.username, search.group, search.status],
  queryFn: async () => {
    // 请求守卫：非管理员尝试访问 all 视图直接抛错
    if (view === 'all' && !isAdmin) {
      throw new Error('Permission denied')
    }

    const hasSearch = !!(search.filter || search.username || search.group || (search.status && search.status.length > 0))

    if (view === 'all') {
      if (hasSearch) {
        return searchAllTokensAdmin({
          page: search.page ?? 1,
          pageSize: search.pageSize ?? 10,
          keyword: search.filter,
          username: search.username,
          group: search.group,
          status: search.status?.length ? Number(search.status[0]) : undefined,
        })
      }
      return getAllTokensAdmin({
        page: search.page ?? 1,
        pageSize: search.pageSize ?? 10,
      })
    }

    // view === 'my'：复用现有 my 接口（保持原逻辑不变）
    return /* 原有的 getTokens / searchTokens 调用 */
  },
})
```

> **注意**：保留原 `view='my'` 的请求逻辑完全不变，避免影响普通用户。

- [ ] **Step 8.3: Context 暴露 view / isAdmin**

修改 `ApiKeysContextType`：

```tsx
type ApiKeysContextType = {
  open: ApiKeysDialogType | null
  setOpen: (str: ApiKeysDialogType | null) => void
  currentRow: ApiKey | null
  setCurrentRow: React.Dispatch<React.SetStateAction<ApiKey | null>>
  // ↓ 新增
  view: 'my' | 'all'
  isAdmin: boolean
}
```

并在 `ApiKeysContext value={...}` 中传入 `view, isAdmin`。

- [ ] **Step 8.4: 验证编译**

```bash
cd web/default
bun run build
```

Expected: 无类型错误

- [ ] **Step 8.5: 提交**

```bash
git add web/default/src/features/keys/components/api-keys-provider.tsx
git commit -m "feat(provider): Provider 按 view 切换 API + 请求守卫

- 读取 search.view 和 userStore.role，非管理员强制 view='my'
- view='all' 时调 admin 接口，请求前守卫拦截非管理员
- queryKey 包含 view 和搜索参数，切换自动重新拉取
- Context 暴露 view 和 isAdmin

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 9: 前端 Table 组件增加 Tabs UI

**Files:**
- Modify: `web/default/src/features/keys/components/api-keys-table.tsx`

- [ ] **Step 9.1: 引入 Tabs 组件并渲染双 Tab**

打开 `api-keys-table.tsx`，在文件顶部追加导入：

```tsx
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useNavigate } from '@tanstack/react-router'
import { useApiKeys } from './api-keys-provider'
import { getApiKeyColumns } from './api-keys-columns'
```

在 `ApiKeysTable` 组件内部，最顶部新增：

```tsx
export function ApiKeysTable() {
  const { t } = useTranslation()
  const { view, isAdmin } = useApiKeys()
  const navigate = useNavigate()

  // 切换 Tab：重置 page=1 + 清空过滤条件
  const handleViewChange = (newView: string) => {
    navigate({
      to: '/keys',
      search: (prev) => ({
        ...prev,
        view: newView as 'my' | 'all',
        page: 1,
        filter: '',
        username: '',
        group: '',
        status: [],
      }),
    })
  }

  // 列定义按 view 计算
  const columns = React.useMemo(
    () => getApiKeyColumns(view, isAdmin, t),
    [view, isAdmin, t]
  )

  return (
    <div className='flex flex-col gap-4'>
      {/* 管理员才显示 Tabs，非管理员看不到 */}
      {isAdmin && (
        <Tabs value={view} onValueChange={handleViewChange}>
          <TabsList>
            <TabsTrigger value='my'>{t('My Tokens')}</TabsTrigger>
            <TabsTrigger value='all'>{t('All Tokens')}</TabsTrigger>
          </TabsList>
        </Tabs>
      )}

      {/* 现有表格主体（保持不变，仅把 columns 改用上面 useMemo 的结果） */}
      {/* ... 原 DataTable / 搜索框等 */}
    </div>
  )
}
```

- [ ] **Step 9.2: 搜索栏条件渲染额外控件**

在表格主体上方的搜索栏区域，根据 `view='all'` 渲染额外控件：

```tsx
{view === 'all' && isAdmin && (
  <div className='flex gap-2'>
    <Input
      placeholder={t('Filter by username')}
      value={search.username ?? ''}
      onChange={(e) =>
        navigate({
          search: (prev) => ({ ...prev, username: e.target.value, page: 1 }),
        })
      }
    />
    <Input
      placeholder={t('Filter by group')}
      value={search.group ?? ''}
      onChange={(e) =>
        navigate({
          search: (prev) => ({ ...prev, group: e.target.value, page: 1 }),
        })
      }
    />
    {/* status 下拉：复用现有 status 过滤逻辑，无需新增 */}
  </div>
)}
```

> **注意**：现有的"令牌名/密钥"搜索框（`filter`）保持不变，对所有 view 都生效。

- [ ] **Step 9.3: 验证编译**

```bash
cd web/default
bun run build
```

Expected: 无错误

- [ ] **Step 9.4: 提交**

```bash
git add web/default/src/features/keys/components/api-keys-table.tsx
git commit -m "feat(table): 双 Tab UI + 五维搜索栏

- 管理员显示「我的令牌 | 所有令牌」双 Tab
- 切换 Tab 重置分页和过滤条件
- view=all 时额外显示 username/group 搜索框
- columns 按 view 动态计算

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 10: 前端行操作按 view 切换接口

**Files:**
- Modify: `web/default/src/features/keys/components/data-table-row-actions.tsx`
- Modify: `web/default/src/features/keys/components/api-keys-delete-dialog.tsx`
- Modify: `web/default/src/features/keys/components/api-keys-mutate-drawer.tsx`

- [ ] **Step 10.1: 编辑/更新接口按 view 切换**

打开 `api-keys-mutate-drawer.tsx`，找到提交 PUT 请求的位置（搜索 `PUT` 或 `update`），改为：

```tsx
import { useApiKeys } from './api-keys-provider'
import { updateTokenAdmin } from '../api'

// 组件内
const { view } = useApiKeys()

const handleSubmit = async (data: ApiKey) => {
  if (view === 'all') {
    // 调 admin 接口
    await updateTokenAdmin(data)
  } else {
    // 调原有用户接口
    await /* 原有的 updateToken(data) 调用 */
  }
  // 后续 toast / refetch 逻辑保持不变
}
```

- [ ] **Step 10.2: 删除接口按 view 切换**

打开 `api-keys-delete-dialog.tsx`，找到删除请求位置：

```tsx
import { useApiKeys } from './api-keys-provider'
import { deleteTokenAdmin } from '../api'

const { view } = useApiKeys()

const handleDelete = async () => {
  if (view === 'all') {
    await deleteTokenAdmin(currentRow.id)
  } else {
    await /* 原有的 deleteToken 调用 */
  }
}
```

- [ ] **Step 10.3: 批量删除（如有）也需切换**

如果 `api-keys-multi-delete-dialog.tsx` 中支持批量删除，同样按 `view` 区分。如批量接口未提供 admin 变体，则在 `view=all` 时改为循环调用 `deleteTokenAdmin`：

```tsx
if (view === 'all') {
  await Promise.all(selectedIds.map((id) => deleteTokenAdmin(id)))
} else {
  await /* 原有批量删除调用 */
}
```

- [ ] **Step 10.4: 验证编译**

```bash
cd web/default
bun run build
```

Expected: 无错误

- [ ] **Step 10.5: 提交**

```bash
git add web/default/src/features/keys/components/data-table-row-actions.tsx web/default/src/features/keys/components/api-keys-delete-dialog.tsx web/default/src/features/keys/components/api-keys-mutate-drawer.tsx web/default/src/features/keys/components/api-keys-multi-delete-dialog.tsx
git commit -m "feat(actions): 行操作按 view 切换 API 接口

- 编辑/删除根据 view='all' vs 'my' 调不同接口
- view=all 时管理员可跨用户操作令牌
- view=my 时保持原有用户接口路径

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 11: i18n 翻译补全

**Files:**
- Modify: `web/default/src/i18n/locales/zh.json`
- Modify: `web/default/src/i18n/locales/en.json`

- [ ] **Step 11.1: 中文翻译追加**

打开 `web/default/src/i18n/locales/zh.json`，按字母序插入以下键值对：

```json
{
  "All Tokens": "所有令牌",
  "Filter by group": "按分组筛选",
  "Filter by username": "按用户名搜索",
  "My Tokens": "我的令牌",
  "Owner": "所属用户"
}
```

> **注意**：JSON 文件按 key 字母序排列，需找到正确位置插入。

- [ ] **Step 11.2: 英文翻译追加**

打开 `web/default/src/i18n/locales/en.json`，按字母序插入：

```json
{
  "All Tokens": "All Tokens",
  "Filter by group": "Filter by group",
  "Filter by username": "Filter by username",
  "My Tokens": "My Tokens",
  "Owner": "Owner"
}
```

> **注意**：英文 key 即 value，但仍需要在文件中存在以便其他语言 fallback。

- [ ] **Step 11.3: 运行 i18n 同步检查**

```bash
cd web/default
bun run i18n:sync
```

Expected: 无未翻译键警告，所有语言文件键对齐

- [ ] **Step 11.4: 提交**

```bash
git add web/default/src/i18n/locales/zh.json web/default/src/i18n/locales/en.json
git commit -m "i18n: 新增管理员令牌 Tab 相关翻译

- All Tokens / My Tokens / Owner / Filter by username / Filter by group
- 中英文都补全

Co-Authored-By: Claude Opus 4.7 (1M context) <noreply@anthropic.com>"
```

---

## Task 12: 端到端验证（手动）

**Files:** 无文件修改，仅运行验证流程

- [ ] **Step 12.1: 启动后端**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
go run main.go
```

Expected: 服务启动在 `:3000`，连接到 docker postgres（按 [[dev-stack-compose]] 配置）

- [ ] **Step 12.2: 启动前端 dev server**

```bash
cd web/default
bun run dev
```

Expected: 前端启动在 `:5173`

- [ ] **Step 12.3: 浏览器验证 - 非管理员视图**

用普通用户（role=1）登录 → 访问 `/keys`

Expected:
- 只显示单 Tab "我的令牌"（或不显示 Tab，直接是表格）
- 列表只有自己的令牌，无 username 列
- 手动改 URL 为 `/keys?view=all` → 前端强制回退 `my`，Tab 不出现，请求只调 `/api/token`

- [ ] **Step 12.4: 浏览器验证 - 管理员视图**

用管理员（role=10）登录 → 访问 `/keys`

Expected:
- 显示双 Tab "我的令牌 | 所有令牌"
- 默认在"我的令牌"，列表与之前一致
- 点击"所有令牌" → URL 变为 `/keys?view=all`
- 列表显示所有用户令牌，name 列后多出 "所属用户" 列
- 搜索栏额外显示 "按用户名搜索" + "按分组筛选" 输入框

- [ ] **Step 12.5: 浏览器验证 - 五维搜索**

在"所有令牌"Tab 下：
- 输入用户名 `alice` → 列表只显示 alice 的令牌
- 输入分组名 → 列表筛选出该分组令牌
- 选择状态过滤（启用/禁用）→ 列表过滤
- 输入令牌名关键词 → 复用原有 filter 搜索

Expected: 多维条件 AND 组合，结果正确

- [ ] **Step 12.6: 浏览器验证 - 跨用户编辑/删除**

在"所有令牌"Tab 下：
- 选某个非自己的令牌点编辑 → 修改名字 → 保存 → 列表刷新显示新名字
- 选某个非自己的令牌点删除 → 二次确认 → 列表刷新该令牌消失

Expected: 操作成功，数据库已更新

- [ ] **Step 12.7: 浏览器验证 - 权限拦截**

用普通用户登录后，打开浏览器控制台执行：

```js
fetch('/api/token/all?page=1&pageSize=10').then(r => r.json()).then(console.log)
```

Expected: 返回 `{success: false, message: "未授权"}` 或 401/403，不返回令牌数据

- [ ] **Step 12.8: 三库兼容验证（可选，按需）**

如有 SQLite/MySQL 环境，分别切换 `DB_TYPE` 启动后端，重复 Step 12.4-12.6 核心场景。

Expected: SQLite/MySQL/PG 三库下 `username LIKE`、`user_id IN`、`group` 列查询都正常

- [ ] **Step 12.9: 全量测试**

```bash
go test -v ./controller/... ./model/... -run "Token"
```

Expected: 所有 Token 相关测试通过（包括现有用户接口测试不被破坏）

```bash
cd web/default
bun run build
```

Expected: 前端构建无错误

- [ ] **Step 12.10: 验证完成提交**

如有 i18n sync 或 lint 修复，提交：

```bash
git status  # 查看是否有变更
git add -A
git commit -m "chore: 端到端验证 + 修复"
```

否则跳过。

---

## 风险与回滚

| 风险 | 缓解 |
|------|------|
| admin 接口未通过 AdminAuth 中间件 | Task 4 路由层 + Task 3 controller 层双重校验 |
| username 批量查询 N+1 退化 | Task 1 实现批量 `GetUsernamesByIds`，Task 3 单次填充 |
| 前端 URL 篡改绕过权限 | Task 8 请求守卫 + 后端两层校验 |
| 三库 SQL 兼容性 | 使用 GORM 抽象 + `commonGroupCol` 变量（Rule 2） |
| 切 Tab 后过滤条件残留导致空列表 | Task 9 切 Tab 时重置 `page=1` 和过滤参数 |

**回滚**：如出现严重问题，每个 Task 都是独立 commit，可用 `git revert` 逐个撤销。前端 Tab 可用 feature flag 隐藏（如 `if (false && isAdmin)`）作为紧急止损。

---

## 完成标准

- [ ] 所有 Task 1-12 步骤完成并 commit
- [ ] 后端单测全部通过（`go test ./controller/... ./model/...`）
- [ ] 前端构建通过（`bun run build`）
- [ ] 端到端手动验证 8 个场景全部通过（Step 12.3-12.7）
- [ ] 普通用户视图无任何变化（向后兼容）
- [ ] 管理员可在 `/keys?view=all` 查看、搜索、编辑、删除所有用户令牌

