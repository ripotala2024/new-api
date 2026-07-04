# 管理员设置用户日志IP记录开关 + 新建用户默认开启

**日期**: 2026-07-04  
**状态**: 设计完成，待实施

## 需求概述

为管理员提供编辑用户时设置"记录请求与错误日志IP"开关的能力，并让新建用户默认开启该开关。

### 当前状态

- `RecordIpLog` 字段已存在于 `dto.UserSetting`（序列化进 `User.Setting` JSON列）
- 日志写入时 `model/log.go` 的 `RecordErrorLog` 和 `RecordConsumeLog` 读取该字段判定是否记录IP
- 用户只能在个人设置页（`UpdateUserSetting` controller）自己修改
- 管理员编辑/新建用户（`UpdateUser`/`CreateUser`）不涉及 Setting，新用户该开关默认关闭

### 目标

1. 管理员在编辑用户界面可以开关该用户的日志IP记录
2. 新建用户时该开关默认为开启状态
3. 存量用户保持现状（不批量开启）
4. 管理员改的和用户自己在个人设置页改的是同一个值（`UserSetting.RecordIpLog`）

## 设计方案

### 1. 数据模型

**改动点**: `dto/user_settings.go` 去掉 `RecordIpLog` 的 `omitempty` tag

```go
// 修改前
RecordIpLog bool `json:"record_ip_log,omitempty"` 

// 修改后
RecordIpLog bool `json:"record_ip_log"`
```

**理由**: 去掉 `omitempty` 后，`false` 值也会显式写入 JSON（`{"record_ip_log":false}`），让"管理员关闭开关"和"新建默认开启"的语义都干净，DB 里所见即所得。

**兼容性**: 
- 存量用户 `Setting` 为空串或不含该 key → `GetSetting()` 反序列化时读零值 `false`，行为不变
- 去掉 `omitempty` 不影响反序列化（缺 key 仍为 false），只影响序列化时 false 也会写出

### 2. 后端实现

#### 2.1 新建用户默认开启

**文件**: `controller/user.go` - `CreateUser` 函数

在 `cleanUser` 构造后、`InsertWithTx` 前，调用 `SetSetting` 写入初始设置：

```go
cleanUser := model.User{
    Username:    user.Username,
    Password:    user.Password,
    DisplayName: user.DisplayName,
    Role:        user.Role,
    Remark:      user.Remark,
}

// 新用户默认开启日志IP记录
cleanUser.SetSetting(dto.UserSetting{
    RecordIpLog: true,
})

if err := model.DB.Transaction(func(tx *gorm.DB) error {
    if err := cleanUser.InsertWithTx(tx, 0); err != nil {
        return err
    }
    // ... 权限处理
}); err != nil {
    // ... 错误处理
}
```

**结果**: 新用户 `Setting` 列存储 `{"record_ip_log":true}`

#### 2.2 管理员编辑用户时修改开关

**文件**: `controller/user.go` - `UpdateUser` 函数

**当前问题**: `UpdateUser` 直接 `json.Decode` 整个 `updatedUser`，如果前端传了 `Setting` 会整个覆盖，导致用户自设的 webhook/bark 等配置丢失。

**解决方案**: read-modify-write 模式

1. 定义请求结构，显式提取 `record_ip_log` 字段（用指针表示"是否要修改"）
2. 如果非 `nil`，读取现有 Setting，只修改 `RecordIpLog` 字段，保留其他配置
3. 调用 `SetSetting` 写回

```go
type UpdateUserRequest struct {
    model.User
    RecordIpLog *bool `json:"record_ip_log,omitempty"` // 独立字段
}

func UpdateUser(c *gin.Context) {
    var req UpdateUserRequest
    err := json.NewDecoder(c.Request.Body).Decode(&req)
    if err != nil || req.Id == 0 {
        common.ApiErrorI18n(c, i18n.MsgInvalidParams)
        return
    }
    
    updatedUser := req.User
    
    // ... 密码处理、权限检查等原有逻辑
    
    originUser, err := model.GetUserById(updatedUser.Id, false)
    if err != nil {
        common.ApiError(c, err)
        return
    }
    
    // 如果前端传了 record_ip_log，需要 read-modify-write Setting
    if req.RecordIpLog != nil {
        setting := originUser.GetSetting()     // 读取现有 Setting（保留 webhook/bark 等）
        setting.RecordIpLog = *req.RecordIpLog // 只修改这一个字段
        updatedUser.SetSetting(setting)        // 写回
    }
    
    // ... 原有 EditWithTx / 权限 / 缓存失效逻辑
}
```

**关键点**:
- 前端提交时 `record_ip_log` 作为顶层独立字段（不在 `setting` 串里）
- 后端接收后只修改 `UserSetting` 的 `RecordIpLog` 成员，不动其他字段
- 用户自设的通知配置、quota 预警、accept_unset 等全部保留

### 3. 前端实现

需要改动 default（React 19）和 classic（React 18）两套主题。

#### 3.1 default 主题

**改动文件**:
1. `features/users/types.ts` - 添加类型定义
2. `features/users/lib/user-form.ts` - schema / defaults / transform
3. `features/users/components/users-mutate-drawer.tsx` - 表单 Checkbox
4. `features/users/i18n/locales/{zh,en}.json` - 翻译

**① types.ts**

```typescript
export const userSchema = z.object({
  // ... 现有字段
  setting: z.string().optional(),  // 新增：后端返回的 Setting JSON 串
  // ...
})

export interface UserFormData {
  // ... 现有字段
  record_ip_log?: boolean  // 新增：管理员编辑时传给后端
  // ...
}
```

**② lib/user-form.ts**

```typescript
// schema
export const userFormSchema = z.object({
  // ... 现有字段
  record_ip_log: z.boolean().optional(),
})

// defaults
export const USER_FORM_DEFAULT_VALUES: UserFormValues = {
  // ... 现有字段
  record_ip_log: false,  // 编辑时会从 user.setting 读取覆盖
}

// 读取：解析 user.setting JSON
export function transformUserToFormDefaults(user: User): UserFormValues {
  let recordIpLog = false
  if (user.setting) {
    try {
      const setting = JSON.parse(user.setting)
      recordIpLog = setting.record_ip_log ?? false
    } catch (e) {
      // JSON 解析失败，保持 false
    }
  }
  
  return {
    // ... 现有字段
    record_ip_log: recordIpLog,
  }
}

// 提交：仅编辑模式传给后端
export function transformFormDataToPayload(
  data: UserFormValues,
  userId?: number,
  catalog?: PermissionCatalog
): UserFormData & { id?: number } {
  const payload: UserFormData & { id?: number } = {
    // ... 现有字段
  }
  
  if (userId !== undefined) {  // 仅编辑时传
    payload.record_ip_log = data.record_ip_log
  }
  
  return payload
}
```

**③ users-mutate-drawer.tsx**

在 "Group & Quota Settings" section（仅编辑模式 `isUpdate` 为 true 时显示）中添加：

```tsx
{isUpdate && (
  <SideDrawerSection>
    <h3 className='text-sm font-medium'>{t('Group & Quota')}</h3>
    
    {/* 现有 group / quota / remark 字段 */}
    
    {/* 新增：记录日志IP开关 */}
    <FormField
      control={form.control}
      name='record_ip_log'
      render={({ field }) => (
        <FormItem className='flex items-start gap-3'>
          <FormControl>
            <Checkbox
              checked={field.value}
              onCheckedChange={field.onChange}
            />
          </FormControl>
          <div className='space-y-1'>
            <FormLabel>{t('Record Request and Error Log IP')}</FormLabel>
            <FormDescription>
              {t('When enabled, the user\'s IP will be recorded in request and error logs')}
            </FormDescription>
          </div>
        </FormItem>
      )}
    />
  </SideDrawerSection>
)}
```

**④ i18n**

`web/default/src/i18n/locales/zh.json`:
```json
{
  "Record Request and Error Log IP": "记录请求与错误日志IP",
  "When enabled, the user's IP will be recorded in request and error logs": "开启后，该用户的请求和错误日志将记录IP地址"
}
```

`web/default/src/i18n/locales/en.json`:
```json
{
  "Record Request and Error Log IP": "Record Request and Error Log IP",
  "When enabled, the user's IP will be recorded in request and error logs": "When enabled, the user's IP will be recorded in request and error logs"
}
```

#### 3.2 classic 主题

**改动文件**:
1. `components/table/users/modals/EditUserModal.jsx` - 表单逻辑
2. `i18n/locales/{zh,en}.json` - 翻译

**① EditUserModal.jsx**

```jsx
// getInitValues 添加默认值
const getInitValues = () => ({
  // ... 现有字段
  record_ip_log: false,
})

// loadUser 解析 setting
const loadUser = async () => {
  const url = userId ? `/api/user/${userId}` : `/api/user/self`;
  const res = await API.get(url);
  if (res.success && res.data) {
    let recordIpLog = false;
    if (res.data.setting) {
      try {
        const setting = JSON.parse(res.data.setting);
        recordIpLog = setting.record_ip_log ?? false;
      } catch (e) {
        // JSON 解析失败，保持 false
      }
    }
    const data = { ...res.data, record_ip_log: recordIpLog };
    setInputs({ ...getInitValues(), ...data });
  }
  // ...
}

// 表单中添加（放在 remark 后面）
<Form.Switch
  field='record_ip_log'
  label={t('recordIpLog')}
  extraText={t('recordIpLogHint')}
/>

// submit 时 record_ip_log 自动包含在 payload 里，无需特殊处理
```

**② i18n**

`web/classic/src/i18n/locales/zh.json`:
```json
{
  "recordIpLog": "记录请求与错误日志IP",
  "recordIpLogHint": "开启后，该用户的请求和错误日志将记录IP地址"
}
```

`web/classic/src/i18n/locales/en.json`:
```json
{
  "recordIpLog": "Record Request and Error Log IP",
  "recordIpLogHint": "When enabled, the user's IP will be recorded in request and error logs"
}
```

### 4. 数据库兼容性

**无需迁移脚本**

- `User.Setting` 列本来就是 `TEXT` 类型，存储 JSON 字符串
- 存量用户 `Setting` 为空串或不含 `record_ip_log` key → `GetSetting()` 反序列化时读零值 `false`，行为不变（不记录IP）
- 新用户创建时写入 `{"record_ip_log":true}`，为新增 JSON key，不破坏现有结构
- 管理员编辑采用 read-modify-write，保留现有所有字段

**跨数据库验证点**（SQLite / MySQL / PostgreSQL）:
1. 存量用户（`Setting` 为 `""` 或 `null`）读 `GetUserSetting` → `RecordIpLog` 为 `false`
2. 新建用户 → `Setting` 列存 `{"record_ip_log":true}`，读出 `true`
3. 管理员编辑关闭开关 → `Setting` 存 `{"record_ip_log":false, ...其他字段}`
4. 日志写入按预期记录或不记录 IP

### 5. 功能验证清单

**后端验证**:
- [ ] 新建用户 → 检查 DB `users.setting` 列含 `"record_ip_log":true`
- [ ] 新建用户请求时日志有 IP；关闭开关后请求，日志 IP 为空
- [ ] 管理员编辑存量用户（Setting 原为空）→ 打开开关 → Setting 变为 `{"record_ip_log":true}`
- [ ] 管理员编辑已有 webhook 设置的用户 → 只改 IP 开关 → webhook_url/bark_url 等保留不被清空
- [ ] 用户在个人设置页关闭开关 → 管理员编辑页读到的值同步为关
- [ ] 三个数据库（SQLite / MySQL / PostgreSQL）分别验证

**前端验证 - default**:
- [ ] 编辑用户抽屉 "Group & Quota" section 显示 "Record Request and Error Log IP" Checkbox
- [ ] 开关初始状态 = 后端返回 `user.setting` 里的 `record_ip_log`
- [ ] 勾选/取消后保存 → 提交 payload 包含 `record_ip_log: true/false`
- [ ] 新建用户抽屉不显示该开关（新建不需传，后端默认 true）

**前端验证 - classic**:
- [ ] EditUserModal 显示 Switch，label "记录请求与错误日志IP"
- [ ] 读取/保存逻辑同 default

### 6. 回滚预案

**风险评估**: 低。仅涉及一个已有字段的写入路径 + 前端表单，不动表结构、不动日志读取逻辑。

**回滚步骤**:
1. **前端**: 回滚 commit，移除表单字段 + transform 逻辑
2. **后端**: 
   - 回滚 `CreateUser` 的 `SetSetting` 调用
   - 回滚 `UpdateUser` 的 read-modify-write 逻辑
   - （可选）`dto.UserSetting.RecordIpLog` 加回 `omitempty`
3. **数据**: 已写入的 `{"record_ip_log":true}` 留在 DB 不影响（读出来就是 true/false，功能回滚后不再写新值）

## 实施路径

**改动范围**:
- 后端 2 文件（`dto/user_settings.go` 去 omitempty、`controller/user.go` 两处改）
- 前端 default 5 文件（types / lib / drawer / i18n(zh/en)）
- 前端 classic 3 文件（modal / i18n(zh/en)）

**推荐方式**: 轻量级快速实施（EnterPlanMode + quickplan）
- 需求明确，目标清晰（一句话：管理员编辑时能改 RecordIpLog + 新建默认 true）
- 文件范围小（< 10 个文件）
- 无新依赖、无公共 API 变更、无跨模块流程依赖
- read-modify-write 模式是已有的安全实践，无架构决策

## 附录：相关代码位置

**后端**:
- `dto/user_settings.go:15` - `RecordIpLog` 字段定义
- `controller/user.go:914` - `CreateUser` 函数
- `controller/user.go:629` - `UpdateUser` 函数
- `controller/user.go:1286-1400` - `UpdateUserSetting` 函数（用户自己改的路径）
- `model/log.go:288-332` - `RecordErrorLog` 读取开关
- `model/log.go:349-379` - `RecordConsumeLog` 读取开关
- `model/user.go:84-102` - `GetSetting` / `SetSetting` / `UpdateUserSetting`

**前端 default**:
- `features/users/types.ts:35-66` - User schema
- `features/users/types.ts:106-115` - UserFormData
- `features/users/lib/user-form.ts` - schema / defaults / transform
- `features/users/components/users-mutate-drawer.tsx` - 编辑抽屉
- `features/users/api.ts:76-79` - getUser API

**前端 classic**:
- `components/table/users/modals/EditUserModal.jsx` - 编辑弹窗
