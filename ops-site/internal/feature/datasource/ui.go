package datasource

import "embed"

// uiFS 内嵌数据源设置 UI：壳页(index.html) + 三 Tab 子页(operate/upstream/linked.html)
// + 关联系统 iframe 承载页(view.html)。见 feature.go 的 serveUI/servePage。
//
//go:embed ui/*
var uiFS embed.FS
