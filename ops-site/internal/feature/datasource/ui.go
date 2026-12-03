package datasource

import "embed"

// uiFS 内嵌仍保留的关联系统/运维系统 iframe 容器页（view.html / ops-view.html）与代登录页（login.html）。
// 数据源设置主/子页已迁移至 React SPA（web/src/features/datasource/）。
//
//go:embed ui/*
var uiFS embed.FS
