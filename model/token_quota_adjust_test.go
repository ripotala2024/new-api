package model

import (
	"fmt"
	"net/url"
	"os"
	"sort"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupTokenTestDB(t *testing.T) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", url.QueryEscape(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Token{}))

	prevDB := DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, prevLogType)
	InitCol()
	t.Cleanup(func() {
		DB = prevDB
		common.SetDatabaseTypes(prevMainType, prevLogType)
		InitCol()
		_ = sqlDB.Close()
	})
}

// TestAdjustTokenQuota_AtomicIncrement 锁定本功能的核心不变式：余额调整是
// 增量而非覆盖。模拟「管理员读到旧余额快照 → 期间发生扣费 → 管理员提交调整」
// 这一真实时序，调整结果必须建立在扣费后的余额之上，不能把扣费抹掉。
func TestAdjustTokenQuota_AtomicIncrement(t *testing.T) {
	setupTokenTestDB(t)
	token := &Token{Id: 1, UserId: 1, Key: "k-atomic", RemainQuota: 1000, UsedQuota: 0}
	require.NoError(t, DB.Create(token).Error)

	// 管理员此刻读到的快照是 1000（后续不再使用该值，正是修复的关键）。
	snapshot := token.RemainQuota
	require.Equal(t, 1000, snapshot)

	// 并发扣费：余额 1000 -> 700，已用 0 -> 300。
	require.NoError(t, decreaseTokenQuota(1, 300))

	// 管理员基于旧快照提交「+500」。
	result, err := AdjustTokenQuota(1, "k-atomic", 500)
	require.NoError(t, err)

	var got Token
	require.NoError(t, DB.First(&got, 1).Error)
	assert.Equal(t, 1200, got.RemainQuota, "必须是 700+500；若为 1500 说明扣费被覆盖")
	assert.Equal(t, 700, result.Before, "Before 应为扣费后的真实值，而非管理员快照")
	assert.Equal(t, 1200, result.After)
	assert.Equal(t, 500, result.Delta)
}

// TestAdjustTokenQuota_UsedQuotaUntouched 锁定「管理员调整余额不是消费」这一
// 语义：used_quota 必须保持不变。计费路径的 increase/decreaseTokenQuota 会反向
// 改 used_quota，若误用它们，管理员加额度会把「已用」改小甚至变负，统计失真。
func TestAdjustTokenQuota_UsedQuotaUntouched(t *testing.T) {
	setupTokenTestDB(t)
	require.NoError(t, DB.Create(&Token{Id: 1, UserId: 1, Key: "k-used", RemainQuota: 100, UsedQuota: 80}).Error)

	_, err := AdjustTokenQuota(1, "k-used", 500)
	require.NoError(t, err)

	var got Token
	require.NoError(t, DB.First(&got, 1).Error)
	assert.Equal(t, 600, got.RemainQuota)
	assert.Equal(t, 80, got.UsedQuota, "已用额度不得被余额调整影响")
}

// TestAdjustTokenQuota_SubtractGuards 锁定扣减方向的边界：允许扣到恰好 0，
// 但不得把余额扣成负数。该保护由 SQL 的 remain_quota >= -delta 条件在行锁内
// 判定，因此并发下同样成立；失败时必须不产生任何写入。
func TestAdjustTokenQuota_SubtractGuards(t *testing.T) {
	tests := []struct {
		name      string
		initial   int
		delta     int
		wantQuota int
		wantErr   bool
	}{
		{name: "扣减到恰好 0 允许", initial: 300, delta: -300, wantQuota: 0},
		{name: "正常扣减", initial: 300, delta: -100, wantQuota: 200},
		{name: "超额扣减被拒且不写入", initial: 300, delta: -301, wantQuota: 300, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTokenTestDB(t)
			require.NoError(t, DB.Create(&Token{Id: 1, UserId: 1, Key: "k-sub", RemainQuota: tt.initial}).Error)

			_, err := AdjustTokenQuota(1, "k-sub", tt.delta)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			var got Token
			require.NoError(t, DB.First(&got, 1).Error)
			assert.Equal(t, tt.wantQuota, got.RemainQuota)
		})
	}
}

// TestAdjustTokenQuota_RejectsZeroAndMissing 覆盖两个早退分支：delta 为 0 是
// 无意义调整（应报错而非写一条空审计），令牌不存在时不能静默成功。
func TestAdjustTokenQuota_RejectsZeroAndMissing(t *testing.T) {
	setupTokenTestDB(t)
	require.NoError(t, DB.Create(&Token{Id: 1, UserId: 1, Key: "k-zero", RemainQuota: 100}).Error)

	_, err := AdjustTokenQuota(1, "k-zero", 0)
	require.Error(t, err, "delta 为 0 应被拒绝")

	_, err = AdjustTokenQuota(999, "k-missing", 100)
	require.Error(t, err, "令牌不存在应报错")
}

// TestTokenUpdate_DoesNotOverwriteRemainQuota 锁定 Token.Update() 的字段白名单
// 不含 remain_quota。这是竞态的根因：编辑令牌（改名等）时若连带写回表单里的旧
// 余额快照，期间的并发扣费会被抹掉，造成少扣费。
func TestTokenUpdate_DoesNotOverwriteRemainQuota(t *testing.T) {
	setupTokenTestDB(t)
	require.NoError(t, DB.Create(&Token{Id: 1, UserId: 1, Key: "k-upd", Name: "old", RemainQuota: 1000}).Error)

	// 模拟管理员拿到的旧快照对象，随后余额被并发扣费改成 700。
	stale := &Token{Id: 1, UserId: 1, Key: "k-upd", Name: "old", RemainQuota: 1000}
	require.NoError(t, decreaseTokenQuota(1, 300))

	// 管理员只改名字，但对象里带着 1000 这个过期余额。
	stale.Name = "renamed"
	stale.RemainQuota = 9999 // 即便被恶意/错误填入任意值也不应落库
	require.NoError(t, stale.Update())

	var got Token
	require.NoError(t, DB.First(&got, 1).Error)
	assert.Equal(t, "renamed", got.Name, "名称应更新成功")
	assert.Equal(t, 700, got.RemainQuota, "余额必须保持扣费后的值，不被编辑覆盖")
}

func TestAdjustTokenQuotaReceiptMatchesLockedMutation(t *testing.T) {
	setupTokenTestDB(t)
	prevRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = prevRedis })
	require.NoError(t, DB.Create(&Token{Id: 1, UserId: 1, Key: "k-locked", RemainQuota: 100, UsedQuota: 77}).Error)
	const workers = 16
	type outcome struct {
		result TokenQuotaAdjustResult
		err error
	}
	out := make(chan outcome, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := AdjustTokenQuota(1, "k-locked", 3)
			out <- outcome{r, err}
		}()
	}
	wg.Wait()
	close(out)
	var receipts []TokenQuotaAdjustResult
	for o := range out {
		require.NoError(t, o.err)
		receipts = append(receipts, o.result)
	}
	require.Len(t, receipts, workers)
	sort.Slice(receipts, func(i, j int) bool { return receipts[i].Before < receipts[j].Before })
	for i, receipt := range receipts {
		assert.Equal(t, 100+i*3, receipt.Before)
		assert.Equal(t, receipt.Before+3, receipt.After)
		assert.Equal(t, 3, receipt.Delta)
	}
	var token Token
	require.NoError(t, DB.First(&token, 1).Error)
	assert.Equal(t, 100+workers*3, token.RemainQuota)
	assert.Equal(t, 77, token.UsedQuota)
}

func TestAdjustTokenQuotaRejectsStaleIdentityAndBoundOverflow(t *testing.T) {
	setupTokenTestDB(t)
	oldUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 1
	t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
	limit := TokenQuotaAdjustmentLimit()
	require.Equal(t, 1_000_000_000, limit)
	require.NoError(t, DB.Create(&Token{Id: 1, UserId: 1, Key: "k-bounded", RemainQuota: limit-1, UsedQuota: 77}).Error)
	for _, tc := range []struct{key string; delta int}{
		{"wrong-key", 1}, {"k-bounded", 2}, {"k-bounded", -limit},
		{"k-bounded", common.MaxWalletQuota+1}, {"k-bounded", -common.MaxWalletQuota-1},
	} {
		_, err := AdjustTokenQuota(1, tc.key, tc.delta)
		require.Error(t, err)
	}
	var token Token
	require.NoError(t, DB.First(&token, 1).Error)
	assert.Equal(t, limit-1, token.RemainQuota)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", 1).Update("unlimited_quota", true).Error)
	_, err := AdjustTokenQuota(1, "k-bounded", 1)
	require.Error(t, err)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", 1).Update("unlimited_quota", false).Error)
	receipt, err := AdjustTokenQuota(1, "k-bounded", 1)
	require.NoError(t, err)
	assert.Equal(t, TokenQuotaAdjustResult{Before: limit-1, After: limit, Delta: 1}, receipt)
	require.NoError(t, DB.First(&token, 1).Error)
	assert.Equal(t, limit, token.RemainQuota)
	assert.Equal(t, 77, token.UsedQuota)
}

// TestAdjustTokenQuotaDatabaseMatrixReceipt exercises the real database
// dialect selected by the isolated usage-recovery fixture. At the ceiling,
// two competing increments must produce exactly one committed receipt.
func TestAdjustTokenQuotaDatabaseMatrixReceipt(t *testing.T) {
	setupUsageReconciliationDB(t, false)
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevUnit := common.QuotaPerUnit
	dbType := common.DatabaseTypeSQLite
	if os.Getenv("USAGE_RECOVERY_PG_TEST_DSN") != "" {
		dbType = common.DatabaseTypePostgreSQL
	} else if os.Getenv("USAGE_RECOVERY_MYSQL_TEST_DSN") != "" {
		dbType = common.DatabaseTypeMySQL
	}
	common.SetDatabaseTypes(dbType, dbType)
	InitCol()
	common.QuotaPerUnit = 1
	t.Cleanup(func() {
		common.QuotaPerUnit = prevUnit
		common.SetDatabaseTypes(prevMainType, prevLogType)
		InitCol()
	})
	limit := TokenQuotaAdjustmentLimit()
	require.Equal(t, 1_000_000_000, limit)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", 1).Update("remain_quota", limit-1).Error)
	type outcome struct {
		receipt TokenQuotaAdjustResult
		err     error
	}
	start := make(chan struct{})
	out := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			receipt, err := AdjustTokenQuota(1, "token", 1)
			out <- outcome{receipt: receipt, err: err}
		}()
	}
	close(start)
	successes := 0
	for i := 0; i < 2; i++ {
		result := <-out
		if result.err == nil {
			successes++
			assert.Equal(t, TokenQuotaAdjustResult{Before: limit - 1, After: limit, Delta: 1}, result.receipt)
		} else {
			assert.Equal(t, TokenQuotaAdjustResult{}, result.receipt)
		}
	}
	require.Equal(t, 1, successes)
	var token Token
	require.NoError(t, DB.First(&token, 1).Error)
	assert.Equal(t, limit, token.RemainQuota)
	assert.Equal(t, 1000, token.UsedQuota)
}
