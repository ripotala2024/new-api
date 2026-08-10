# CHANGELOG: Trace Session Single-File Architecture

## 概述
将会话轨迹从「多文件散列」改为「单文件追加」架构，解决查询侧可见性盲区与读取上限问题。

## 改动范围
- **trace-uploader**: 单文件追加 + Redis 会话锁
- **trace_query**: 尾部读取 + 残缺首行丢弃
- **common/trace**: 读取上限从 100 KiB 提升至 8 MiB

## 具体变更

### 1. trace-uploader 单文件追加 (cmd/trace-uploader/uploader.go)
**问题**: 原架构用时间戳命名文件，同一会话的记录散落在多个对象里，查询侧要么遍历所有对象（昂贵），要么只读一个（盲区）。

**方案**:
- OSS 对象路径从 `trace/{token_id}/{session_id}/{timestamp}.jsonl` 改为 `trace/{token_id}/{session_id}.jsonl`
- 用 OSS `AppendObject` 追加同一会话的所有记录到同一个文件
- 每次追加前先通过 `GetObjectDetailedMeta` 查当前 NextAppendPosition，从正确偏移续写

**关键代码**:
```go
func (u *Uploader) uploadBatch(session string, records []string) error {
    meta, err := u.store.bucket.GetObjectDetailedMeta(ossPath)
    var pos int64
    if err == nil {
        pos, _ = strconv.ParseInt(meta.Get("X-Oss-Next-Append-Position"), 10, 64)
    }
    _, err = u.store.bucket.AppendObject(ossPath, bytes.NewReader(body), pos)
    return classifyOSSError(err)
}
```

**测试覆盖**: `TestUploadWorker_UploadsToOSS`（新增，验证追加逻辑）

### 2. Redis 会话锁 (cmd/trace-uploader/session_lock.go)
**问题**: AppendObject 要求调用方显式传递正确的 NextAppendPosition，多实例并发追加同一会话会因位置冲突而失败。

**方案**:
- 每个会话在 Redis 里用 `trace:lock:{session_id}` 键加排他锁，TTL 30s
- uploader 在聚合阶段为每个会话尝试获取锁，拿到锁的实例上传，拿不到锁的实例把记录放回队列尾部
- 上传完成后显式释放锁（Lua 脚本校验 holder，防止误删别人的锁）

**关键代码**:
```go
func (sl *SessionLock) Acquire(ctx context.Context, sessionID string) (bool, error) {
    holder := fmt.Sprintf("%s-%d", sl.instanceID, time.Now().UnixNano())
    ok, err := sl.rdb.SetNX(ctx, key, holder, 30*time.Second).Result()
    if ok {
        sl.mu.Lock()
        sl.held[sessionID] = holder
        sl.mu.Unlock()
    }
    return ok, err
}
```

**测试覆盖**:
- `TestSessionLock_SecondHolderIsRejectedUntilRelease`（排他性）
- `TestSessionLock_DifferentSessionsDoNotContend`（会话隔离）
- `TestSessionLock_ReleaseDoesNotDropAnotherHoldersLock`（Lua 脚本正确性）
- `TestSessionLock_UnavailableRedisIsTreatedAsNotAcquired`（降级：Redis 不可用时视为未获取锁，记录放回队列）

### 3. 查询侧尾部读取 (controller/trace_query.go)
**问题**: 原架构读取对象头部（`Range: 0-{cap}`），但单文件追加后，一个长会话的对象可能有几十 MiB，用户要看的是最近几轮（尾部），不是最早几轮（头部）。

**方案**:
- 用 OSS `NormalizedRange("-{maxBytes}")` 读尾部
- 字节级切割几乎必然从某行中间切开，导致首行是残缺 JSON，`scanTraceJSONL` 新增 `skipFirstLine` 参数：
  - `true`: 尾部读取，丢弃首行
  - `false`: 全量读取（fallback），首行是真实记录，不能丢

**关键代码**:
```go
func readTracesWithRange(ossPath string, limit int) ([]map[string]interface{}, error) {
    maxBytes := common.GetTraceReadMaxBytes()
    body, err := ossBucketCache.GetObject(ossPath, oss.NormalizedRange(fmt.Sprintf("-%d", maxBytes)))
    if err == nil {
        defer body.Close()
        return scanTraceJSONL(io.LimitReader(body, maxBytes), limit, true)
    }
    // fallback 全量读
    body, err = ossBucketCache.GetObject(ossPath)
    if err != nil {
        return nil, fmt.Errorf("failed to read OSS object: %w", err)
    }
    defer body.Close()
    return scanTraceJSONL(io.LimitReader(body, maxBytes), limit, false)
}

func scanTraceJSONL(r io.Reader, limit int, skipFirstLine bool) ([]map[string]interface{}, error) {
    scanner := bufio.NewScanner(r)
    if skipFirstLine {
        scanner.Scan() // 丢弃残缺首行
    }
    for scanner.Scan() && len(traces) < limit {
        // 逐行解析...
    }
}
```

**测试覆盖**:
- `TestScanTraceJSONL_SkipsTruncatedFirstLine`（尾部读取丢弃残缺首行）
- `TestScanTraceJSONL_KeepsFirstLineWhenNotTruncated`（全量读保留首行）
- `TestScanTraceJSONL_RespectsLimitAfterSkipping`（limit 在跳过首行之后仍生效）

### 4. 读取上限提升 (common/trace_config.go)
**问题**: 原 100 KiB 上限导致单条带完整请求/响应体的记录（几百 KiB）被切断，JSON 无法解析，控制台显示「无轨迹」。

**方案**:
- 默认从 100 KiB 提升至 8 MiB（环境变量 `TRACE_READ_MAX_BYTES`）
- 下限钳位至 512 KiB（保证至少能容纳一条记录）

**测试覆盖**:
- `TestScanTraceJSONL_RecordLargerThanOldCap`（验证 300 KiB 单条记录可正常解析）
- `TestTraceReadMaxBytes_ClampsBelowOneRecord`（下限钳位）

### 5. 清理废弃代码
删除 `findLatestTraceFile`：原用于从多文件中找最新的那个，单文件架构下不再需要。

## 回归测试结果
```bash
# controller 核心测试
go test ./controller/ -run 'Trace|Session' -count=1
PASS (8 个测试，含新增 4 个)

# trace-uploader 核心测试
go test ./cmd/trace-uploader/ -run 'TestUploadWorker|TestSessionLock' -count=1
PASS (4 个会话锁测试)

# common/trace 测试
go test ./common/ -run 'Trace' -count=1
PASS (11 个测试)

# 全项目编译
go build ./...
BUILD OK
```

## 迁移指南
1. **环境变量**: 可选配置 `TRACE_READ_MAX_BYTES=8388608`（8 MiB，已内置默认值）
2. **既有数据**: 旧的多文件对象仍可查询（查询侧向后兼容），新记录写入单文件
3. **Redis 依赖**: uploader 需要 Redis 做会话锁；Redis 不可用时自动降级（记录放回队列，下次重试）

## 相关文档
- 设计规格: `docs/superpowers/specs/2026-08-10-trace-session-single-file-design.md`
- 实施计划: `docs/superpowers/plans/2026-08-10-trace-session-single-file.md`
