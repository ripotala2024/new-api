package model

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func setupUsageReconciliationDB(t *testing.T, separateLogs bool) (*Log, *Log) {
	t.Helper()
	open := func(suffix string) *gorm.DB {
		var db *gorm.DB
		var err error
		var schemaName string
		mysqlFixture := false
		if dsn := os.Getenv("USAGE_RECOVERY_PG_TEST_DSN"); dsn != "" {
			// Only create/drop a newly generated test schema, never existing tables.
			name := "usage_recovery_" + fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(t.Name(), suffix, time.Now().UnixNano()))))[:16]
			schemaName = name
			db, err = gorm.Open(postgres.Open(dsn), &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: name + "."}})
			require.NoError(t, err)
			require.NoError(t, db.Exec(`CREATE SCHEMA "`+name+`"`).Error)
		} else if dsn := os.Getenv("USAGE_RECOVERY_MYSQL_TEST_DSN"); dsn != "" {
			prefix := "ur_" + fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(t.Name(), suffix, time.Now().UnixNano()))))[:16] + "_"
			db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: prefix}})
			mysqlFixture = true
		} else {
			db, err = gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name()+suffix)+"?mode=memory&cache=shared"), &gorm.Config{})
		}
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		if os.Getenv("USAGE_RECOVERY_PG_TEST_DSN") != "" || mysqlFixture {
			sqlDB.SetMaxOpenConns(4)
		} else {
			sqlDB.SetMaxOpenConns(1)
		}
		t.Cleanup(func() {
			if mysqlFixture {
				require.NoError(t, db.Migrator().DropTable(&SubscriptionPreConsumeRecord{}, &UserSubscription{}, &TokenDept{}, &Channel{}, &Token{}, &User{}, &UsageReconciliation{}, &Log{}))
			}
			if schemaName != "" {
				require.NoError(t, db.Exec(`DROP SCHEMA "`+schemaName+`" CASCADE`).Error)
			}
			_ = sqlDB.Close()
		})
		return db
	}
	db := open("main")
	require.NoError(t, db.AutoMigrate(&Log{}, &UsageReconciliation{}, &User{}, &Token{}, &Channel{}, &TokenDept{}, &UserSubscription{}, &SubscriptionPreConsumeRecord{}))
	logs := db
	if separateLogs {
		logs = open("logs")
		require.NoError(t, logs.AutoMigrate(&Log{}))
	}
	oldDB, oldLogs, oldRDB, oldRedis, oldBatch := DB, LOG_DB, common.RDB, common.RedisEnabled, common.BatchUpdateEnabled
	DB, LOG_DB, common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = db, logs, nil, false, false
	t.Cleanup(func() {
		DB, LOG_DB, common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = oldDB, oldLogs, oldRDB, oldRedis, oldBatch
	})
	require.NoError(t, DB.Create(&User{Id: 1, Username: "reconcile", Quota: 9000, UsedQuota: 1000, RequestCount: 1}).Error)
	require.NoError(t, DB.Create(&Token{Id: 1, UserId: 1, Key: "token", RemainQuota: 9000, UsedQuota: 1000, DeptId: 1}).Error)
	require.NoError(t, DB.Create(&Channel{Id: 1, Name: "upstream", UsedQuota: 1000}).Error)
	require.NoError(t, DB.Create(&TokenDept{Id: 1, UserId: 1, Name: "dept", UsedQuota: 1000}).Error)
	before := &Log{UserId: 1, TokenId: 1, ChannelId: 1, RequestId: "request-one", Type: LogTypeConsume,
		Quota: 1000, PromptTokens: 1000, CreatedAt: time.Now().Unix(), UsageBackfillStatus: "failed",
		Other: `{"billing_source":"wallet","admin_info":{"token_dept_id":1,"usage_backfill":{"status":"failed"}}}`}
	require.NoError(t, LOG_DB.Create(before).Error)
	after := *before
	after.Quota, after.PromptTokens, after.UsageBackfillStatus = 200, 20, "success"
	after.Other = `{"billing_source":"wallet","admin_info":{"usage_backfill":{"status":"success"}}}`
	return before, &after
}

func TestUsageReconciliationAtomicAndIdempotent(t *testing.T) {
	for _, separate := range []bool{false, true} {
		t.Run(fmt.Sprintf("separate_logs_%t", separate), func(t *testing.T) {
			before, after := setupUsageReconciliationDB(t, separate)
			receipt, duplicate, err := ApplyUsageReconciliation(before, after, 9)
			require.NoError(t, err)
			assert.False(t, duplicate)
			require.NoError(t, ProjectUsageReconciliation(receipt))
			second, duplicate, err := ApplyUsageReconciliation(before, after, 9)
			require.NoError(t, err)
			assert.True(t, duplicate)
			assert.Equal(t, receipt.Id, second.Id)
			var user User
			require.NoError(t, DB.First(&user, 1).Error)
			assert.Equal(t, 9800, user.Quota)
			assert.Equal(t, 200, user.UsedQuota)
			assert.Equal(t, 1, user.RequestCount)
			var token Token
			require.NoError(t, DB.First(&token, 1).Error)
			assert.Equal(t, 9800, token.RemainQuota)
			assert.Equal(t, 200, token.UsedQuota)
			var channel Channel
			require.NoError(t, DB.First(&channel, 1).Error)
			assert.EqualValues(t, 200, channel.UsedQuota)
			var dept TokenDept
			require.NoError(t, DB.First(&dept, 1).Error)
			assert.Equal(t, 200, dept.UsedQuota)
			var log Log
			require.NoError(t, LOG_DB.First(&log, before.Id).Error)
			assert.Equal(t, 200, log.Quota)
			assert.Equal(t, 20, log.PromptTokens)
			assert.Equal(t, "success", log.UsageBackfillStatus)
		})
	}
}

func TestUsageReconciliationConcurrentRequests(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for i := 0; i < 2; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			_, _, err := ApplyUsageReconciliation(before, after, 9)
			results <- err
		}()
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 9800, user.Quota)
	var receipts int64
	require.NoError(t, DB.Model(&UsageReconciliation{}).Count(&receipts).Error)
	assert.EqualValues(t, 1, receipts)
}

func TestUsageReconciliationRollbackAndRetry(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	after.Quota = 20000
	_, _, err := ApplyUsageReconciliation(before, after, 9)
	require.Error(t, err)
	var count int64
	require.NoError(t, DB.Model(&UsageReconciliation{}).Count(&count).Error)
	assert.Zero(t, count)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 9000, user.Quota)
	var token Token
	require.NoError(t, DB.First(&token, 1).Error)
	assert.Equal(t, 9000, token.RemainQuota)
	after.Quota = 1500
	_, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.False(t, duplicate)
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 8500, user.Quota)
	assert.Equal(t, 1500, user.UsedQuota)
}

func TestUsageReconciliationRejectsAmbiguousDepartment(t *testing.T) {
	for _, tc := range []struct {
		name, other, message string
	}{
		{"legacy log", `{"billing_source":"wallet"}`, "historical token department is unknown"},
		{"moved token", `{"billing_source":"wallet","admin_info":{"token_dept_id":1}}`, "token department changed"},
		{"previously unbound", `{"billing_source":"wallet","admin_info":{"token_dept_id":0}}`, "token department changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := setupUsageReconciliationDB(t, false)
			require.NoError(t, DB.Create(&TokenDept{Id: 2, UserId: 1, Name: "new dept", UsedQuota: 1000}).Error)
			require.NoError(t, DB.Model(&Token{}).Where("id = ?", before.TokenId).Update("dept_id", 2).Error)
			require.NoError(t, LOG_DB.Model(before).Update("other", tc.other).Error)
			before.Other = tc.other

			_, _, err := ApplyUsageReconciliation(before, after, 9)
			require.ErrorIs(t, err, ErrUsageReconciliationConflict)
			assert.ErrorContains(t, err, tc.message)
			_, err = GetUsageReconciliation(before.RequestId)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			var user User
			require.NoError(t, DB.First(&user, before.UserId).Error)
			assert.Equal(t, 9000, user.Quota)
			var depts []TokenDept
			require.NoError(t, DB.Order("id").Find(&depts).Error)
			require.Len(t, depts, 2)
			assert.Equal(t, 1000, depts[0].UsedQuota)
			assert.Equal(t, 1000, depts[1].UsedQuota)
			var entry Log
			require.NoError(t, LOG_DB.First(&entry, before.Id).Error)
			assert.Equal(t, before.Quota, entry.Quota)
		})
	}
}

func TestUsageReconciliationLogProjectionFailureDoesNotDoubleRefund(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, true)
	receipt, _, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	// Simulate an independent log-store conflict after the main DB committed money.
	require.NoError(t, LOG_DB.Model(&Log{}).Where("id = ?", before.Id).Update("quota", 777).Error)
	require.ErrorIs(t, ProjectUsageReconciliation(receipt), ErrUsageReconciliationConflict)
	require.NoError(t, LOG_DB.Model(&Log{}).Where("id = ?", before.Id).Update("quota", before.Quota).Error)
	require.NoError(t, RecordUsageLookupRecovery(context.Background(), before,
		&UpstreamUsageLookup{PromptTokens: 47, CompletionTokens: 16}))
	stored, err := GetUsageReconciliation(before.RequestId)
	require.NoError(t, err)
	require.NoError(t, ProjectUsageReconciliation(stored))
	var logged Log
	require.NoError(t, LOG_DB.First(&logged, before.Id).Error)
	assert.Equal(t, after.Quota, logged.Quota)
	assert.Contains(t, logged.Other, `"usage_lookup_recovery"`)
	assert.Contains(t, logged.Other, `"prompt_tokens":47`)
	_, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.True(t, duplicate)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 9800, user.Quota)
}

func TestUsageReconciliationSubscriptionAndZeroDelta(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	require.NoError(t, DB.Create(&UserSubscription{Id: 1, UserId: 1, PlanId: 1, AmountTotal: 10000, AmountUsed: 1000}).Error)
	require.NoError(t, DB.Create(&SubscriptionPreConsumeRecord{RequestId: before.RequestId, UserId: 1, UserSubscriptionId: 1, PreConsumed: 1000, Status: "consumed"}).Error)
	before.Other = `{"billing_source":"subscription","subscription_id":1,"admin_info":{"token_dept_id":1}}`
	require.NoError(t, LOG_DB.Model(before).Update("other", before.Other).Error)
	_, _, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	var sub UserSubscription
	require.NoError(t, DB.First(&sub, 1).Error)
	assert.EqualValues(t, 200, sub.AmountUsed)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 9000, user.Quota)
	// A second request can refresh token display even when its amount is unchanged.
	before.Id = 0
	before.RequestId = "zero-delta"
	before.Other = `{"billing_source":"wallet"}`
	require.NoError(t, LOG_DB.Create(before).Error)
	*after = *before
	after.PromptTokens = 7
	_, _, err = ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 9000, user.Quota)
}

func TestUsageReconciliationSubscriptionResetPeriodIsProtected(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	now := time.Now().Unix()
	require.NoError(t, DB.Create(&UserSubscription{Id: 1, UserId: 1, PlanId: 1, AmountTotal: 10000, AmountUsed: 1000, LastResetTime: now}).Error)
	consumed := &SubscriptionPreConsumeRecord{RequestId: before.RequestId, UserId: 1, UserSubscriptionId: 1, PreConsumed: 1000, Status: "consumed"}
	require.NoError(t, DB.Create(consumed).Error)
	require.NoError(t, DB.Model(consumed).Update("created_at", now-10).Error)
	before.Other = `{"billing_source":"subscription","subscription_id":1,"admin_info":{"token_dept_id":1}}`
	_, _, err := ApplyUsageReconciliation(before, after, 9)
	require.ErrorIs(t, err, ErrUsageReconciliationConflict)
	var sub UserSubscription
	require.NoError(t, DB.First(&sub, 1).Error)
	assert.EqualValues(t, 1000, sub.AmountUsed)
}

func TestRecentUsageBackfillFailures(t *testing.T) {
	_, _ = setupUsageReconciliationDB(t, false)
	now := time.Now().Unix()
	for i, spec := range []struct {
		age    int64
		status string
		source int64
	}{
		{10, "failed", 0}, {11, "skipped", 0}, {12, "warning", 0}, {13, "success", 0}, {80, "failed", 0}, {10, "failed", 55},
	} {
		require.NoError(t, LOG_DB.Create(&Log{RequestId: fmt.Sprint("failure-", i), Type: LogTypeConsume,
			CreatedAt: now - spec.age, UsageBackfillStatus: spec.status, SourceId: spec.source}).Error)
	}
	rows, err := GetRecentUsageBackfillFailures(now-60, now, 0, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	rows2, err := GetRecentUsageBackfillFailures(now-60, now, rows[0].Id, 100)
	require.NoError(t, err)
	require.Len(t, rows2, 3)
	for _, row := range rows2 {
		assert.Contains(t, []string{"failed", "skipped", "warning"}, row.UsageBackfillStatus)
		assert.Zero(t, row.SourceId)
	}
}

func TestRecordConsumeLogMaterializesUsageBackfillStatus(t *testing.T) {
	_, _ = setupUsageReconciliationDB(t, false)
	oldEnabled, oldExport := common.LogConsumeEnabled, common.DataExportEnabled
	common.LogConsumeEnabled, common.DataExportEnabled = true, false
	t.Cleanup(func() { common.LogConsumeEnabled, common.DataExportEnabled = oldEnabled, oldExport })
	for _, status := range []string{"failed", "success", "skipped", "not_needed", "warning"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
		c.Set(common.RequestIdKey, "written-"+status)
		other := NewLogOther()
		other.SetAdmin("usage_backfill", map[string]any{"status": status})
		RecordConsumeLog(c, 1, RecordConsumeLogParams{ChannelId: 1, TokenId: 1, PromptTokens: 10, Quota: 10, Other: other})
		var stored Log
		require.NoError(t, LOG_DB.Where("request_id = ?", "written-"+status).First(&stored).Error)
		assert.Equal(t, status, stored.UsageBackfillStatus)
	}
	rows, err := GetRecentUsageBackfillFailures(time.Now().Unix()-60, time.Now().Unix(), 0, 100)
	require.NoError(t, err)
	var matched []string
	for _, row := range rows {
		if row.RequestId == "written-failed" || row.RequestId == "written-skipped" || row.RequestId == "written-warning" {
			matched = append(matched, row.RequestId)
		}
	}
	assert.ElementsMatch(t, []string{"written-failed", "written-skipped", "written-warning"}, matched)
}

func TestUsageReconciliationRejectsInvalidIdentityAndChargeBounds(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	for _, mutate := range []func(*Log){
		func(log *Log) { log.Id++ },
		func(log *Log) { log.UserId++ },
		func(log *Log) { log.TokenId++ },
		func(log *Log) { log.ChannelId++ },
		func(log *Log) { log.SourceId = 42 },
		func(log *Log) { log.Quota = common.MaxQuota + 1 },
	} {
		candidate := *after
		mutate(&candidate)
		_, _, err := ApplyUsageReconciliation(before, &candidate, 9)
		require.Error(t, err)
	}
	_, _, err := ApplyUsageReconciliation(nil, after, 9)
	require.Error(t, err)
	var receipts int64
	require.NoError(t, DB.Model(&UsageReconciliation{}).Count(&receipts).Error)
	assert.Zero(t, receipts)
	var user User
	require.NoError(t, DB.First(&user, before.UserId).Error)
	assert.Equal(t, 9000, user.Quota)
}

// Exercise adding the new materialized status to an already populated log table.
// The fixture owns all tables; do not run this against a production DSN.
func TestUsageReconciliationLogSchemaUpgrade(t *testing.T) {
	before, _ := setupUsageReconciliationDB(t, false)
	if LOG_DB.Dialector.Name() == "postgres" {
		// GORM's DropIndex uses an unqualified index name. This fixture owns
		// a dedicated schema which is intentionally outside search_path.
		stmt := &gorm.Statement{DB: LOG_DB}
		require.NoError(t, stmt.Parse(&Log{}))
		schemaName, _, qualified := strings.Cut(stmt.Schema.Table, ".")
		require.True(t, qualified)
		require.True(t, strings.HasPrefix(schemaName, "usage_recovery_"))
		require.NoError(t, LOG_DB.Exec(fmt.Sprintf("DROP INDEX %q.%q", schemaName, "idx_logs_backfill_created")).Error)
	} else {
		require.NoError(t, LOG_DB.Migrator().DropIndex(&Log{}, "idx_logs_backfill_created"))
	}
	require.NoError(t, LOG_DB.Migrator().DropColumn(&Log{}, "UsageBackfillStatus"))
	require.False(t, LOG_DB.Migrator().HasColumn(&Log{}, "usage_backfill_status"))
	require.NoError(t, LOG_DB.AutoMigrate(&Log{}))
	require.True(t, LOG_DB.Migrator().HasColumn(&Log{}, "usage_backfill_status"))
	require.True(t, LOG_DB.Migrator().HasIndex(&Log{}, "idx_logs_backfill_created"))
	var historical Log
	require.NoError(t, LOG_DB.First(&historical, before.Id).Error)
	assert.Equal(t, before.RequestId, historical.RequestId)
	assert.Equal(t, before.Other, historical.Other)
	assert.Equal(t, before.Quota, historical.Quota)
	// Column creation must not fabricate a historical backfill result.
	assert.Empty(t, historical.UsageBackfillStatus)
}

func TestUsageReconciliationSupportsBatchUpdates(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	common.BatchUpdateEnabled = true
	_, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.False(t, duplicate)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 9800, user.Quota)
	var token Token
	require.NoError(t, DB.First(&token, 1).Error)
	assert.Equal(t, 9800, token.RemainQuota)
}

func TestUsageReconciliationRequiresReadyRedisForAdditionalCharge(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	before.Quota, after.Quota = 1000, 1200
	common.RedisEnabled = true
	common.RDB = nil
	_, _, err := ApplyUsageReconciliation(before, after, 9)
	require.ErrorIs(t, err, ErrUsageReconciliationConflict)
	var receipts int64
	require.NoError(t, DB.Model(&UsageReconciliation{}).Count(&receipts).Error)
	assert.Zero(t, receipts)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	assert.Equal(t, 9000, user.Quota)
}

func TestUsageReconciliationSupportsRedisAndBatchUpdates(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	before.Quota, after.Quota = 1000, 1200
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	oldRDB, oldRedis, oldBatch := common.RDB, common.RedisEnabled, common.BatchUpdateEnabled
	common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = client, true, true
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = oldRDB, oldRedis, oldBatch
		require.NoError(t, client.Close())
	})
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 1).Update("auth_version", 1).Error)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	require.NoError(t, populateUserCache(user))
	var token Token
	require.NoError(t, DB.First(&token, 1).Error)
	_, err := cacheInitToken(token)
	require.NoError(t, err)

	_, duplicate, err := ApplyUsageReconciliation(before, after, 9)
	require.NoError(t, err)
	assert.False(t, duplicate)
	var storedUser User
	require.NoError(t, DB.First(&storedUser, 1).Error)
	assert.Equal(t, 8800, storedUser.Quota)
	var storedToken Token
	require.NoError(t, DB.First(&storedToken, 1).Error)
	assert.Equal(t, 8800, storedToken.RemainQuota)
	cachedUser, err := cacheGetUserBase(1)
	require.NoError(t, err)
	assert.Equal(t, 8800, cachedUser.Quota)
	cachedToken, err := cacheGetTokenByKey("token")
	require.NoError(t, err)
	assert.Equal(t, 8800, cachedToken.RemainQuota)
}

func TestUsageReconciliationCompensatesRedisReservationOnRollback(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	before.Quota, after.Quota = 1000, 1200
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	oldRDB, oldRedis, oldBatch := common.RDB, common.RedisEnabled, common.BatchUpdateEnabled
	common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = client, true, true
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = oldRDB, oldRedis, oldBatch
		require.NoError(t, client.Close())
	})
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 1).Update("auth_version", 1).Error)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	require.NoError(t, populateUserCache(user))
	var token Token
	require.NoError(t, DB.First(&token, 1).Error)
	_, err := cacheInitToken(token)
	require.NoError(t, err)
	// Force a failure after the cache reservation and after user/token updates
	// would have been attempted, so the transaction must compensate the cache.
	require.NoError(t, DB.Delete(&Channel{}, 1).Error)

	_, _, err = ApplyUsageReconciliation(before, after, 9)
	require.Error(t, err)
	cachedUser, err := cacheGetUserBase(1)
	require.NoError(t, err)
	assert.Equal(t, 9000, cachedUser.Quota)
	cachedToken, err := cacheGetTokenByKey("token")
	require.NoError(t, err)
	assert.Equal(t, 9000, cachedToken.RemainQuota)
	var receipts int64
	require.NoError(t, DB.Model(&UsageReconciliation{}).Count(&receipts).Error)
	assert.Zero(t, receipts)
}

func TestUsageReconciliationKeepsDurableWalletCapWithLiveCache(t *testing.T) {
	before, after := setupUsageReconciliationDB(t, false)
	before.Quota, after.Quota = 1000, 800
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	oldRDB, oldRedis, oldBatch := common.RDB, common.RedisEnabled, common.BatchUpdateEnabled
	common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = client, true, true
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled, common.BatchUpdateEnabled = oldRDB, oldRedis, oldBatch
		require.NoError(t, client.Close())
	})
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 1).Update("quota", common.MaxWalletQuota).Error)
	var cached User
	require.NoError(t, DB.First(&cached, 1).Error)
	cached.Quota = common.MaxWalletQuota - 1000
	require.NoError(t, populateUserCache(cached))

	_, _, err := ApplyUsageReconciliation(before, after, 9)
	require.Error(t, err)
	var stored User
	require.NoError(t, DB.First(&stored, 1).Error)
	assert.Equal(t, common.MaxWalletQuota, stored.Quota)
	cachedUser, err := cacheGetUserBase(1)
	require.NoError(t, err)
	assert.Equal(t, common.MaxWalletQuota-1000, cachedUser.Quota)
	var receipts int64
	require.NoError(t, DB.Model(&UsageReconciliation{}).Count(&receipts).Error)
	assert.Zero(t, receipts)
}
