package userbalance

import "embed"

//go:embed ui/index.html
var indexHTML []byte

// uiFS 内嵌功能页静态资源（app.js）。页面 JS 单独成文件，避免 index.html 过长。
//
//go:embed ui/*
var uiFS embed.FS
