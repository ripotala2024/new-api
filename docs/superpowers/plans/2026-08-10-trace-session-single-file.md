# 会话轨迹单文件落盘 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 一个会话的全部轨迹记录追加进同一个 OSS 对象 `traces/{token_id}/session_{session_id}.jsonl`，消除现在同一会话散落成多个分片文件的问题。

**Architecture:** `cmd/trace-uploader` 的 `Upload` 由 `PutObject` 改为 `AppendObject`，追加位置每次从 OSS 现取（HEAD 拿 Content-Length），多实例并发写入用 Redis 锁串行化。为可测性抽出两个窄接口作为 seam：对象存储与会话锁。查询侧 `controller/trace_query.go` 因单文件可能超过读取上限，改为读文件尾部。

**Tech Stack:** Go 1.22、`github.com/aliyun/aliyun-oss-go-sdk v3.0.2+incompatible`、`github.com/go-redis/redis/v8`、`github.com/alicebob/miniredis/v2 v2.31.0`（测试）、`github.com/stretchr/testify`

**Spec:** `docs/superpowers/specs/2026-08-10-trace-session-single-file-design.md`

## Global Constraints

- 所有 JSON marshal/unmarshal 必须走 `common/json.go` 的包装函数（`common.Marshal` / `common.Unmarshal` / `common.UnmarshalJsonStr` / `common.DecodeJson`）。不得直接调用 `encoding/json` 的序列化函数；`json.RawMessage` 等类型引用允许。
- 新增或大幅重写的 Go 测试必须用 `github.com/stretchr/testify/require` 做 setup 与致命断言，`github.com/stretchr/testify/assert` 做非致命值检查。
- 不得修改或删除 `new-api`、`QuantumNous` 相关的任何标识、版权、模块路径。
- 本次改动**不得触碰** relay 请求路径。禁止修改 `middleware/trace_interceptor.go`、`common/trace_writer.go`、`router/relay-router.go`。spec 附录记录的 P1/P2/P3 三项主链路隐患不在本次范围。
- 单个函数 ≤ 50 行，单文件 ≤ 500 行，嵌套 ≤ 3 层。
- JSONL 每行内容保持现状：`token_id` / `session_id` / `timestamp` / `instance_id` / `status` 全部保留，不做键级裁剪。
- `at-least-once` 语义不得退化：记录只有在确认上传成功后才能从 processing list ack。

## File Structure

**新建：**

| 文件 | 职责 |
| --- | --- |
| `cmd/trace-uploader/object_store.go` | `traceObjectStore` 接口（追加、取长度）与其 OSS 实现。这是替换存储后端的 seam。 |
| `cmd/trace-uploader/session_lock.go` | `sessionLocker` 接口与 Redis 实现。这是替换互斥机制的 seam。 |
| `cmd/trace-uploader/object_store_test.go` | 对象存储的 fake 实现（供 uploader 测试复用）与 OSS 错误分类的单元测试。 |
| `cmd/trace-uploader/session_lock_test.go` | 用 miniredis 验证锁的获取、互斥、按 value 释放。 |

**修改：**

| 文件 | 改动 |
| --- | --- |
| `cmd/trace-uploader/uploader.go` | key 格式改单文件；`PutObject` → 追加；删 `uploadSeq`；接入锁与 position 重取。 |
| `cmd/trace-uploader/uploader_test.go` | 旧测试断言的是「同会话多次上传路径必须不同」，与新目标语义相反，需改写。 |
| `cmd/trace-uploader/main.go` | `NewUploader` 签名变化，接线注入 store 与 locker。 |
| `controller/trace_query.go` | `readTracesWithRange` 改尾部读取；`scanTraceJSONL` 支持丢弃被切断的首行；删除死代码 `findLatestTraceFile`。 |
| `controller/trace_query_test.go` | 新增尾部读取与首行丢弃的用例。 |

**深度说明：** `traceObjectStore` 只暴露两个方法（`Append`、`Size`），却把 OSS 的 HTTP header 解析、404/409/不可追加三类错误的分类全部吃进去；调用方只需处理 `errObjectAbsent` 与 `errPositionMismatch` 两个语义错误。删掉它把逻辑内联回 `Upload`，`Upload` 会同时承担错误分类与重试编排两件事，复杂度是被集中而非搬家，故保留。

## Task 1: 对象存储 seam

把 OSS 的追加与长度查询收进一个窄接口，并把 HTTP 错误翻译成两个语义错误。后续任务的重试编排依赖这两个错误。

**Files:**
- Create: `cmd/trace-uploader/object_store.go`
- Test: `cmd/trace-uploader/object_store_test.go`

**Interfaces:**
- Consumes: 无（本任务是起点）
- Produces:
  - `type traceObjectStore interface { Size(key string) (int64, error); Append(key string, data []byte, position int64) (int64, error) }`
  - `var errObjectAbsent = errors.New("trace object does not exist")` — `Size` 在对象不存在时返回它，调用方据此用 position 0
  - `var errPositionMismatch = errors.New("append position mismatch")` — `Append` 在 OSS 返回 409 `PositionNotEqualToLength` 时返回它，调用方据此重取 position
  - `func newOSSObjectStore(bucket *oss.Bucket) *ossObjectStore`
  - `func classifyOSSError(err error) error` — 把 `oss.ServiceError` 翻译成上述语义错误，其他错误原样返回

- [ ] **Step 1: 写失败测试 — 错误分类**

Create `cmd/trace-uploader/object_store_test.go`:

```go
package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/stretchr/testify/assert"
)

func TestClassifyOSSError(t *testing.T) {
	tests := []struct {
		name string
		in   error
		want error
	}{
		{
			name: "404 NoSuchKey 表示对象尚未创建",
			in:   oss.ServiceError{Code: "NoSuchKey", StatusCode: 404},
			want: errObjectAbsent,
		},
		{
			name: "409 PositionNotEqualToLength 表示追加位置过期",
			in:   oss.ServiceError{Code: "PositionNotEqualToLength", StatusCode: 409},
			want: errPositionMismatch,
		},
		{
			name: "nil 原样返回",
			in:   nil,
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyOSSError(tc.in)
			if tc.want == nil {
				assert.NoError(t, got)
				return
			}
			assert.ErrorIs(t, got, tc.want)
		})
	}
}

func TestClassifyOSSError_UnrelatedErrorPassesThrough(t *testing.T) {
	original := fmt.Errorf("network unreachable")
	got := classifyOSSError(original)

	assert.ErrorIs(t, got, original)
	assert.False(t, errors.Is(got, errObjectAbsent))
	assert.False(t, errors.Is(got, errPositionMismatch))
}
```

- [ ] **Step 2: 运行测试，确认失败**

Run: `go test ./cmd/trace-uploader/ -run TestClassifyOSSError -v`
Expected: 编译失败，`undefined: classifyOSSError`、`undefined: errObjectAbsent`、`undefined: errPositionMismatch`

- [ ] **Step 3: 实现 object_store.go**

Create `cmd/trace-uploader/object_store.go`:

```go
package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

// errObjectAbsent 表示对象尚未创建，调用方应从位置 0 开始追加。
var errObjectAbsent = errors.New("trace object does not exist")

// errPositionMismatch 表示本地持有的追加位置已过期（其他写者抢先追加）。
// 调用方应重新查询长度后重试，不应放弃本批记录。
var errPositionMismatch = errors.New("append position mismatch")

// traceObjectStore 抽象「按位置追加」的对象存储。
// 只暴露两个方法：调用方无需了解 OSS 的 header 语义与错误码。
type traceObjectStore interface {
	// Size 返回对象当前字节数，即下一次追加的位置。
	// 对象不存在时返回 errObjectAbsent。
	Size(key string) (int64, error)
	// Append 在 position 处追加 data，返回下一次可用的追加位置。
	// position 与对象实际长度不符时返回 errPositionMismatch。
	Append(key string, data []byte, position int64) (int64, error)
}

type ossObjectStore struct {
	bucket *oss.Bucket
}

func newOSSObjectStore(bucket *oss.Bucket) *ossObjectStore {
	return &ossObjectStore{bucket: bucket}
}

func (s *ossObjectStore) Size(key string) (int64, error) {
	header, err := s.bucket.GetObjectDetailedMeta(key)
	if err != nil {
		return 0, classifyOSSError(err)
	}
	raw := header.Get(http.CanonicalHeaderKey("Content-Length"))
	if raw == "" {
		return 0, nil
	}
	size, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unparseable Content-Length %q: %w", raw, err)
	}
	return size, nil
}

func (s *ossObjectStore) Append(key string, data []byte, position int64) (int64, error) {
	next, err := s.bucket.AppendObject(key, bytes.NewReader(data), position)
	if err != nil {
		return 0, classifyOSSError(err)
	}
	return next, nil
}

// classifyOSSError 把 OSS 的 HTTP 错误翻译成调用方需要区分的两种语义。
// 其余错误原样透传，保留原始信息供日志排查。
func classifyOSSError(err error) error {
	if err == nil {
		return nil
	}
	var svcErr oss.ServiceError
	if errors.As(err, &svcErr) {
		switch {
		case svcErr.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: %s", errObjectAbsent, svcErr.Code)
		case svcErr.Code == "PositionNotEqualToLength":
			return fmt.Errorf("%w: %s", errPositionMismatch, svcErr.Message)
		}
	}
	return err
}
```

- [ ] **Step 4: 运行测试，确认通过**

Run: `go test ./cmd/trace-uploader/ -run TestClassifyOSSError -v`
Expected: PASS（4 个子测试 + 1 个透传测试）

若 `errors.As(err, &svcErr)` 不匹配，改用 `oss.ServiceError` 的指针形式 `var svcErr *oss.ServiceError` 再试一次——SDK 在不同调用路径上返回值型与指针型两种，两种都要能识别。若两种都需要，写成先试值型再试指针型。

- [ ] **Step 5: 追加 fake 实现（供 Task 3 复用）**

Append to `cmd/trace-uploader/object_store_test.go`:

```go
// fakeObjectStore 在内存中模拟按位置追加的对象存储。
// appendErrs 允许按调用序注入错误，用于驱动重试路径。
type fakeObjectStore struct {
	objects    map[string][]byte
	appendErrs []error
	appendCall int
	sizeCalls  int
}

func newFakeObjectStore() *fakeObjectStore {
	return &fakeObjectStore{objects: make(map[string][]byte)}
}

func (f *fakeObjectStore) Size(key string) (int64, error) {
	f.sizeCalls++
	data, ok := f.objects[key]
	if !ok {
		return 0, errObjectAbsent
	}
	return int64(len(data)), nil
}

func (f *fakeObjectStore) Append(key string, data []byte, position int64) (int64, error) {
	call := f.appendCall
	f.appendCall++
	if call < len(f.appendErrs) && f.appendErrs[call] != nil {
		return 0, f.appendErrs[call]
	}

	existing := f.objects[key]
	if position != int64(len(existing)) {
		return 0, errPositionMismatch
	}
	f.objects[key] = append(existing, data...)
	return int64(len(f.objects[key])), nil
}
```

- [ ] **Step 6: 确认 fake 满足接口并全部通过**

Run: `go vet ./cmd/trace-uploader/ && go test ./cmd/trace-uploader/ -run TestClassifyOSSError -v`
Expected: vet 无输出，测试 PASS

- [ ] **Step 7: 提交**

```bash
git add cmd/trace-uploader/object_store.go cmd/trace-uploader/object_store_test.go
git commit -m "feat(trace): 抽出对象存储 seam 与 OSS 错误分类"
```

## Task 2: 会话锁 seam

多实例并发追加同一对象会撞 OSS 409。用 Redis 锁把同一 session 的追加串行化。

**Files:**
- Create: `cmd/trace-uploader/session_lock.go`
- Test: `cmd/trace-uploader/session_lock_test.go`

**Interfaces:**
- Consumes: 无
- Produces:
  - `type sessionLocker interface { Lock(ctx context.Context, key string) (release func(), acquired bool) }` — `acquired` 为 false 时 `release` 是空操作但仍非 nil，调用方可无条件 defer
  - `func newRedisSessionLocker(rdb *redis.Client) *redisSessionLocker`

**行为契约（锁行为，非实现细节）：**
- 同一 key 在未释放前，第二个调用方必须拿不到锁。
- 释放只能释放自己持有的那一次，不能误删他人后续获得的同名锁。
- 锁必须自动过期，持有者进程崩溃后不能永久阻塞该 session。过期时间需明显长于一次追加（含重试）的耗时。
- Redis 不可用时按「拿不到锁」处理，绝不因锁故障而丢记录或绕过互斥。

- [ ] **Step 1: 写失败测试**

Create `cmd/trace-uploader/session_lock_test.go`:

```go
package main

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLockTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	srv := miniredis.RunT(t)
	return redis.NewClient(&redis.Options{Addr: srv.Addr()})
}

func TestSessionLock_SecondHolderIsRejectedUntilRelease(t *testing.T) {
	rdb := newLockTestRedis(t)
	defer rdb.Close()

	locker := newRedisSessionLocker(rdb)
	ctx := context.Background()

	release, acquired := locker.Lock(ctx, "7/sess-a")
	require.True(t, acquired, "首个持有者必须拿到锁")

	_, blocked := locker.Lock(ctx, "7/sess-a")
	assert.False(t, blocked, "锁未释放前第二个持有者必须被拒绝")

	release()

	release2, reacquired := locker.Lock(ctx, "7/sess-a")
	require.True(t, reacquired, "释放后必须可以重新获取")
	release2()
}

func TestSessionLock_DifferentSessionsDoNotContend(t *testing.T) {
	rdb := newLockTestRedis(t)
	defer rdb.Close()

	locker := newRedisSessionLocker(rdb)
	ctx := context.Background()

	releaseA, okA := locker.Lock(ctx, "7/sess-a")
	require.True(t, okA)
	defer releaseA()

	releaseB, okB := locker.Lock(ctx, "7/sess-b")
	assert.True(t, okB, "不同 session 之间不应互斥")
	releaseB()
}
```

- [ ] **Step 2: 追加「释放不误删他人锁」测试**

Append to `cmd/trace-uploader/session_lock_test.go`:

```go
// 持有者 A 的锁过期后被 B 抢到；此时 A 迟到的 release 不能删掉 B 的锁。
func TestSessionLock_ReleaseDoesNotDropAnotherHoldersLock(t *testing.T) {
	srv := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer rdb.Close()

	locker := newRedisSessionLocker(rdb)
	ctx := context.Background()

	releaseA, okA := locker.Lock(ctx, "7/sess-a")
	require.True(t, okA)

	// 让 A 的锁自然过期
	srv.FastForward(sessionLockTTL + time.Second)

	releaseB, okB := locker.Lock(ctx, "7/sess-a")
	require.True(t, okB, "A 的锁过期后 B 必须能获取")

	releaseA() // A 迟到的释放

	_, stolen := locker.Lock(ctx, "7/sess-a")
	assert.False(t, stolen, "A 的迟到释放不能让第三方拿到 B 仍持有的锁")

	releaseB()
}

func TestSessionLock_UnavailableRedisIsTreatedAsNotAcquired(t *testing.T) {
	srv := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer rdb.Close()
	srv.Close() // 模拟 Redis 不可用

	locker := newRedisSessionLocker(rdb)
	release, acquired := locker.Lock(context.Background(), "7/sess-a")

	assert.False(t, acquired, "Redis 故障必须按拿不到锁处理，不能放行并发写入")
	require.NotNil(t, release, "release 必须非 nil，调用方可无条件 defer")
	release() // 不得 panic
}
```

同时把 `"time"` 加入该测试文件的 import。

- [ ] **Step 3: 运行测试，确认失败**

Run: `go test ./cmd/trace-uploader/ -run TestSessionLock -v`
Expected: 编译失败，`undefined: newRedisSessionLocker`、`undefined: sessionLockTTL`

- [ ] **Step 4: 实现 session_lock.go**

Create `cmd/trace-uploader/session_lock.go`:

```go
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

const (
	// sessionLockTTL 必须明显长于一次追加（含 HEAD 重取与 3 次重试）的耗时，
	// 否则持有者仍在写时锁已过期，另一个实例会抢进来撞 409。
	sessionLockTTL = 60 * time.Second
	// sessionLockPrefix 与 trace:queue / trace:processing:* 同处一个命名空间。
	sessionLockPrefix = "trace:lock:"
)

// sessionLocker 串行化同一会话的追加写入。
type sessionLocker interface {
	// Lock 尝试获取 key 的独占权。acquired 为 false 时 release 是空操作，
	// 但始终非 nil，调用方可以无条件 defer release()。
	Lock(ctx context.Context, key string) (release func(), acquired bool)
}

type redisSessionLocker struct {
	rdb *redis.Client
}

func newRedisSessionLocker(rdb *redis.Client) *redisSessionLocker {
	return &redisSessionLocker{rdb: rdb}
}

// releaseScript 只在 value 仍是自己写入的 token 时删除，
// 避免锁过期后被他人获取、而自己迟到的释放误删对方的锁。
var releaseScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
    return redis.call('DEL', KEYS[1])
end
return 0
`)

func (l *redisSessionLocker) Lock(ctx context.Context, key string) (func(), bool) {
	noop := func() {}

	redisKey := sessionLockPrefix + key
	token := uuid.New().String()

	acquired, err := l.rdb.SetNX(ctx, redisKey, token, sessionLockTTL).Result()
	if err != nil {
		// Redis 故障按拿不到锁处理：宁可本轮不写，也不放行并发追加。
		fmt.Printf("Failed to acquire trace session lock %s: %v\n", redisKey, err)
		return noop, false
	}
	if !acquired {
		return noop, false
	}

	return func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := releaseScript.Run(releaseCtx, l.rdb, []string{redisKey}, token).Err(); err != nil {
			// 释放失败不是致命错误：TTL 会兜底。
			fmt.Printf("Failed to release trace session lock %s: %v\n", redisKey, err)
		}
	}, true
}
```

- [ ] **Step 5: 运行测试，确认通过**

Run: `go test ./cmd/trace-uploader/ -run TestSessionLock -v`
Expected: PASS（4 个测试）

- [ ] **Step 6: 提交**

```bash
git add cmd/trace-uploader/session_lock.go cmd/trace-uploader/session_lock_test.go
git commit -m "feat(trace): 新增会话追加互斥锁"
```

## Task 3: Uploader 改为单文件追加

**Files:**
- Modify: `cmd/trace-uploader/uploader.go`（整体重写，98 行 → 约 130 行）
- Modify: `cmd/trace-uploader/uploader_test.go`（`TestUploader_GenerateOSSPath` 与 `TestUploader_BuildOSSPath_UniqueAcrossRapidCalls` 断言「路径必须不同」，与新目标语义相反，必须改写）

**Interfaces:**
- Consumes: Task 1 的 `traceObjectStore` / `errObjectAbsent` / `errPositionMismatch` / `fakeObjectStore`；Task 2 的 `sessionLocker`
- Produces:
  - `func NewUploader(store traceObjectStore, locker sessionLocker, instanceID string) *Uploader`
  - `func (u *Uploader) Upload(ctx context.Context, tokenID int, sessionID string, records []*common.TraceRecord) error`
  - `func buildSessionObjectKey(tokenID int, sessionID string) string` — 返回 `traces/{tokenID}/session_{sessionID}.jsonl`；`sessionID` 为空时用 `unknown`
  - `var errSessionLocked = errors.New("session is being appended by another instance")` — Task 4 的 `main.go` 据此区分「跳过本轮」与「真失败」

**行为契约：**
- 锁拿不到时返回 `errSessionLocked`，**不得** ack、**不得** 从 aggregator 移除。
- 追加位置每次从 store 现取，不缓存。`errObjectAbsent` 视为位置 0。
- 遇 `errPositionMismatch` 必须重取位置后重试，最多 3 次。
- 同一 session 多次 `Upload` 必须落在同一个 key 上。

- [ ] **Step 1: 改写旧测试为新契约**

Replace the whole content of `cmd/trace-uploader/uploader_test.go`:

```go
package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubLocker 按预设结果响应，用于驱动锁竞争路径。
type stubLocker struct {
	grant     bool
	lockCalls int
	released  int
}

func (s *stubLocker) Lock(_ context.Context, _ string) (func(), bool) {
	s.lockCalls++
	if !s.grant {
		return func() {}, false
	}
	return func() { s.released++ }, true
}

func testRecords(sessionID string, flowIDs ...string) []*common.TraceRecord {
	records := make([]*common.TraceRecord, 0, len(flowIDs))
	for _, id := range flowIDs {
		records = append(records, &common.TraceRecord{
			TokenID:   7,
			SessionID: sessionID,
			FlowID:    id,
			Duration:  1.5,
			Status:    200,
			Timestamp: time.Now(),
			Request:   map[string]interface{}{"model": "claude-opus-4-8"},
			Response:  map[string]interface{}{"id": "msg-" + id},
		})
	}
	return records
}

func TestBuildSessionObjectKey_OneFilePerSession(t *testing.T) {
	key := buildSessionObjectKey(7, "866083c0-5036-4967-bf09-ddde403d2713")

	assert.Equal(t, "traces/7/session_866083c0-5036-4967-bf09-ddde403d2713.jsonl", key)
	assert.Equal(t, key, buildSessionObjectKey(7, "866083c0-5036-4967-bf09-ddde403d2713"),
		"同一会话必须始终解析到同一个对象")
}

func TestBuildSessionObjectKey_EmptySessionFallsBackToUnknown(t *testing.T) {
	// 丢数据比路径难看更糟：session_id 缺失时仍要落盘。
	assert.Equal(t, "traces/7/session_unknown.jsonl", buildSessionObjectKey(7, ""))
}
```

- [ ] **Step 2: 追加追加语义的核心测试**

Append to `cmd/trace-uploader/uploader_test.go`:

```go
func TestUpload_TwoBatchesLandInOneObjectAsSeparateLines(t *testing.T) {
	store := newFakeObjectStore()
	locker := &stubLocker{grant: true}
	uploader := NewUploader(store, locker, "pod-a")
	ctx := context.Background()

	require.NoError(t, uploader.Upload(ctx, 7, "sess-a", testRecords("sess-a", "f1")))
	require.NoError(t, uploader.Upload(ctx, 7, "sess-a", testRecords("sess-a", "f2", "f3")))

	require.Len(t, store.objects, 1, "两批记录必须落进同一个对象")
	content := string(store.objects["traces/7/session_sess-a.jsonl"])
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")

	require.Len(t, lines, 3, "三条记录应为三行")
	assert.Contains(t, lines[0], `"flow_id":"f1"`)
	assert.Contains(t, lines[1], `"flow_id":"f2"`)
	assert.Contains(t, lines[2], `"flow_id":"f3"`)
	assert.True(t, strings.HasSuffix(content, "\n"), "每行必须以换行结尾，否则下批追加会粘行")
}

func TestUpload_RecordRetainsMetadataFields(t *testing.T) {
	store := newFakeObjectStore()
	uploader := NewUploader(store, &stubLocker{grant: true}, "pod-a")

	require.NoError(t, uploader.Upload(context.Background(), 7, "sess-a", testRecords("sess-a", "f1")))

	line := string(store.objects["traces/7/session_sess-a.jsonl"])
	// 查询侧的过滤/排序/去重依赖这些字段，裁掉它们会让 trace_query 失效。
	assert.Contains(t, line, `"token_id":7`)
	assert.Contains(t, line, `"session_id":"sess-a"`)
	assert.Contains(t, line, `"status":200`)
	assert.Contains(t, line, `"instance_id":"pod-a"`)
	assert.Contains(t, line, `"timestamp":`)
}

func TestUpload_LockedSessionIsSkippedWithoutWriting(t *testing.T) {
	store := newFakeObjectStore()
	locker := &stubLocker{grant: false}
	uploader := NewUploader(store, locker, "pod-a")

	err := uploader.Upload(context.Background(), 7, "sess-a", testRecords("sess-a", "f1"))

	require.ErrorIs(t, err, errSessionLocked,
		"锁被占时必须返回 errSessionLocked，调用方据此跳过 ack")
	assert.Empty(t, store.objects, "拿不到锁时不得写入")
	assert.Equal(t, 0, store.appendCall, "拿不到锁时不得调用 Append")
}

func TestUpload_ReleasesLockAfterSuccess(t *testing.T) {
	locker := &stubLocker{grant: true}
	uploader := NewUploader(newFakeObjectStore(), locker, "pod-a")

	require.NoError(t, uploader.Upload(context.Background(), 7, "sess-a", testRecords("sess-a", "f1")))

	assert.Equal(t, 1, locker.released, "成功后必须释放锁，否则该会话会被自己阻塞到 TTL")
}
```

- [ ] **Step 3: 追加位置冲突与空记录测试**

Append to `cmd/trace-uploader/uploader_test.go`:

```go
func TestUpload_PositionMismatchIsRetriedAfterRefetch(t *testing.T) {
	store := newFakeObjectStore()
	// 第一次 Append 模拟位置过期，第二次正常写入。
	store.appendErrs = []error{errPositionMismatch}
	uploader := NewUploader(store, &stubLocker{grant: true}, "pod-a")

	err := uploader.Upload(context.Background(), 7, "sess-a", testRecords("sess-a", "f1"))

	require.NoError(t, err, "位置冲突必须重取位置后重试成功，而不是丢弃本批")
	assert.Equal(t, 2, store.appendCall, "应恰好重试一次")
	assert.Equal(t, 2, store.sizeCalls, "重试前必须重新查询位置")
	assert.Contains(t, string(store.objects["traces/7/session_sess-a.jsonl"]), `"flow_id":"f1"`)
}

func TestUpload_PersistentPositionMismatchFailsWithoutLosingRecords(t *testing.T) {
	store := newFakeObjectStore()
	store.appendErrs = []error{errPositionMismatch, errPositionMismatch, errPositionMismatch}
	uploader := NewUploader(store, &stubLocker{grant: true}, "pod-a")

	err := uploader.Upload(context.Background(), 7, "sess-a", testRecords("sess-a", "f1"))

	// 返回错误让调用方保留 processing list 中的记录，下次启动恢复。
	require.Error(t, err)
	assert.Equal(t, 3, store.appendCall, "重试上限为 3 次")
}

func TestUpload_EmptyRecordsIsNoOp(t *testing.T) {
	store := newFakeObjectStore()
	locker := &stubLocker{grant: true}
	uploader := NewUploader(store, locker, "pod-a")

	require.NoError(t, uploader.Upload(context.Background(), 7, "sess-a", nil))

	assert.Equal(t, 0, locker.lockCalls, "空批次不该去抢锁")
	assert.Empty(t, store.objects)
}
```

- [ ] **Step 4: 运行测试，确认失败**

Run: `go test ./cmd/trace-uploader/ -run "TestUpload|TestBuildSession" -v`
Expected: 编译失败，`NewUploader` 签名不匹配、`undefined: buildSessionObjectKey`、`undefined: errSessionLocked`

- [ ] **Step 5: 重写 uploader.go**

Replace the whole content of `cmd/trace-uploader/uploader.go`:

```go
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// errSessionLocked 表示另一个实例正在追加同一会话。
// 调用方必须把本批记录留在 processing list 里等下一轮，不得 ack。
var errSessionLocked = errors.New("session is being appended by another instance")

// appendMaxAttempts 覆盖「锁过期后被他人抢先追加」这一窄窗口。
const appendMaxAttempts = 3

// Uploader 把一个会话的全部轨迹追加进同一个对象。
type Uploader struct {
	store      traceObjectStore
	locker     sessionLocker
	instanceID string
}

func NewUploader(store traceObjectStore, locker sessionLocker, instanceID string) *Uploader {
	return &Uploader{store: store, locker: locker, instanceID: instanceID}
}

// buildSessionObjectKey 把会话映射到唯一的对象键。
// session_id 缺失时落到 unknown：丢数据比路径难看更糟。
func buildSessionObjectKey(tokenID int, sessionID string) string {
	if sessionID == "" {
		sessionID = "unknown"
	}
	return fmt.Sprintf("traces/%d/session_%s.jsonl", tokenID, sessionID)
}

// Upload 把 records 追加到会话对象末尾。
// 拿不到锁时返回 errSessionLocked，调用方应跳过本轮而非视为失败。
func (u *Uploader) Upload(ctx context.Context, tokenID int, sessionID string, records []*common.TraceRecord) error {
	if len(records) == 0 {
		return nil
	}

	payload, err := encodeTraceLines(records)
	if err != nil {
		return err
	}
	if len(payload) == 0 {
		return nil
	}

	key := buildSessionObjectKey(tokenID, sessionID)

	release, acquired := u.locker.Lock(ctx, fmt.Sprintf("%d/%s", tokenID, sessionID))
	defer release()
	if !acquired {
		return fmt.Errorf("%w: %s", errSessionLocked, key)
	}

	return u.appendWithRetry(key, payload, len(records))
}

// appendWithRetry 每次尝试前重新查询追加位置。位置不缓存：OSS 是唯一真相源，
// 进程重启与换 pod 因此天然正确。
func (u *Uploader) appendWithRetry(key string, payload []byte, recordCount int) error {
	var lastErr error

	for attempt := 0; attempt < appendMaxAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		position, err := u.store.Size(key)
		if err != nil {
			if !errors.Is(err, errObjectAbsent) {
				lastErr = err
				continue
			}
			position = 0 // 首次写入
		}

		if _, err := u.store.Append(key, payload, position); err != nil {
			lastErr = err
			continue
		}

		fmt.Printf("Appended %d records to OSS: %s (position %d)\n", recordCount, key, position)
		return nil
	}

	return fmt.Errorf("failed to append after %d attempts: %w", appendMaxAttempts, lastErr)
}

// encodeTraceLines 把记录序列化为 JSONL。单条记录序列化失败只跳过它，
// 不能让一条坏记录拖垮整批。
func encodeTraceLines(records []*common.TraceRecord) ([]byte, error) {
	var buffer bytes.Buffer
	for _, record := range records {
		line, err := common.Marshal(record)
		if err != nil {
			fmt.Printf("Failed to marshal record: %v\n", err)
			continue
		}
		buffer.Write(line)
		buffer.WriteByte('\n')
	}
	return buffer.Bytes(), nil
}
```

- [ ] **Step 6: 运行测试，确认通过**

Run: `go test ./cmd/trace-uploader/ -run "TestUpload|TestBuildSession" -v`
Expected: PASS（9 个测试）

注意 `TestUpload_PositionMismatchIsRetriedAfterRefetch` 断言 `sizeCalls == 2`：实现必须在每次 attempt 内部调用 `Size`，而不是在循环外调用一次。若断言失败说明位置被缓存了。

- [ ] **Step 7: 提交**

```bash
git add cmd/trace-uploader/uploader.go cmd/trace-uploader/uploader_test.go
git commit -m "feat(trace): 会话轨迹改为单对象追加写入"
```

## Task 4: 接线 main.go

**Files:**
- Modify: `cmd/trace-uploader/main.go`（`NewUploader` 调用处、`doUploadSessions`、`flushAllSessions`）
- Modify: `cmd/trace-uploader/consumer.go`（暴露 `*redis.Client` 供 locker 复用）

**Interfaces:**
- Consumes: Task 1 的 `newOSSObjectStore`；Task 2 的 `newRedisSessionLocker`；Task 3 的 `NewUploader` / `errSessionLocked`
- Produces: `func (c *Consumer) Client() *redis.Client`

**行为契约：**
- `errSessionLocked` 必须与真失败区分：既不 ack，也不打成错误日志噪音，下一轮 tick 自然重试。
- OSS 客户端创建仍在 `main` 里完成，`Consumer` 的 Redis 连接复用给 locker，不新建连接。

- [ ] **Step 1: 给 Consumer 加 Client 访问器**

In `cmd/trace-uploader/consumer.go`, append after `QueueLen`:

```go
// Client 暴露底层 Redis 连接，供会话锁复用同一个连接池。
func (c *Consumer) Client() *redis.Client {
	return c.rdb
}
```

- [ ] **Step 2: 把 OSS bucket 创建移出 Uploader**

`NewUploader` 不再自己建 OSS 客户端。在 `cmd/trace-uploader/main.go` 顶部 import 加入 `"github.com/aliyun/aliyun-oss-go-sdk/oss"`，然后新增：

```go
// newOSSBucket 建立 OSS 连接。配置错误属于启动期致命问题，直接退出比
// 带着坏配置跑起来更好。
func newOSSBucket(cfg *Config) *oss.Bucket {
	client, err := oss.New(cfg.OSSEndpoint, cfg.OSSAccessKeyID, cfg.OSSAccessKeySecret)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create OSS client: %v\n", err)
		os.Exit(1)
	}
	bucket, err := client.Bucket(cfg.OSSBucket)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get OSS bucket %s: %v\n", cfg.OSSBucket, err)
		os.Exit(1)
	}
	return bucket
}
```

- [ ] **Step 3: 替换 main() 中的 Uploader 构造**

In `cmd/trace-uploader/main.go`, replace these lines:

```go
	uploader := NewUploader(
		cfg.OSSEndpoint,
		cfg.OSSAccessKeyID,
		cfg.OSSAccessKeySecret,
		cfg.OSSBucket,
	)
```

with:

```go
	uploader := NewUploader(
		newOSSObjectStore(newOSSBucket(cfg)),
		newRedisSessionLocker(consumer.Client()),
		instanceID,
	)
```

注意这必须放在 `consumer := NewConsumer(...)` 之后。

- [ ] **Step 4: doUploadSessions 区分锁竞争与真失败**

In `cmd/trace-uploader/main.go`, replace the error branch inside `doUploadSessions`:

```go
		if err != nil {
			fmt.Printf("Failed to upload session %s: %v\n", sessionKey, err)
		} else {
```

with:

```go
		if err != nil {
			// 锁竞争是预期状态：另一实例正在写同一会话。本批留在
			// aggregator 与 processing list 中，下一轮 tick 重试。
			if errors.Is(err, errSessionLocked) {
				continue
			}
			fmt.Printf("Failed to upload session %s: %v\n", sessionKey, err)
		} else {
```

同样修改 `flushAllSessions` 里的对应分支：

```go
		if err != nil {
			if errors.Is(err, errSessionLocked) {
				// 关机时被别的实例占着锁：记录留在 processing list，
				// 由那个实例或下次启动恢复。
				continue
			}
			fmt.Printf("Failed to flush session %s: %v\n", sessionKey, err)
			// On failure, records stay in processing list for next startup recovery
		} else {
```

把 `"errors"` 加入 `cmd/trace-uploader/main.go` 的 import。

- [ ] **Step 5: 编译并跑全量包测试**

Run: `go build ./cmd/trace-uploader/ && go test ./cmd/trace-uploader/ -v`
Expected: 编译成功；测试 PASS（依赖真实 Redis 的 consumer 测试会 skip，属正常）

- [ ] **Step 6: 提交**

```bash
git add cmd/trace-uploader/main.go cmd/trace-uploader/consumer.go
git commit -m "feat(trace): uploader 接线对象存储与会话锁"
```

## Task 5: 查询侧改读文件尾部

单文件会超过 8 MiB 读取上限（参考样本 49 轮即 6.6 MB）。现在的 `oss.Range(0, maxBytes-1)` 从文件头读，长会话只能看到最老的记录，最新的永远读不到。

**Files:**
- Modify: `controller/trace_query.go:528-570`（`readTracesWithRange`、`scanTraceJSONL`）
- Modify: `controller/trace_query.go:488-526`（删除死代码 `findLatestTraceFile`）
- Test: `controller/trace_query_test.go`

**Interfaces:**
- Consumes: 无（独立于 Task 1-4，可并行）
- Produces: `func scanTraceJSONL(r io.Reader, limit int, skipFirstLine bool) ([]map[string]interface{}, error)` — 新增第三个参数

**行为契约：**
- 尾部读取会把首行切断，必须丢弃它，否则 `common.Unmarshal` 每次都报错刷日志。
- Range 读失败回退全量读时**不能**跳行，否则会丢掉真实的第一条记录。
- 返回的记录数仍受 `limit` 约束。

- [ ] **Step 1: 修正已有调用点**

`controller/trace_query_test.go:174` 已有一处 `scanTraceJSONL` 调用（在验证大记录不被 100 KiB 上限截断的测试里），签名加参数后会编译失败。改为：

```go
	traces, err := scanTraceJSONL(bytes.NewReader(append(line, '\n')), 10, false)
```

这里传 `false`：该测试构造的是完整单行记录，首行是真实数据。

- [ ] **Step 2: 写失败测试**

Append to `controller/trace_query_test.go`:

```go
func TestScanTraceJSONL_SkipsTruncatedFirstLine(t *testing.T) {
	// 模拟尾部读取：首行是被 Range 切断的残缺 JSON。
	body := `session_id":"sess-a","flow_id":"f0"}` + "\n" +
		`{"flow_id":"f1","session_id":"sess-a"}` + "\n" +
		`{"flow_id":"f2","session_id":"sess-a"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 10, true)

	require.NoError(t, err)
	require.Len(t, traces, 2, "残缺首行必须丢弃，其余行完整保留")
	assert.Equal(t, "f1", traces[0]["flow_id"])
	assert.Equal(t, "f2", traces[1]["flow_id"])
}

func TestScanTraceJSONL_KeepsFirstLineWhenNotTruncated(t *testing.T) {
	body := `{"flow_id":"f1"}` + "\n" + `{"flow_id":"f2"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 10, false)

	require.NoError(t, err)
	require.Len(t, traces, 2, "全量读时首行是真实记录，不得丢弃")
	assert.Equal(t, "f1", traces[0]["flow_id"])
}

func TestScanTraceJSONL_RespectsLimitAfterSkipping(t *testing.T) {
	body := `truncated}` + "\n" +
		`{"flow_id":"f1"}` + "\n" +
		`{"flow_id":"f2"}` + "\n" +
		`{"flow_id":"f3"}` + "\n"

	traces, err := scanTraceJSONL(strings.NewReader(body), 2, true)

	require.NoError(t, err)
	assert.Len(t, traces, 2, "limit 在跳过首行之后仍然生效")
}
```

该测试文件的 import 已含 `"strings"`、`"bytes"`、`"testing"`、`testify/require`、`testify/assert`，无需新增。

- [ ] **Step 3: 运行测试，确认失败**

Run: `go test ./controller/ -run TestScanTraceJSONL -v`
Expected: 编译失败，`not enough arguments in call to scanTraceJSONL`（新测试传 3 个参数，实现只收 2 个）

- [ ] **Step 4: 改 readTracesWithRange 与 scanTraceJSONL**

In `controller/trace_query.go`, replace `readTracesWithRange` and the signature of `scanTraceJSONL`:

```go
func readTracesWithRange(ossPath string, limit int) ([]map[string]interface{}, error) {
	// 一个会话现在只有一个对象，长会话可以远超读取上限，所以读尾部而不是
	// 读头部——用户要看的是最近几轮，不是最早几轮。
	maxBytes := common.GetTraceReadMaxBytes()

	body, err := ossBucketCache.GetObject(ossPath, oss.NormalizedRange(fmt.Sprintf("-%d", maxBytes)))
	if err == nil {
		defer body.Close()
		// 尾部读取几乎必然从某一行中间切开，首行是残缺 JSON，必须丢弃。
		return scanTraceJSONL(io.LimitReader(body, maxBytes), limit, true)
	}

	// 回退全量读：此时首行是真实记录，不能跳过。
	body, err = ossBucketCache.GetObject(ossPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read OSS object: %w", err)
	}
	defer body.Close()

	return scanTraceJSONL(io.LimitReader(body, maxBytes), limit, false)
}

// scanTraceJSONL 逐行解码轨迹记录。skipFirstLine 用于尾部读取场景：
// 字节级切割会留下一个残缺的首行，若不丢弃则每次查询都刷一条解析错误日志。
func scanTraceJSONL(r io.Reader, limit int, skipFirstLine bool) ([]map[string]interface{}, error) {
	maxBytes := common.GetTraceReadMaxBytes()

	var traces []map[string]interface{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), int(maxBytes))

	if skipFirstLine {
		scanner.Scan()
	}

	for scanner.Scan() && len(traces) < limit {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var trace map[string]interface{}
		if err := common.Unmarshal(line, &trace); err != nil {
			common.SysError(fmt.Sprintf("Failed to parse trace line: %v", err))
			continue
		}
		traces = append(traces, trace)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan JSONL: %w", err)
	}
	return traces, nil
}
```

- [ ] **Step 5: 删除死代码 findLatestTraceFile**

删除 `controller/trace_query.go` 中整个 `findLatestTraceFile` 函数（原 488-526 行）。它没有任何调用点，且 `filename[:13]` 的 date-hour 解析在新命名下必然失效。

Run: `grep -rn "findLatestTraceFile" --include=*.go . | grep -v worktree`
Expected: 无输出

- [ ] **Step 6: 运行测试，确认通过**

Run: `go test ./controller/ -run TestScanTraceJSONL -v && go build ./...`
Expected: 3 个新测试 PASS，全项目编译通过

若 `oss.NormalizedRange` 的 `-N` 语法被 SDK 拒绝，改用 `oss.NormalizedRange("-"+strconv.FormatInt(maxBytes, 10))` 并确认 import 含 `strconv`。该 SDK 版本（v3.0.2+incompatible）的 `NormalizedRange` 直接透传字符串给 `Range` header，`-N` 是 HTTP 标准的 suffix-byte-range 写法。

- [ ] **Step 7: 提交**

```bash
git add controller/trace_query.go controller/trace_query_test.go
git commit -m "fix(trace): 单文件轨迹改读尾部并删除失效的分片查找"
```

## Task 6: 全量验证与文档

**Files:**
- Modify: `CHANGELOG.md`
- Verify: `test/integration/trace_e2e_test.go`（不改，只确认仍通过）

**Interfaces:**
- Consumes: Task 1-5 的全部产出
- Produces: 无新接口

- [ ] **Step 1: 确认主链路文件未被改动**

Run: `git diff --name-only main...HEAD -- middleware/ common/trace_writer.go router/`
Expected: 无输出。若有输出说明违反了 Global Constraints 中「不得触碰 relay 请求路径」的约束，必须回退这些改动。

- [ ] **Step 2: 全量编译与测试**

Run: `go build ./... && go test ./cmd/trace-uploader/ ./controller/ ./middleware/ ./relay/helper/ -count=1`
Expected: 全部 PASS。依赖真实 Redis 的 consumer 测试 skip 属正常。

- [ ] **Step 3: 确认端到端测试仍通过**

Run: `go test ./test/integration/ -run Trace -v -count=1`
Expected: PASS 或 skip（若需要外部依赖）。若 FAIL 需检查是否因 `NewUploader` 签名变化波及。

- [ ] **Step 4: go vet 与格式检查**

Run: `go vet ./cmd/trace-uploader/ ./controller/ && gofmt -l cmd/trace-uploader controller`
Expected: 两条命令均无输出

- [ ] **Step 5: 更新 CHANGELOG**

在 `CHANGELOG.md` 的未发布小节追加：

```markdown
### 变更

- 会话轨迹改为「一个会话一个文件」：OSS 路径由分片 `traces/{token_id}/{session_id}/{时间戳}-{实例}.jsonl` 改为单对象 `traces/{token_id}/session_{session_id}.jsonl`，通过 AppendObject 追加写入，多实例并发用 Redis 锁串行化。
- 轨迹查询改为读取文件尾部，长会话不再因超过读取上限而只能看到最早的记录。
```

- [ ] **Step 6: 提交**

```bash
git add CHANGELOG.md
git commit -m "docs(trace): CHANGELOG 记录会话轨迹单文件落盘"
```

## 部署须知

- 无新增环境变量。`TRACE_OSS_*` 与 `REDIS_CONN_STRING` 沿用现有配置。
- 新增 Redis key 前缀 `trace:lock:*`，TTL 60 秒，与现有 `trace:queue` / `trace:processing:*` / `trace:heartbeat:*` 同命名空间。
- OSS bucket 需允许 `AppendObject`。**追加型对象与普通对象不可互换**：若某个 key 已存在由 `PutObject` 创建的普通对象，对它 `AppendObject` 会失败（`ObjectNotAppendable`）。按 spec 决定，测试阶段会清理 OSS 上已有的旧分片数据，新 key 命名（`session_*.jsonl`）也与旧分片路径不冲突，因此不会遇到该情况。若线上意外出现该错误，处理方式是删除该对象后重建。

## 回滚

按 task 逐个 revert 即可，无数据迁移、无 schema 变更、无配置变更。回滚后新写入恢复为分片模式；回滚期间产生的单文件对象不会被旧代码读取（旧 `listTracesFromOSS` 用 `traces/{tid}/` 前缀仍能列到它们，`scanTraceJSONL` 也能正常解析，只是从头部读）。

