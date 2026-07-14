# 关联系统站点初始种子 — 快速实施计划

设计文档：`docs/superpowers/specs/2026-07-14-linked-sites-seed-config-design.md`

## 做什么

ops-site 关联系统（ds_linked_sites）整表为空时，启动自动灌入 10 个固定站点。内嵌 YAML + env `OPS_LINKED_SEED` 外部可覆盖。

## 改哪些文件

1. **新增** `ops-site/internal/feature/datasource/linked_seed.yaml`
   - 10 条 sites（见设计 §4），字段 name/url/region/sort，icon 留空。

2. **新增** `ops-site/internal/feature/datasource/seed_linked.go`
   - `//go:embed linked_seed.yaml var linkedSeedYAML []byte`
   - `linkedSeedFile` 结构体（goccy/go-yaml tag）。
   - `func SeedLinked(dst *datasourcestore.Store, logger *slog.Logger)`：
     - `ListLinked()` 非空 → return；
     - 载入 YAML（env OPS_LINKED_SEED 优先，读失败 warn 回退内嵌）；
     - `yaml.Unmarshal` 失败 → error return；
     - `dst.WithTx` 内逐条 `CreateLinkedTx`，region 走 `normalizeRegion`（非法 warn 但写入），icon 缺省空串；
     - 成功 info `linked seed done, count=N`。

3. **改** `ops-site/cmd/ops-site/serve.go`
   - 现有 `datasource.Migrate(...)` 调用后加：`datasource.SeedLinked(ds, slog.Default())`。

4. **新增** `ops-site/internal/feature/datasource/seed_linked_test.go`
   - 5 个 testify 用例（见设计 §7）。

## 验证方式

- `cd ops-site && go build ./...`
- `go test ./internal/feature/datasource/...`（含新 seed 测试全绿）
- 完成前调 superpowers-verification-before-completion。

## 已核实

- `WithTx(func(tx *sql.Tx) error) error`、`CreateLinkedTx(tx, site)` 存在。
- `goccy/go-yaml` 已在依赖。
- `normalizeRegion` 在同包 linked_handler.go。
- serve.go 已 import datasource 包。
- 无 schema 变更、不改前端、不碰凭证加密。
