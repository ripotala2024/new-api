package benchmark

import "embed"

// assetsFS 内嵌 benchmark 运行所需的静态资源（题库 yaml / 语料 / 默认 models 配置）。
// 原单体 benchmark 从外部目录读这些文件；ops-site 是单二进制，全部 embed 进来。
//
//go:embed assets/config.yaml assets/prompts/*.yaml assets/corpus/chunks.txt
var assetsFS embed.FS
