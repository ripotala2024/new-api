package controller

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/model"
)

// seedUsedQuotaToken creates a token in a dept carrying a used_quota, which is what
// a dept's used_quota aggregates.
func seedUsedQuotaToken(t *testing.T, userId, deptId int, name string, usedQuota int) *model.Token {
	t.Helper()
	token := seedTestTokenInDept(t, userId, deptId, name, 0)
	if err := model.DB.Model(token).Update("used_quota", usedQuota).Error; err != nil {
		t.Fatalf("failed to set used_quota: %v", err)
	}
	return token
}

func deptUsedQuota(t *testing.T, deptId int) int {
	t.Helper()
	dept, err := model.GetTokenDeptById(deptId)
	if err != nil {
		t.Fatalf("failed to reload dept %d: %v", deptId, err)
	}
	return dept.UsedQuota
}

func assignTokensToDept(t *testing.T, userId, deptId int, tokenIds []int) {
	t.Helper()
	body := map[string]interface{}{"token_ids": tokenIds}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/token-dept/", body, userId)
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(deptId)}}
	UpdateTokenDeptTokens(ctx)

	if resp := decodeAPIResponse(t, recorder); !resp.Success {
		t.Fatalf("UpdateTokenDeptTokens failed: %s", resp.Message)
	}
}

// TestUpdateTokenDeptTokens_RecalcsSourceDeptUsedQuota pins the fix for the
// cross-dept reassignment leak: pulling a token out of dept A into dept B must
// drop A's used_quota, not just recompute B's. Before the fix A kept counting the
// moved token's usage for the rest of the process lifetime (only a restart's
// RecalcAllTokenDeptUsedQuotas healed it), permanently over-reserving A's budget.
func TestUpdateTokenDeptTokens_RecalcsSourceDeptUsedQuota(t *testing.T) {
	setupDeptQuotaTestDB(t)

	source := seedTestDept(t, 1, "source-dept", 100000)
	target := seedTestDept(t, 1, "target-dept", 100000)

	moved := seedUsedQuotaToken(t, 1, source.Id, "moved-token", 3000)
	stayed := seedUsedQuotaToken(t, 1, source.Id, "stayed-token", 1500)

	// Establish the pre-move baseline through the same recalc the API uses.
	if err := model.RecalcTokenDeptUsedQuota(source.Id); err != nil {
		t.Fatalf("baseline recalc failed: %v", err)
	}
	if got := deptUsedQuota(t, source.Id); got != 4500 {
		t.Fatalf("baseline source used_quota = %d, want 4500", got)
	}

	// Pull `moved` from the source dept into the target dept.
	assignTokensToDept(t, 1, target.Id, []int{moved.Id})

	if got := deptUsedQuota(t, target.Id); got != 3000 {
		t.Errorf("target dept used_quota = %d, want 3000 (the moved token)", got)
	}
	// The regression: this stayed at 4500 before the fix.
	if got := deptUsedQuota(t, source.Id); got != 1500 {
		t.Errorf("source dept used_quota = %d, want 1500 (only the token left behind)", got)
	}

	// The moved token really belongs to the target dept now.
	var movedAfter model.Token
	if err := model.DB.First(&movedAfter, moved.Id).Error; err != nil {
		t.Fatalf("failed to reload moved token: %v", err)
	}
	if movedAfter.DeptId != target.Id {
		t.Errorf("moved token dept_id = %d, want %d", movedAfter.DeptId, target.Id)
	}

	var stayedAfter model.Token
	if err := model.DB.First(&stayedAfter, stayed.Id).Error; err != nil {
		t.Fatalf("failed to reload stayed token: %v", err)
	}
	if stayedAfter.DeptId != source.Id {
		t.Errorf("stayed token dept_id = %d, want %d", stayedAfter.DeptId, source.Id)
	}
}

// TestUpdateTokenDeptTokens_UnlinkRecalcsOwnDept covers the plain case the original
// code did handle: clearing a dept's membership zeroes its used_quota.
func TestUpdateTokenDeptTokens_UnlinkRecalcsOwnDept(t *testing.T) {
	setupDeptQuotaTestDB(t)

	dept := seedTestDept(t, 1, "to-clear", 100000)
	seedUsedQuotaToken(t, 1, dept.Id, "only-token", 2200)
	if err := model.RecalcTokenDeptUsedQuota(dept.Id); err != nil {
		t.Fatalf("baseline recalc failed: %v", err)
	}

	assignTokensToDept(t, 1, dept.Id, []int{})

	if got := deptUsedQuota(t, dept.Id); got != 0 {
		t.Errorf("dept used_quota = %d, want 0 after clearing membership", got)
	}
}

// TestGetDeptIdsOfTokens_ScopesToUser guards the helper's ownership filter: one
// user must not be able to trigger recalcs of another user's depts.
func TestGetDeptIdsOfTokens_ScopesToUser(t *testing.T) {
	setupDeptQuotaTestDB(t)

	mine := seedTestDept(t, 1, "mine", 1000)
	theirs := seedTestDept(t, 2, "theirs", 1000)
	myToken := seedUsedQuotaToken(t, 1, mine.Id, "my-token", 10)
	theirToken := seedUsedQuotaToken(t, 2, theirs.Id, "their-token", 10)
	unassigned := seedUsedQuotaToken(t, 1, 0, "unassigned", 10)

	got, err := model.GetDeptIdsOfTokens([]int{myToken.Id, theirToken.Id, unassigned.Id}, 1)
	if err != nil {
		t.Fatalf("GetDeptIdsOfTokens failed: %v", err)
	}
	if len(got) != 1 || got[0] != mine.Id {
		t.Errorf("GetDeptIdsOfTokens = %v, want exactly [%d]: other users' depts and dept_id=0 must be excluded", got, mine.Id)
	}
}
