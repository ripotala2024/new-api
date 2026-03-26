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

// --- checkTokenQuotaInDept ---

func TestCheckTokenQuotaInDept_NoDeptLimit(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "no-limit", 0)
	err := checkTokenQuotaInDept(dept.Id, 0, 999999)
	if err != nil {
		t.Fatalf("expected no error for unlimited dept, got: %v", err)
	}
}

func TestCheckTokenQuotaInDept_WithinLimit(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "within-limit", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "existing", 3000)
	err := checkTokenQuotaInDept(dept.Id, 0, 5000)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestCheckTokenQuotaInDept_ExactLimit(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "exact-limit", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "existing", 3000)
	err := checkTokenQuotaInDept(dept.Id, 0, 7000)
	if err != nil {
		t.Fatalf("expected no error at exact limit, got: %v", err)
	}
}

func TestCheckTokenQuotaInDept_ExceedLimit(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "exceed-limit", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "existing", 3000)
	err := checkTokenQuotaInDept(dept.Id, 0, 8000)
	if err == nil {
		t.Fatal("expected error when exceeding dept limit, got nil")
	}
}

func TestCheckTokenQuotaInDept_ExcludesSelf(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "exclude-self", 10000)
	existing := seedTestTokenInDept(t, 1, dept.Id, "self", 6000)

	err := checkTokenQuotaInDept(dept.Id, existing.Id, 9000)
	if err != nil {
		t.Fatalf("expected no error when excluding self, got: %v", err)
	}
	err = checkTokenQuotaInDept(dept.Id, existing.Id, 11000)
	if err == nil {
		t.Fatal("expected error when exceeding limit even excluding self")
	}
}

// --- AddToken with dept quota check ---

func TestAddToken_DeptQuotaExceed(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "add-exceed", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "existing", 8000)

	body := map[string]interface{}{
		"name":         "new-token",
		"remain_quota": 5000,
		"expired_time": -1,
		"dept_id":      dept.Id,
		"group":        "default",
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPost, "/api/token/", body, 1)
	AddToken(ctx)

	resp := decodeAPIResponse(t, recorder)
	if resp.Success {
		t.Fatal("expected AddToken to fail when exceeding dept quota")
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

// --- UpdateToken with dept quota check ---

func TestUpdateToken_DeptQuotaExceed(t *testing.T) {
	setupDeptQuotaTestDB(t)
	dept := seedTestDept(t, 1, "update-exceed", 10000)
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
	if resp.Success {
		t.Fatal("expected UpdateToken to fail when exceeding dept quota")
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