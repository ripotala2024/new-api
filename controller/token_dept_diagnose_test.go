package controller

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func setupDiagnoseTestDB(t *testing.T) {
	t.Helper()
	db := setupTokenControllerTestDB(t)
	for _, m := range []interface{}{
		&model.TokenDept{},
		&model.User{},
		&model.Ability{},
	} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("failed to migrate: %v", err)
		}
	}
}

func seedTestUser(t *testing.T, id int, quota int) {
	t.Helper()
	user := &model.User{
		Id:       id,
		Username: "testuser" + strconv.Itoa(id),
		Quota:    quota,
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
	}
	if err := model.DB.Create(user).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
}

// --- DiagnoseTokenDept quota warnings ---

func TestDiagnoseTokenDept_NoDeptWarnings(t *testing.T) {
	setupDiagnoseTestDB(t)
	seedTestUser(t, 1, 100000)
	dept := seedTestDept(t, 1, "healthy-dept", 50000)
	seedTestTokenInDept(t, 1, dept.Id, "t1", 20000)
	seedTestTokenInDept(t, 1, dept.Id, "t2", 10000)

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token-dept/"+strconv.Itoa(dept.Id)+"/diagnose", nil, 1)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(dept.Id)}}
	DiagnoseTokenDept(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected success, got: %s", resp.Message)
	}

	var data diagnoseResponse
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("failed to unmarshal diagnose response: %v", err)
	}
	if len(data.DeptWarnings) != 0 {
		t.Fatalf("expected no dept warnings, got %d: %+v", len(data.DeptWarnings), data.DeptWarnings)
	}
	if data.HasIssues {
		t.Fatal("expected no issues")
	}
}

func TestDiagnoseTokenDept_DeptQuotaExceedsUser(t *testing.T) {
	setupDiagnoseTestDB(t)
	seedTestUser(t, 1, 30000) // user quota = 30000
	// dept quota = 50000 > user quota
	dept := seedTestDept(t, 1, "exceeds-user", 50000)
	seedTestTokenInDept(t, 1, dept.Id, "t1", 10000)

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token-dept/"+strconv.Itoa(dept.Id)+"/diagnose", nil, 1)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(dept.Id)}}
	DiagnoseTokenDept(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected success, got: %s", resp.Message)
	}

	var data diagnoseResponse
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	found := false
	for _, w := range data.DeptWarnings {
		if w.Type == "dept_quota_exceeds_user" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected dept_quota_exceeds_user warning")
	}
	if !data.HasIssues {
		t.Fatal("expected has_issues to be true")
	}
}

func TestDiagnoseTokenDept_TokenQuotaSumExceedsDept(t *testing.T) {
	setupDiagnoseTestDB(t)
	seedTestUser(t, 1, 100000)
	dept := seedTestDept(t, 1, "tokens-exceed", 10000)
	seedTestTokenInDept(t, 1, dept.Id, "t1", 6000)
	seedTestTokenInDept(t, 1, dept.Id, "t2", 7000) // sum = 13000 > 10000

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token-dept/"+strconv.Itoa(dept.Id)+"/diagnose", nil, 1)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(dept.Id)}}
	DiagnoseTokenDept(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected success, got: %s", resp.Message)
	}

	var data diagnoseResponse
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	found := false
	for _, w := range data.DeptWarnings {
		if w.Type == "token_quota_sum_exceeds_dept" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected token_quota_sum_exceeds_dept warning")
	}
	if !data.HasIssues {
		t.Fatal("expected has_issues to be true")
	}
}

// --- DiagnoseAllTokenDepts quota warnings ---

func TestDiagnoseAllTokenDepts_DeptIssues(t *testing.T) {
	setupDiagnoseTestDB(t)
	seedTestUser(t, 1, 30000)
	// dept1: quota 50000 > user 30000, tokens sum 13000 > dept limit 10000... use separate dept
	dept1 := seedTestDept(t, 1, "all-exceeds-user", 50000)
	seedTestTokenInDept(t, 1, dept1.Id, "t1", 5000)

	dept2 := seedTestDept(t, 1, "all-tokens-exceed", 10000)
	seedTestTokenInDept(t, 1, dept2.Id, "t2a", 6000)
	seedTestTokenInDept(t, 1, dept2.Id, "t2b", 7000)

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token-dept/diagnose-all", nil, 1)
	DiagnoseAllTokenDepts(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected success, got: %s", resp.Message)
	}

	type deptResult struct {
		DeptId     int      `json:"dept_id"`
		DeptName   string   `json:"dept_name"`
		DeptIssues []string `json:"dept_issues"`
		HasIssues  bool     `json:"has_issues"`
	}
	var results []deptResult
	if err := json.Unmarshal(resp.Data, &results); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}

	if len(results) < 2 {
		t.Fatalf("expected at least 2 depts, got %d", len(results))
	}

	// Check dept1 has dept_quota_exceeds_user
	var dept1Result *deptResult
	var dept2Result *deptResult
	for i := range results {
		if results[i].DeptId == dept1.Id {
			dept1Result = &results[i]
		}
		if results[i].DeptId == dept2.Id {
			dept2Result = &results[i]
		}
	}

	if dept1Result == nil {
		t.Fatal("dept1 not found in results")
	}
	if !dept1Result.HasIssues {
		t.Fatal("expected dept1 to have issues")
	}
	foundExceedsUser := false
	for _, issue := range dept1Result.DeptIssues {
		if issue == "dept_quota_exceeds_user" {
			foundExceedsUser = true
		}
	}
	if !foundExceedsUser {
		t.Fatalf("expected dept1 to have dept_quota_exceeds_user, got: %v", dept1Result.DeptIssues)
	}

	if dept2Result == nil {
		t.Fatal("dept2 not found in results")
	}
	if !dept2Result.HasIssues {
		t.Fatal("expected dept2 to have issues")
	}
	foundTokensExceed := false
	for _, issue := range dept2Result.DeptIssues {
		if issue == "token_quota_sum_exceeds_dept" {
			foundTokensExceed = true
		}
	}
	if !foundTokensExceed {
		t.Fatalf("expected dept2 to have token_quota_sum_exceeds_dept, got: %v", dept2Result.DeptIssues)
	}
}

func TestDiagnoseAllTokenDepts_NoIssues(t *testing.T) {
	setupDiagnoseTestDB(t)
	seedTestUser(t, 1, 100000)
	dept := seedTestDept(t, 1, "all-healthy", 50000)
	seedTestTokenInDept(t, 1, dept.Id, "t1", 10000)

	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/token-dept/diagnose-all", nil, 1)
	DiagnoseAllTokenDepts(ctx)

	resp := decodeAPIResponse(t, recorder)
	if !resp.Success {
		t.Fatalf("expected success, got: %s", resp.Message)
	}

	type deptResult struct {
		DeptId     int      `json:"dept_id"`
		DeptIssues []string `json:"dept_issues"`
		HasIssues  bool     `json:"has_issues"`
	}
	var results []deptResult
	if err := json.Unmarshal(resp.Data, &results); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}

	for _, r := range results {
		if r.HasIssues {
			t.Fatalf("expected no issues for dept %d, got issues: %v", r.DeptId, r.DeptIssues)
		}
	}
}