package benchmark

import "github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"

// NS 是 benchmark 本地 SQLite 命名空间（data/benchmark.db）。
// NS != Feature.ID() 时仍相等于 "benchmark"，但仍在 serve.go 显式登记。
const NS = "benchmark"

// Migrations 返回 benchmark 两表 DDL（移植自原 benchmark store schema）。
// 直接复用 store.SchemaStatements，避免 DDL 双份漂移；表名已加 bench_ 前缀，
// PRAGMA 由 localstore 统一管理。
func Migrations() []string {
	return store.SchemaStatements
}
