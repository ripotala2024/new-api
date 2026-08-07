# Quickplan: token-portal 查询 60s 进程内缓存

## 做什么

对 `/api/overview`、`/api/logs` 成功 JSON 做进程内 TTL=60s 缓存，少打主站。不引入 Redis。

## 改了哪些文件

- `token-portal/internal/feature/viewer/cache.go` — responseCache + key
- `token-portal/internal/feature/viewer/cache_test.go`
- `token-portal/internal/feature/viewer/viewer.go` — Viewer 持有 cache
- `token-portal/internal/feature/viewer/api.go` — HIT/MISS 接入
- `token-portal/internal/feature/viewer/viewer_test.go` — 假上游计数断言
- `token-portal/CLAUDE.md` — 无状态铁律补充进程内短 TTL

## 验证

```bash
cd token-portal && go test ./... && go vet ./...
```

## 跟进修复

快捷 TAB 的 `endSec=now.unix()` 导致 key 每秒变 → 缓存失效。  
key 内 start/end 改为 60s 时间桶（`cacheTimeBucket`），查询上游仍用精确时间。

设计：`docs/superpowers/specs/2026-08-07-token-portal-query-cache-design.md`
