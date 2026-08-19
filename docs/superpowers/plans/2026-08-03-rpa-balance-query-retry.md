# RPA 余额查询重试机制实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 ops-site RPA 类型渠道余额查询增加透明重试机制（最多 3 次），网络抖动时自动重试，仍失败才走钉钉通知+收敛逻辑。

**Architecture:** 在 `balance_job.go` 的 `queryBalance` 方法中包装 RPA 查询调用，失败时最多重试 3 次，所有重试失败后才返回错误；重试过程记录日志但对上层透明。前端无需改动。

**Tech Stack:** Go 1.22+, ops-site 独立模块

## Global Constraints

- 遵循 ops-site/CLAUDE.md 12 条铁律
- 重试范围：仅 RPA 类型渠道（`t.SiteType == "rpa"`）
- 重试次数：最多 3 次（首次 + 最多 2 次重试）
- 日志记录：每次重试记录 warn 级别日志，标注尝试次数
- 行为透明：对 `pollTarget` 调用方完全透明，成功/失败语义不变
- 非 RPA 类型不受影响：保持原逻辑

## Task 1: 添加 RPA 查询重试包装函数

**Files:**
- Modify: `internal/feature/datasource/balance_job.go:243-272`

**Interfaces:**
- Consumes: `PollJob.rpaFn rpaQueryFunc`, `PollJob.rpaCDPURL string`, `PollJob.logger *slog.Logger`
- Produces: `queryBalanceWithRetry(ctx, t, maxRetries) (RPASnapshot, error)` — 内部方法，对 RPA 类型站点包装重试逻辑

- [ ] **Step 1: 编写失败测试 — 验证重试 3 次后返回错误**

在 `balance_job_test.go` 文件末尾添加测试：

```go
func TestQueryBalanceWithRetry_RPAFailsAfter3Attempts(t *testing.T) {
	callCount := 0
	mockRPA := func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
		callCount++
		return RPASnapshot{}, fmt.Errorf("network timeout")
	}
	
	job := &PollJob{
		rpaFn:     mockRPA,
		rpaCDPURL: "http://localhost:9222",
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	
	target := datasourcestore.UpstreamTarget{
		ID:       1,
		Name:     "test-rpa",
		SiteType: "rpa",
		BaseURL:  "https://example.com/balance",
		SK:       "adapter-a",
	}
	
	_, err := job.queryBalanceWithRetry(context.Background(), target, 3)
	
	require.Error(t, err)
	require.Contains(t, err.Error(), "network timeout")
	require.Equal(t, 3, callCount, "应该尝试 3 次（首次 + 2 次重试）")
}
```

- [ ] **Step 2: 运行测试确认失败**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test -v -run TestQueryBalanceWithRetry_RPAFailsAfter3Attempts ./internal/feature/datasource/
```

Expected: FAIL with "job.queryBalanceWithRetry undefined"

- [ ] **Step 3: 实现 queryBalanceWithRetry 方法**

在 `balance_job.go` 的 `queryBalance` 方法之后（约 272 行后）添加：

```go
// queryBalanceWithRetry RPA 类型站点查询包装，失败时自动重试最多 maxRetries 次。
// 所有尝试均失败后返回最后一次错误。每次重试记录 warn 日志。
func (j *PollJob) queryBalanceWithRetry(ctx context.Context, t datasourcestore.UpstreamTarget, maxRetries int) (RPASnapshot, error) {
	if t.SiteType != "rpa" {
		// 非 RPA 类型走原逻辑，不重试
		bal, err := j.queryFn(ctx, t.BaseURL, t.SK, t.UserID)
		if err != nil {
			return RPASnapshot{}, err
		}
		return RPASnapshot{Balance: bal}, nil
	}
	
	// RPA 类型：重试逻辑
	var lastErr error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		snap, err := j.queryBalance(ctx, t)
		if err == nil {
			if attempt > 1 && j.logger != nil {
				j.logger.Info("rpa query succeeded after retry", "target", t.Name, "attempt", attempt)
			}
			return snap, nil
		}
		lastErr = err
		if j.logger != nil {
			j.logger.Warn("rpa query failed, will retry", "target", t.Name, "attempt", attempt, "max", maxRetries, "err", err)
		}
		// 最后一次失败不等待
		if attempt < maxRetries {
			// 简单固定间隔 500ms，避免瞬时重试打满上游
			select {
			case <-ctx.Done():
				return RPASnapshot{}, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	return RPASnapshot{}, lastErr
}
```

- [ ] **Step 4: 运行测试确认通过**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test -v -run TestQueryBalanceWithRetry_RPAFailsAfter3Attempts ./internal/feature/datasource/
```

Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add internal/feature/datasource/balance_job.go internal/feature/datasource/balance_job_test.go
git commit -m "feat(ops-site/datasource): add RPA balance query retry wrapper

- 新增 queryBalanceWithRetry 方法，RPA 类型站点失败时自动重试最多 3 次
- 每次重试记录 warn 日志，成功后记录 info
- 非 RPA 类型不受影响，保持原逻辑
- 测试覆盖：重试 3 次后仍失败返回错误

Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>"
```

## Task 2: 添加重试成功场景测试

**Files:**
- Modify: `internal/feature/datasource/balance_job_test.go` (末尾追加)

**Interfaces:**
- Consumes: `queryBalanceWithRetry(ctx, t, maxRetries)` from Task 1
- Produces: 测试覆盖：第 2 次尝试成功返回余额

- [ ] **Step 1: 编写测试 — 第 2 次尝试成功**

在 `balance_job_test.go` 文件末尾添加：

```go
func TestQueryBalanceWithRetry_RPASucceedsOnSecondAttempt(t *testing.T) {
	callCount := 0
	mockRPA := func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
		callCount++
		if callCount < 2 {
			return RPASnapshot{}, fmt.Errorf("temporary network error")
		}
		return RPASnapshot{Balance: 123.45}, nil
	}
	
	job := &PollJob{
		rpaFn:     mockRPA,
		rpaCDPURL: "http://localhost:9222",
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	
	target := datasourcestore.UpstreamTarget{
		ID:       1,
		Name:     "test-rpa",
		SiteType: "rpa",
		BaseURL:  "https://example.com/balance",
		SK:       "adapter-a",
	}
	
	snap, err := job.queryBalanceWithRetry(context.Background(), target, 3)
	
	require.NoError(t, err)
	require.Equal(t, 123.45, snap.Balance)
	require.Equal(t, 2, callCount, "应该在第 2 次尝试成功")
}
```

- [ ] **Step 2: 运行测试确认通过**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test -v -run TestQueryBalanceWithRetry_RPASucceedsOnSecondAttempt ./internal/feature/datasource/
```

Expected: PASS

- [ ] **Step 3: 提交**

```bash
git add internal/feature/datasource/balance_job_test.go
git commit -m "test(ops-site/datasource): add RPA retry success scenario test

- 测试第 2 次尝试成功返回余额
- 验证重试次数符合预期

Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>"
```

## Task 3: 集成重试逻辑到 pollTarget

**Files:**
- Modify: `internal/feature/datasource/balance_job.go:138-172` (pollTarget 方法)

**Interfaces:**
- Consumes: `queryBalanceWithRetry(ctx, t, maxRetries)` from Task 1
- Produces: `pollTarget` 方法调用 `queryBalanceWithRetry` 替代 `queryBalance`

- [ ] **Step 1: 编写集成测试 — pollTarget 走重试逻辑**

在 `balance_job_test.go` 文件末尾添加：

```go
func TestPollTarget_RPARetriesOnFailure(t *testing.T) {
	db := newTestDB(t)
	store := datasourcestore.New(db)
	
	// 创建 RPA 类型 target
	id, err := store.CreateUpstream(context.Background(), datasourcestore.UpstreamTarget{
		Name:     "retry-test-rpa",
		BaseURL:  "https://example.com/balance",
		SK:       "adapter-a",
		SiteType: "rpa",
		Enabled:  true,
	})
	require.NoError(t, err)
	
	callCount := 0
	mockRPA := func(ctx context.Context, endpoint, balanceURL, adapter, loginURLPattern string) (RPASnapshot, error) {
		callCount++
		if callCount < 3 {
			return RPASnapshot{}, fmt.Errorf("network flaky")
		}
		return RPASnapshot{Balance: 99.99}, nil
	}
	
	job := &PollJob{
		store:     store,
		rpaFn:     mockRPA,
		rpaCDPURL: "http://localhost:9222",
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:       func() int64 { return 1000000000 },
	}
	
	target, _ := store.GetUpstream(context.Background(), id)
	job.pollTarget(context.Background(), target)
	
	// 验证第 3 次成功，history 记录了成功余额
	hist, _ := store.UpstreamHistorySince(context.Background(), id, 0)
	require.Len(t, hist, 1)
	require.True(t, hist[0].OK)
	require.Equal(t, 99.99, hist[0].Balance)
	require.Equal(t, 3, callCount, "应该重试到第 3 次成功")
}
```

- [ ] **Step 2: 运行测试确认失败**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test -v -run TestPollTarget_RPARetriesOnFailure ./internal/feature/datasource/
```

Expected: FAIL (callCount 应该是 1，因为还未集成重试)

- [ ] **Step 3: 修改 pollTarget 调用 queryBalanceWithRetry**

在 `balance_job.go` 的 `pollTarget` 方法中（约 143 行），将：

```go
snap, qErr := j.queryBalance(ctx, t)
```

替换为：

```go
snap, qErr := j.queryBalanceWithRetry(ctx, t, 3)
```

- [ ] **Step 4: 运行测试确认通过**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test -v -run TestPollTarget_RPARetriesOnFailure ./internal/feature/datasource/
```

Expected: PASS

- [ ] **Step 5: 运行全部 datasource 测试确保无回归**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test -v ./internal/feature/datasource/
```

Expected: 所有测试 PASS

- [ ] **Step 6: 提交**

```bash
git add internal/feature/datasource/balance_job.go internal/feature/datasource/balance_job_test.go
git commit -m "feat(ops-site/datasource): integrate RPA retry into pollTarget

- pollTarget 调用 queryBalanceWithRetry 替代 queryBalance
- RPA 类型渠道失败时透明重试最多 3 次
- 仍失败才走钉钉通知+收敛逻辑
- 测试覆盖：pollTarget 集成重试逻辑，第 3 次成功写入 history

Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>"
```

## Task 4: 验证非 RPA 类型不受影响

**Files:**
- Modify: `internal/feature/datasource/balance_job_test.go` (末尾追加)

**Interfaces:**
- Consumes: `queryBalanceWithRetry(ctx, t, maxRetries)` from Task 1
- Produces: 测试覆盖：非 RPA 类型站点不走重试逻辑

- [ ] **Step 1: 编写测试 — 非 RPA 类型首次失败即返回**

在 `balance_job_test.go` 文件末尾添加：

```go
func TestQueryBalanceWithRetry_NonRPANoRetry(t *testing.T) {
	callCount := 0
	mockQuery := func(ctx context.Context, baseURL, sk string, userID int64) (float64, error) {
		callCount++
		return 0, fmt.Errorf("api error")
	}
	
	job := &PollJob{
		queryFn: mockQuery,
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	
	target := datasourcestore.UpstreamTarget{
		ID:       1,
		Name:     "test-http",
		SiteType: "http", // 非 RPA 类型
		BaseURL:  "https://api.example.com",
		SK:       "sk-123",
		UserID:   456,
	}
	
	_, err := job.queryBalanceWithRetry(context.Background(), target, 3)
	
	require.Error(t, err)
	require.Contains(t, err.Error(), "api error")
	require.Equal(t, 1, callCount, "非 RPA 类型首次失败即返回，不重试")
}
```

- [ ] **Step 2: 运行测试确认通过**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test -v -run TestQueryBalanceWithRetry_NonRPANoRetry ./internal/feature/datasource/
```

Expected: PASS

- [ ] **Step 3: 提交**

```bash
git add internal/feature/datasource/balance_job_test.go
git commit -m "test(ops-site/datasource): verify non-RPA types skip retry

- 测试非 RPA 类型站点首次失败即返回
- 验证重试逻辑仅作用于 RPA 类型

Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>"
```

## Task 5: 文档更新

**Files:**
- Modify: `ops-site/CLAUDE.md` (如需补充 RPA 重试机制说明)

**Interfaces:**
- Consumes: 前 4 个 task 完成的实现
- Produces: 更新文档说明 RPA 余额查询重试机制

- [ ] **Step 1: 检查是否需要更新文档**

Review `ops-site/CLAUDE.md` 和相关设计文档，确认是否需要补充 RPA 重试机制说明。

如果需要，在适当位置添加：

```markdown
### RPA 余额查询重试机制

RPA 类型渠道余额查询失败时自动重试最多 3 次（首次 + 最多 2 次重试），每次重试间隔 500ms。所有尝试均失败后才走钉钉通知+收敛逻辑。非 RPA 类型不受影响，保持首次失败即报错的原逻辑。

重试过程对上层透明，`pollTarget` 调用方无感知。每次重试记录 warn 级别日志，成功后记录 info 级别日志。
```

- [ ] **Step 2: 如有修改，提交文档**

```bash
git add ops-site/CLAUDE.md
git commit -m "docs(ops-site): document RPA balance query retry mechanism

- 说明 RPA 类型渠道失败时自动重试最多 3 次
- 明确非 RPA 类型不受影响
- 补充重试日志记录说明

Co-Authored-By: Claude Fable 5 <noreply@anthropic.com>"
```

如无需修改文档，跳过此 task。
