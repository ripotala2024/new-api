# Panel 菜单调整设计

日期: 2026-03-29

## 背景

Panel（`panel/`）是独立的管理面板应用，使用 React + Semi Design + Gin。当前菜单和标题需要调整以更好地反映功能。

## 改动清单

### 1. HTML 标题修正

- 文件: `panel/web/index.html`
- 改动: `<title>web</title>` → `<title>New API 管理面板</title>`

### 2. 日志菜单改名

- 文件: `panel/web/src/App.tsx`
- 改动: Nav item `text: '日志'` → `text: '查看日志'`

### 3. 去除配置菜单

- 文件: `panel/web/src/App.tsx`
- 改动: 删除 `{ itemKey: '/config', text: '配置', icon: <IconSetting /> }` 菜单项
- 删除 `<Route path="/config" element={<Config />} />` 路由
- 删除 `Config` 的 import
- 不删除 `Config.tsx` 页面文件，后端 `/api/config` 接口保留

### 4. 总览菜单改名

- 文件: `panel/web/src/App.tsx`
- 改动: Nav item `text: '总览'` → `text: '面板总览'`

### 5. 基础设施页添加 Kuboard 跳转按钮

#### 5a. 后端

- 文件: `panel/internal/handler/config.go`
- 改动: `GetConfig` 返回值增加 `kuboard_url` 字段，从环境变量 `KUBOARD_URL` 读取
- 环境变量为空时返回空字符串

#### 5b. 前端

- 文件: `panel/web/src/pages/Infra.tsx`
- 改动: 页面顶部（标题旁）添加 "打开 Kuboard" 按钮
- 使用 Semi Design `Button` 组件
- mount 时调用 `/api/config` 获取 `kuboard_url`
- 点击按钮 `window.open(kuboardUrl, '_blank')` 新标签页打开
- `kuboard_url` 为空时不显示按钮

## 不做的事

- 不删除 `Config.tsx` 文件
- 不修改后端路由
- 不改动其他菜单项
