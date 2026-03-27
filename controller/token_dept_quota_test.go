package controller

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func setupDeptQuotaTestDB(t *testing.T) {
	t.Helper()
	db := setupTokenControllerTestDB(t)
	if err := db.AutoMigrate(&model.TokenDept{}); err != nil {
		t.Fatalf("failed to migrate token_dept table: %v", err)
	}
}

func seedTestDept(t *testing.T, userId int, name string, quotaLimit int) *model.TokenDept {
	t.Helper()
	dept := &model.TokenDept{
		UserId:     userId,
		Name:       name,
		QuotaLimit: quotaLimit,
		Status:     common.TokenStatusEnabled,
	}
	if err := dept.Insert(); err != nil {
		t.Fatalf("failed to create dept: %v", err)
	}
	return dept
}

func seedTestTokenInDept(t *testing.T, userId int, deptId int, name string, remainQuota int) *model.Token {
	t.Helper()
	token := &model.Token{
		UserId:       userId,
		DeptId:       deptId,
		Name:         name,
		Key:          "depttest-" + name,
		RemainQuota:  remainQuota,
		Status:       common.TokenStatusEnabled,
		CreatedTime:  common.GetTimestamp(),
		AccessedTime: common.GetTimestamp(),
		ExpiredTime:  -1,
		Group:        "default",
	}
	if err := model.DB.Create(token).Error; err != nil {
		t.Fatalf("failed to create token: %v", err)
	}
	return token
}

// --- AddToken without dept quota pre-validation ---

// TestAddToken_NoDeptQuotaPreValidation verifies that adding a token exceeding dept quota
// is now allowed (pre-validation removed, runtime enforcement handles it).
func TestAddToken_NoDeptQuotaPreValidation(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "no-precheck", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "existing", 8000)

	body := map[string]interface{}{
		"name":         "exceed-token",
		"remain_quota": 5000,
		"expired_time": -1,
		"dept_id":      dept.Id,
		"group":        "default",
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/", body, 1)
	AddToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected AddToken to succeed without pre-validation, got: %s", resp.Message)
	}
}

func TestAddToken_DeptQuotaWithinLimit(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "add-ok", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "existing", 3000)

	body := map[string]interface{}{
		"name":         "new-token-ok",
		"remain_quota": 5000,
		"expired_time": -1,
		"dept_id":      dept.Id,
		"group":        "default",
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/", body, 1)
	AddToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected AddToken to succeed, got: %s", resp.Message)
	}
}

// --- UpdateToken without dept quota pre-validation ---

// TestUpdateToken_NoDeptQuotaPreValidation verifies that updating a token to exceed dept quota
// is now allowed (pre-validation removed).
func TestUpdateToken_NoDeptQuotaPreValidation(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "no-precheck-update", 10000)
	token := seedTestTokenInDept(t, 1, dept.Id, "to-update", 3000)
	seedTestTokenInDept(t, 1, dept.Id, "other", 6000)

	body := map[string]interface{}{
		"id":           token.Id,
		"name":         "to-update",
		"remain_quota": 5000,
		"expired_time": -1,
		"dept_id":      dept.Id,
		"group":        "default",
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/token/", body, 1)
	UpdateToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected UpdateToken to succeed without pre-validation, got: %s", resp.Message)
	}
}

func TestUpdateToken_DeptQuotaWithinLimit(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "update-ok", 10000)
	token := seedTestTokenInDept(t, 1, dept.Id, "to-update-ok", 3000)
	seedTestTokenInDept(t, 1, dept.Id, "other-ok", 4000)

	body := map[string]interface{}{
		"id":           token.Id,
		"name":         "to-update-ok",
		"remain_quota": 5000,
		"expired_time": -1,
		"dept_id":      dept.Id,
		"group":        "default",
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/token/", body, 1)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(token.Id)}}
	UpdateToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected UpdateToken to succeed, got: %s", resp.Message)
	}
}
