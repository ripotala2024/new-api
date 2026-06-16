package benchmark

import "embed"

// assetsFS 内嵌 benchmark 运行所需的静态资源（题库 yaml / 语料 / 默认 models 配置）。
// 原单体 benchmark 从外部目录读这些文件；ops-site 是单二进制，全部 embed 进来。
//
//go:embed assets/config.yaml assets/prompts/*.yaml assets/corpus/chunks.txt
var assetsFS embed.FS

// uiFS 内嵌功能页前端（index.html + console.css + console.js）。
//
//go:embed ui/*
var uiFS embed.FS

// indexHTML 是功能页首页 HTML（静态注入 BENCH_PREFIX，资源路径已带 /f/benchmark/ 前缀）。
//
//go:embed ui/index.html
var indexHTML []byte
