package benchmark

import "github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/store"

// NS 是 benchmark 本地 SQLite 命名空间（data/benchmark.db）。
// NS != Feature.ID() 时仍相等于 "benchmark"，但仍在 serve.go 显式登记。
const NS = "benchmark"

// Migrations 返回 benchmark 两表 DDL（移植自原 benchmark store schema）。
// 直接复用 store.SchemaStatements，避免 DDL 双份漂移；表名已加 bench_ 前缀，
// PRAGMA 由 localstore 统一管理。
func Migrations() []string {
	return append(append([]string(nil), store.SchemaStatements...),
		`CREATE TABLE IF NOT EXISTS bench_config (
			id INTEGER PRIMARY KEY CHECK(id=1),
			config_json TEXT NOT NULL
		)`,
		// 历史 run 快照曾使用 json.Marshal(cfg)，其中包含明文 APIKey。
		// 只修复已知旧格式；新快照由 json:"-" 从序列化源头排除。
		`UPDATE bench_runs SET config_json=json_set(config_json,'$.Models',
			json((SELECT json_group_array(json_remove(value,'$.APIKey'))
				FROM json_each(bench_runs.config_json,'$.Models'))))
			WHERE json_valid(config_json) AND json_type(config_json,'$.Models')='array'
			AND EXISTS(SELECT 1 FROM json_each(bench_runs.config_json,'$.Models')
				WHERE json_type(value,'$.APIKey') IS NOT NULL)`,
	)
}
