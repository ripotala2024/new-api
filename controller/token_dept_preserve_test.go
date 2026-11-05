package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/model"
)

// TestUpdateToken_PreservesDeptWhenFieldOmitted 锁定一条数据保全约束：
// 令牌编辑请求体里**没有** dept_id 时，既有的部门归属必须保持不变。
//
// 背景：UpdateToken 曾无条件执行 `cleanToken.DeptId = token.DeptId`。Go 的
// json 解码把缺失的 dept_id 解成零值 0，于是任何不带该字段的编辑请求（新版
// 令牌表单就不带）都会把令牌静默踢出部门，部门 used_quota 随之失准。
//
// 该约束与 remain_quota 的保护同源（见 model.Token.Update 注释）：表单旧快照
// 不得覆盖它根本没在编辑的字段。
func TestUpdateToken_PreservesDeptWhenFieldOmitted(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deptId   any // nil 表示请求体不带 dept_id 字段
		wantKept bool
	}{
		// 核心回归用例：字段缺失 → 保持原部门。
		{name: "omitted dept_id keeps existing dept", deptId: nil, wantKept: true},
		// 显式传 0 是「移出部门」的真实意图，必须仍然生效，
		// 否则修复会反过来让用户无法解绑。
		{name: "explicit zero clears dept", deptId: 0, wantKept: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupDeptQuotaTestDB(t)
			userId := 1
			dept := seedTestDept(t, userId, "keep-me", 0)
			token := seedTestTokenInDept(t, userId, dept.Id, "owned", 0)

			body := map[string]any{
				"id":              token.Id,
				"name":            "renamed",
				"expired_time":    -1,
				"unlimited_quota": true,
				"group":           "default",
			}
			if tc.deptId != nil {
				body["dept_id"] = tc.deptId
			}

			ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/token/", body, userId)
			UpdateToken(ctx)

			if resp := decodeAPIResponse(t, recorder); !resp.Success {
				t.Fatalf("UpdateToken failed: %s", resp.Message)
			}

			var stored model.Token
			if err := model.DB.First(&stored, token.Id).Error; err != nil {
				t.Fatalf("failed to reload token: %v", err)
			}

			want := 0
			if tc.wantKept {
				want = dept.Id
			}
			if stored.DeptId != want {
				t.Fatalf("dept binding mismatch: got dept_id=%d, want %d", stored.DeptId, want)
			}
		})
	}
}
