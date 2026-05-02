package service

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func truncateDeptQuotaTables(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		model.DB.Exec("DELETE FROM token_depts")
		model.DB.Exec("DELETE FROM tokens")
	})
}

func seedDeptForService(t *testing.T, userId int, name string, quotaLimit int, usedQuota int) *model.TokenDept {
	t.Helper()
	dept := &model.TokenDept{
		UserId:     userId,
		Name:       name,
		QuotaLimit: quotaLimit,
		UsedQuota:  usedQuota,
		Status:     common.TokenStatusEnabled,
	}
	require.NoError(t, dept.Insert())
	return dept
}

func seedTokenForService(t *testing.T, userId int, deptId int, name string, key string, remainQuota int) *model.Token {
	t.Helper()
	token := &model.Token{
		UserId:       userId,
		DeptId:       deptId,
		Name:         name,
		Key:          key,
		RemainQuota:  remainQuota,
		Status:       common.TokenStatusEnabled,
		CreatedTime:  common.GetTimestamp(),
		AccessedTime: common.GetTimestamp(),
		ExpiredTime:  -1,
		Group:        "default",
	}
	require.NoError(t, model.DB.Create(token).Error)
	return token
}

func makeRelayInfo(tokenId int, tokenKey string, unlimited bool, deptId int) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		TokenId:        tokenId,
		TokenKey:       tokenKey,
		TokenUnlimited: unlimited,
		TokenDeptId:    deptId,
	}
}

// --- PreConsumeTokenQuota: dept mode ---

func TestPreConsumeTokenQuota_DeptWithinLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-ok", 10000, 3000)
	token := seedTokenForService(t, 1, dept.Id, "t1", "dept-key-ok", 5000)
	ri := makeRelayInfo(token.Id, token.Key, false, dept.Id)
	err := PreConsumeTokenQuota(ri, 2000)
	assert.NoError(t, err)
}

func TestPreConsumeTokenQuota_DeptExactLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-exact", 10000, 8000)
	token := seedTokenForService(t, 1, dept.Id, "t1", "dept-key-exact", 5000)
	ri := makeRelayInfo(token.Id, token.Key, false, dept.Id)
	// used(8000) + request(2000) == limit(10000): exactly at limit, allowed (code uses strict >)
	err := PreConsumeTokenQuota(ri, 2000)
	assert.NoError(t, err)
}

func TestPreConsumeTokenQuota_DeptExceedLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-exceed", 10000, 8000)
	token := seedTokenForService(t, 1, dept.Id, "t1", "dept-key-exceed", 5000)
	ri := makeRelayInfo(token.Id, token.Key, false, dept.Id)
	err := PreConsumeTokenQuota(ri, 3000)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "token dept quota is not enough")
}

func TestPreConsumeTokenQuota_DeptNoLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-nolimit", 0, 99999)
	token := seedTokenForService(t, 1, dept.Id, "t1", "dept-key-nolimit", 100000)
	ri := makeRelayInfo(token.Id, token.Key, false, dept.Id)
	err := PreConsumeTokenQuota(ri, 50000)
	assert.NoError(t, err)
}

func TestPreConsumeTokenQuota_DeptAlreadyExhausted(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-exhausted", 10000, 10000)
	token := seedTokenForService(t, 1, dept.Id, "t1", "dept-key-exhausted", 5000)
	ri := makeRelayInfo(token.Id, token.Key, false, dept.Id)
	err := PreConsumeTokenQuota(ri, 1)
	assert.Error(t, err)
}

// --- PreConsumeTokenQuota: non-dept mode (regression) ---

func TestPreConsumeTokenQuota_NoDept_WithinQuota(t *testing.T) {
	truncateDeptQuotaTables(t)
	token := seedTokenForService(t, 1, 0, "nodept", "nodept-key-ok", 5000)
	ri := makeRelayInfo(token.Id, token.Key, false, 0)
	err := PreConsumeTokenQuota(ri, 3000)
	assert.NoError(t, err)
}

func TestPreConsumeTokenQuota_NoDept_ExceedQuota(t *testing.T) {
	truncateDeptQuotaTables(t)
	token := seedTokenForService(t, 1, 0, "nodept-exceed", "nodept-key-exceed", 2000)
	ri := makeRelayInfo(token.Id, token.Key, false, 0)
	err := PreConsumeTokenQuota(ri, 3000)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "token quota is not enough")
}

func TestPreConsumeTokenQuota_NoDept_Unlimited(t *testing.T) {
	truncateDeptQuotaTables(t)
	token := &model.Token{
		UserId: 1, DeptId: 0, Name: "nodept-unlimited", Key: "nodept-key-unlim",
		RemainQuota: 0, UnlimitedQuota: true, Status: common.TokenStatusEnabled,
		CreatedTime: common.GetTimestamp(), AccessedTime: common.GetTimestamp(),
		ExpiredTime: -1, Group: "default",
	}
	require.NoError(t, model.DB.Create(token).Error)
	ri := makeRelayInfo(token.Id, token.Key, true, 0)
	err := PreConsumeTokenQuota(ri, 99999)
	assert.NoError(t, err)
}

// --- postUpdateTokenDeptQuota ---

func TestPostUpdateTokenDeptQuota_UpdatesUsedQuota(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-post-update", 10000, 3000)
	ri := makeRelayInfo(0, "", false, dept.Id)

	postUpdateTokenDeptQuota(ri, 500)

	updated, err := model.GetTokenDeptById(dept.Id)
	require.NoError(t, err)
	assert.Equal(t, 3500, updated.UsedQuota)
}

func TestPostUpdateTokenDeptQuota_NoDept(t *testing.T) {
	// TokenDeptId == 0 时不应 panic 或报错
	ri := makeRelayInfo(0, "", false, 0)
	postUpdateTokenDeptQuota(ri, 500) // should be no-op
}

func TestPostUpdateTokenDeptQuota_ZeroQuota(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-zero", 10000, 3000)
	ri := makeRelayInfo(0, "", false, dept.Id)

	postUpdateTokenDeptQuota(ri, 0)

	updated, err := model.GetTokenDeptById(dept.Id)
	require.NoError(t, err)
	assert.Equal(t, 3000, updated.UsedQuota)
}

// --- checkTokenDeptQuota ---

func TestCheckTokenDeptQuota_WithinLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-check-ok", 10000, 3000)
	ri := makeRelayInfo(0, "", false, dept.Id)
	err := checkTokenDeptQuota(ri)
	assert.Nil(t, err)
}

func TestCheckTokenDeptQuota_ExceedLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-check-exceed", 10000, 10000)
	ri := makeRelayInfo(0, "", false, dept.Id)
	apiErr := checkTokenDeptQuota(ri)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
}

func TestCheckTokenDeptQuota_NoLimit(t *testing.T) {
	truncateDeptQuotaTables(t)
	dept := seedDeptForService(t, 1, "dept-check-nolimit", 0, 99999)
	ri := makeRelayInfo(0, "", false, dept.Id)
	err := checkTokenDeptQuota(ri)
	assert.Nil(t, err)
}

func TestCheckTokenDeptQuota_NoDept(t *testing.T) {
	ri := makeRelayInfo(0, "", false, 0)
	err := checkTokenDeptQuota(ri)
	assert.Nil(t, err)
}