# 管理员设置用户日志IP记录开关 - 快速实施计划

**设计文档**: `docs/superpowers/specs/2026-07-04-admin-user-record-ip-log-design.md`  
**任务**: 管理员编辑用户时能改 RecordIpLog + 新建用户默认 true

## 改什么

**后端（2 文件）**:
1. `dto/user_settings.go:15` - 去掉 `RecordIpLog` 的 `omitempty`
2. `controller/user.go` - `CreateUser` 写 `SetSetting({RecordIpLog: true})`、`UpdateUser` 加 read-modify-write

**前端 default（5 文件）**:
3. `features/users/types.ts` - userSchema 加 `setting`、UserFormData 加 `record_ip_log`
4. `features/users/lib/user-form.ts` - schema/defaults/transform
5. `features/users/components/users-mutate-drawer.tsx` - isUpdate 时加 Checkbox
6. `i18n/locales/zh.json` + `en.json` - 翻译

**前端 classic（3 文件）**:
7. `components/table/users/modals/EditUserModal.jsx` - getInitValues/loadUser/表单/submit
8. `i18n/locales/zh.json` + `en.json` - 翻译

## 验证

- 后端 `go build ./...` 通过
- default `cd web/default && bun run build` 通过
- classic `cd web/classic && npm run build` 通过
- read-modify-write 不误伤 webhook/bark（代码审查）
