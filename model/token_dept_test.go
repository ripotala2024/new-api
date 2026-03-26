package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func truncateTokenDeptTables(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		DB.Exec("DELETE FROM token_depts")
		DB.Exec("DELETE FROM tokens")
	})
}

func seedTokenDept(t *testing.T, userId int, name string, quotaLimit int) *TokenDept {
	t.Helper()
	dept := &TokenDept{
		UserId:     userId,
		Name:       name,
		QuotaLimit: quotaLimit,
		Status:     common.TokenStatusEnabled,
	}
	require.NoError(t, dept.Insert())
	return dept
}

func seedTokenInDept(t *testing.T, userId int, deptId int, name string, remainQuota int) *Token {
	t.Helper()
	token := &Token{
		UserId:      userId,
		DeptId:      deptId,
		Name:        name,
		Key:         "test-key-" + name,
		RemainQuota: remainQuota,
		Status:      common.TokenStatusEnabled,
		CreatedTime: common.GetTimestamp(),
	}
	require.NoError(t, DB.Create(token).Error)
	return token
}

// --- GetTokensRemainQuotaSumByDeptId ---

func TestGetTokensRemainQuotaSumByDeptId_Empty(t *testing.T) {
	truncateTokenDeptTables(t)

	dept := seedTokenDept(t, 1, "empty-dept", 10000)
	sum, err := GetTokensRemainQuotaSumByDeptId(dept.Id, 0)
	require.NoError(t, err)
	assert.Equal(t, 0, sum)
}

func TestGetTokensRemainQuotaSumByDeptId_SumsCorrectly(t *testing.T) {
	truncateTokenDeptTables(t)

	dept := seedTokenDept(t, 1, "sum-dept", 10000)
	seedTokenInDept(t, 1, dept.Id, "t1", 3000)
	seedTokenInDept(t, 1, dept.Id, "t2", 5000)

	sum, err := GetTokensRemainQuotaSumByDeptId(dept.Id, 0)
	require.NoError(t, err)
	assert.Equal(t, 8000, sum)
}

func TestGetTokensRemainQuotaSumByDeptId_ExcludesToken(t *testing.T) {
	truncateTokenDeptTables(t)

	dept := seedTokenDept(t, 1, "exclude-dept", 10000)
	t1 := seedTokenInDept(t, 1, dept.Id, "t1", 3000)
	seedTokenInDept(t, 1, dept.Id, "t2", 5000)

	sum, err := GetTokensRemainQuotaSumByDeptId(dept.Id, t1.Id)
	require.NoError(t, err)
	assert.Equal(t, 5000, sum)
}

func TestGetTokensRemainQuotaSumByDeptId_IgnoresOtherDepts(t *testing.T) {
	truncateTokenDeptTables(t)

	dept1 := seedTokenDept(t, 1, "dept1", 10000)
	dept2 := seedTokenDept(t, 1, "dept2", 10000)
	seedTokenInDept(t, 1, dept1.Id, "t1", 3000)
	seedTokenInDept(t, 1, dept2.Id, "t2", 7000)

	sum, err := GetTokensRemainQuotaSumByDeptId(dept1.Id, 0)
	require.NoError(t, err)
	assert.Equal(t, 3000, sum)
}

// --- UpdateTokenDeptUsedQuota ---

func TestUpdateTokenDeptUsedQuota(t *testing.T) {
	truncateTokenDeptTables(t)

	dept := seedTokenDept(t, 1, "used-dept", 10000)
	require.NoError(t, UpdateTokenDeptUsedQuota(dept.Id, 500))

	reloaded, err := GetTokenDeptById(dept.Id)
	require.NoError(t, err)
	assert.Equal(t, 500, reloaded.UsedQuota)

	require.NoError(t, UpdateTokenDeptUsedQuota(dept.Id, 300))
	reloaded, err = GetTokenDeptById(dept.Id)
	require.NoError(t, err)
	assert.Equal(t, 800, reloaded.UsedQuota)
}

// --- RecalcTokenDeptUsedQuota ---

func TestRecalcTokenDeptUsedQuota(t *testing.T) {
	truncateTokenDeptTables(t)

	dept := seedTokenDept(t, 1, "recalc-dept", 10000)
	t1 := seedTokenInDept(t, 1, dept.Id, "t1", 5000)
	t2 := seedTokenInDept(t, 1, dept.Id, "t2", 3000)

	// Simulate used_quota on tokens
	DB.Model(&Token{}).Where("id = ?", t1.Id).Update("used_quota", 1000)
	DB.Model(&Token{}).Where("id = ?", t2.Id).Update("used_quota", 2000)

	require.NoError(t, RecalcTokenDeptUsedQuota(dept.Id))

	reloaded, err := GetTokenDeptById(dept.Id)
	require.NoError(t, err)
	assert.Equal(t, 3000, reloaded.UsedQuota)
}
