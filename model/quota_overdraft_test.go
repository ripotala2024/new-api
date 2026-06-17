package model

// quota_overdraft_test.go — 验证「预扣费竞态超额消费」修复
//
// 场景重现：在旧版本中，"检查余额" 和 "扣减余额" 是两步独立操作（TOCTOU），
// 高并发下多个请求同时读到旧余额、各自通过检查、再各自写入扣减，导致余额变负。
//
// 修复方案：DecreaseUserQuotaAtomic 使用 "UPDATE ... WHERE quota >= N" 原子 CAS，
// 扣减失败时返回 ErrInsufficientQuota（HTTP 403），彻底消除竞态窗口。
//
// 运行：
//   cd /home/user/new-api
//   go test ./model/ -run TestQuotaOverdraft -v

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func createTestUserWithQuota(t *testing.T, quota int) *User {
	t.Helper()
	user := &User{
		Username:    "test_overdraft_" + t.Name(),
		Password:    "testpassword",
		DisplayName: "Overdraft Test User",
		Role:        1,
		Status:      1,
		Quota:       quota,
	}
	require.NoError(t, DB.Create(user).Error)
	t.Cleanup(func() { DB.Unscoped().Delete(user) })
	return user
}

func getDBQuota(t *testing.T, userID int) int {
	t.Helper()
	var q int
	require.NoError(t, DB.Model(&User{}).Where("id = ?", userID).Select("quota").Scan(&q).Error)
	return q
}

// ---------------------------------------------------------------------------
// Part 1: 展示旧版漏洞（无保护的 decreaseUserQuota）
// ---------------------------------------------------------------------------

// TestQuotaOverdraft_NonAtomicAllowsNegative 直接调用非原子版本证明它不做任何余额检查：
// 无论当前 quota 是多少，decreaseUserQuota 都会把余额扣到负数。
func TestQuotaOverdraft_NonAtomicAllowsNegative(t *testing.T) {
	user := createTestUserWithQuota(t, 100)

	// 直接扣 200（远超余额 100）
	require.NoError(t, decreaseUserQuota(user.Id, 200))

	finalQuota := getDBQuota(t, user.Id)
	t.Logf("[旧版] quota 100 扣减 200 后 = %d（预期: -100，已超额）", finalQuota)

	// 旧版：无任何保护，余额直接为负
	assert.Equal(t, -100, finalQuota,
		"旧版 decreaseUserQuota 无余额检查，quota 应被扣成 -100")
}

// TestQuotaOverdraft_NonAtomicConcurrent 模拟高并发竞态：
// 10 个并发 goroutine 各扣 20，但余额只有 100（只够扣 5 次）。
// 旧版：全部 10 次成功，quota 变为 -100。
func TestQuotaOverdraft_NonAtomicConcurrent(t *testing.T) {
	const (
		initialQuota  = 100
		deductPerReq  = 20
		numGoroutines = 10
		// 只够扣 5 次，但 10 次全部成功 —— 这就是 bug
	)

	user := createTestUserWithQuota(t, initialQuota)

	var wg sync.WaitGroup
	var succeeded int64

	// 所有 goroutine 同时释放，尽量制造竞态窗口
	start := make(chan struct{})
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			// 旧版流程：先读余额（此处跳过，直接模拟"已通过检查"后的写入）
			if err := decreaseUserQuota(user.Id, deductPerReq); err == nil {
				atomic.AddInt64(&succeeded, 1)
			}
		}()
	}
	close(start) // 同时放行所有 goroutine
	wg.Wait()

	finalQuota := getDBQuota(t, user.Id)
	t.Logf("[旧版] 初始 quota=%d，并发 %d 个请求各扣 %d",
		initialQuota, numGoroutines, deductPerReq)
	t.Logf("[旧版] 成功次数=%d，最终 quota=%d（预期≥0，实际已超额）",
		succeeded, finalQuota)

	// 旧版：全部 10 次都"成功"，quota = 100 - 10*20 = -100
	assert.Equal(t, int64(numGoroutines), succeeded,
		"旧版：所有 goroutine 都能成功扣减（无余额保护）")
	assert.Equal(t, initialQuota-numGoroutines*deductPerReq, finalQuota,
		"旧版：quota 被扣到负数 %d", initialQuota-numGoroutines*deductPerReq)
	assert.Less(t, finalQuota, 0, "旧版：quota 为负数，超额消费已发生")
}

// ---------------------------------------------------------------------------
// Part 2: 验证新版修复（DecreaseUserQuotaAtomic）
// ---------------------------------------------------------------------------

// TestQuotaOverdraft_AtomicBlocksNegative 证明 DecreaseUserQuotaAtomic 会
// 在余额不足时拒绝扣减并返回 ErrInsufficientQuota，quota 保持不变。
func TestQuotaOverdraft_AtomicBlocksNegative(t *testing.T) {
	user := createTestUserWithQuota(t, 100)

	// 扣 200（远超余额 100）
	err := DecreaseUserQuotaAtomic(user.Id, 200)

	finalQuota := getDBQuota(t, user.Id)
	t.Logf("[新版] quota 100 扣减 200 后 = %d，错误: %v", finalQuota, err)

	assert.ErrorIs(t, err, ErrInsufficientQuota,
		"新版：余额不足时必须返回 ErrInsufficientQuota")
	assert.Equal(t, 100, finalQuota,
		"新版：扣减被拒绝，quota 不能改变")
}

// TestQuotaOverdraft_AtomicConcurrentNoDraft 相同的并发场景，使用修复后的原子版本：
// 10 个并发 goroutine 各扣 20，余额 100 只够扣 5 次。
// 新版：最多 5 次成功，quota ≥ 0，不会超额。
func TestQuotaOverdraft_AtomicConcurrentNoDraft(t *testing.T) {
	const (
		initialQuota   = 100
		deductPerReq   = 20
		numGoroutines  = 10
		maxCanSucceed  = initialQuota / deductPerReq // 5
	)

	user := createTestUserWithQuota(t, initialQuota)

	var wg sync.WaitGroup
	var succeeded, failed int64

	start := make(chan struct{})
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := DecreaseUserQuotaAtomic(user.Id, deductPerReq); err == nil {
				atomic.AddInt64(&succeeded, 1)
			} else {
				atomic.AddInt64(&failed, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	finalQuota := getDBQuota(t, user.Id)
	t.Logf("[新版] 初始 quota=%d，并发 %d 个请求各扣 %d",
		initialQuota, numGoroutines, deductPerReq)
	t.Logf("[新版] 成功=%d，被拒=%d，最终 quota=%d（预期 ≥ 0）",
		succeeded, failed, finalQuota)

	// 新版：成功次数不超过 maxCanSucceed（余额上限）
	assert.LessOrEqual(t, int(succeeded), maxCanSucceed,
		"新版：成功扣减次数不能超过余额上限 %d", maxCanSucceed)
	assert.GreaterOrEqual(t, finalQuota, 0,
		"新版：quota 不能为负数，超额消费已被阻止")
	assert.Equal(t, initialQuota-int(succeeded)*deductPerReq, finalQuota,
		"新版：最终 quota = 初始 - 成功次数 × 每次扣减量")
}

// TestQuotaOverdraft_AtomicExactBoundary 边界情况：余额恰好等于扣减量。
func TestQuotaOverdraft_AtomicExactBoundary(t *testing.T) {
	user := createTestUserWithQuota(t, 50)

	// 刚好够扣
	require.NoError(t, DecreaseUserQuotaAtomic(user.Id, 50))
	assert.Equal(t, 0, getDBQuota(t, user.Id), "余额等于扣减量时应成功，结果为 0")

	// 再扣 1：余额已是 0，应拒绝
	err := DecreaseUserQuotaAtomic(user.Id, 1)
	assert.ErrorIs(t, err, ErrInsufficientQuota, "余额为 0 时再扣应返回 ErrInsufficientQuota")
	assert.Equal(t, 0, getDBQuota(t, user.Id), "被拒绝后 quota 仍为 0")
}

// TestQuotaOverdraft_AtomicZeroAmount 扣减量为 0 时不做任何操作。
func TestQuotaOverdraft_AtomicZeroAmount(t *testing.T) {
	user := createTestUserWithQuota(t, 100)
	require.NoError(t, DecreaseUserQuotaAtomic(user.Id, 0))
	assert.Equal(t, 100, getDBQuota(t, user.Id), "扣减量为 0 时 quota 不变")
}
