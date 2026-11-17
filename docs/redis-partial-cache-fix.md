# 用户、部门、令牌残缺缓存修复

日期：2026-11-17

## 本次改动

- `common/redis.go`：将 `RedisHIncrBy`、`RedisHSetField` 改为 Lua 原子操作。在同一次操作中检查缓存仍有正的剩余有效期，再更新指定字段；不存在或已经失效的 Key 不写入。更新不重置 TTL，因此不会重建残缺 Hash，也不会人为延长有效期。延续原有行为：没有设置有效期的 Key 不进行单字段更新。
- `common/redis.go`：`RedisHGetObj` 在解码前校验 `RedisHSetObj` 会序列化的全部字段，缺失字段即返回缓存读取失败。用户、部门、Token 已有的回源路径会读取数据库并重新填充完整缓存，旧版本留下的残缺缓存无需等 TTL 到期。显式的 `0`、`false`、空字符串均作为合法字段值处理，不与字段缺失混淆。
- `model/token_dept_cache.go`：部门额度增量字段从 `used_quota` 改为实际序列化、读取的 `UsedQuota`，避免额度增量写入无人读取的另一个字段。

本次修复共用缓存底层，覆盖 `user:<uid>`、`token_dept:<dept_id>` 和 `token:<HMAC>` 三类对象，不改变正常禁用、令牌过期或真实额度不足的判断。

## 验证

通过的包级测试：

```powershell
go test ./common ./model ./middleware -count=1
```

新增回归测试覆盖：

1. 缓存在单字段更新前被删除或过期，增减和设置操作都不会重建它。
2. 不足一秒的 TTL 下仍可更新已有缓存，且不延长有效期。
3. 缺少字段的缓存被拒绝，完整缓存中的零余额、禁用状态、false、空指针字段仍正确解析。
4. 用户、Token、部门的旧残缺缓存均回源数据库；数据库确实禁用时，不会被恢复为启用。
5. 部门额度增量更新后，读取到正确的 `UsedQuota`。

编译修复版 Linux 网关，在临时 Docker 网关、独立 PostgreSQL 测试库和真实 Redis 中完成 HTTP 验证：

| 对象 | 单字段更新遇到缓存失效 | 注入旧残缺缓存后正常对象的请求 | 数据库真实禁用对象的请求 |
| --- | --- | --- | --- |
| 用户 | 不创建缓存 | 200 | 403 |
| Token | 不创建缓存 | 200 | 401 |
| 部门 | 不创建缓存 | 200 | 403 |

报告：`.cache/auth-cache-repro/20261117172750/test-output.txt`。

上述 Docker 实验脚本和 `.cache` 报告属于本地排查材料，不包含在本次修复提交中；提交内的 `common/redis_hash_cache_test.go` 和 `model/auth_cache_integrity_test.go` 可直接按上面的命令运行。

`service` 全量测试中有两个既有失败：`TestObserveChannelAffinityUsageCacheByRelayFormat_MixedMode`、`TestObserveChannelAffinityUsageCacheByRelayFormat_UnsupportedModeKeepsEmpty`。使用 Go overlay 将本次两个业务源码文件替换回 HEAD 后，对照运行仍是同样两个失败；不是本次改动引入。对照报告位于 `.cache/auth-cache-fix/baseline/`。

## 范围与运行状态

本次处理的是“失效后被单字段更新重建成残缺 Hash”及“读取旧残缺 Hash 时误判状态”。**完整缓存余额快照与异步扣款增量交错，造成重复扣减，是另一类问题，本次未修复，相关原有复现实验仍能触发。**

仅修改源码并编译、验证了独立临时测试实例。未替换 3001 正在运行的可执行文件，未部署线上；临时测试数据库和容器已清理。
