package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/model"
)

// TestUpdateTokenAdmin_PreservesDeptWhenFieldOmitted 把 TestUpdateToken_PreservesDeptWhenFieldOmitted
// 的数据保全约束延伸到管理员路径（PUT /api/token/all）。
//
// 为什么单独覆盖：两条路径各自解析请求体并各自决定 DeptId，修 UpdateToken 时
// 很容易漏掉 UpdateTokenAdmin。漏掉的后果与原 bug 同形且同样难查——管理员在
// 后台只改一个备注，令牌就被静默踢出部门，部门 used_quota 随之失准。
//
// 另一处易错点：dept_id 的 json tag 挂在外层 tokenRequest 的指针字段上，
// 它**遮蔽**了内嵌 model.Token 的同名字段，内嵌值恒为 0。所以判定必须走
// resolveDeptId(current)，不能直读 request.Token.DeptId。
func TestUpdateTokenAdmin_PreservesDeptWhenFieldOmitted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		deptId any // nil 表示请求体不带 dept_id 字段
		// wantDept: -1 表示「保持原部门」，其余为期望的字面 dept_id
		wantDept int
	}{
		// 核心回归用例：字段缺失 → 保持原部门。
		{name: "omitted dept_id keeps existing dept", deptId: nil, wantDept: -1},
		// 显式 0 是「移出部门」的真实意图，必须仍然生效。
		{name: "explicit zero clears dept", deptId: 0, wantDept: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupDeptQuotaTestDB(t)
			const ownerId = 2
			const adminId = 1
			dept := seedTestDept(t, ownerId, "admin-keep-me", 0)
			token := seedTestTokenInDept(t, ownerId, dept.Id, "owned-by-other", 0)

			body := map[string]any{
				"id":              token.Id,
				"name":            "renamed-by-admin",
				"expired_time":    -1,
				"unlimited_quota": true,
				"group":           "default",
			}
			if tc.deptId != nil {
				body["dept_id"] = tc.deptId
			}

			ctx, recorder := newAdminContext(t, http.MethodPut, "/api/token/all", body, adminId)
			UpdateTokenAdmin(ctx)

			if resp := decodeAPIResponse(t, recorder); !resp.Success {
				t.Fatalf("UpdateTokenAdmin failed: %s", resp.Message)
			}

			var stored model.Token
			if err := model.DB.First(&stored, token.Id).Error; err != nil {
				t.Fatalf("failed to reload token: %v", err)
			}

			want := tc.wantDept
			if want == -1 {
				want = dept.Id
			}
			if stored.DeptId != want {
				t.Fatalf("dept binding mismatch: got dept_id=%d, want %d", stored.DeptId, want)
			}
			// 管理员改备注不得顺手改写归属用户。
			if stored.UserId != ownerId {
				t.Fatalf("token owner changed: got user_id=%d, want %d", stored.UserId, ownerId)
			}
		})
	}
}

// TestUpdateTokenAdmin_ReassignsDeptWhenProvided 锁定正向改派：管理员显式传入
// 一个新 dept_id 时必须真正生效，否则「保留」的修复会反过来让改派失效。
func TestUpdateTokenAdmin_ReassignsDeptWhenProvided(t *testing.T) {
	setupDeptQuotaTestDB(t)
	const ownerId = 2
	const adminId = 1
	from := seedTestDept(t, ownerId, "from-dept", 0)
	to := seedTestDept(t, ownerId, "to-dept", 0)
	token := seedTestTokenInDept(t, ownerId, from.Id, "moving", 0)

	body := map[string]any{
		"id":              token.Id,
		"name":            "moving",
		"expired_time":    -1,
		"unlimited_quota": true,
		"group":           "default",
		"dept_id":         to.Id,
	}

	ctx, recorder := newAdminContext(t, http.MethodPut, "/api/token/all", body, adminId)
	UpdateTokenAdmin(ctx)

	if resp := decodeAPIResponse(t, recorder); !resp.Success {
		t.Fatalf("UpdateTokenAdmin failed: %s", resp.Message)
	}

	var stored model.Token
	if err := model.DB.First(&stored, token.Id).Error; err != nil {
		t.Fatalf("failed to reload token: %v", err)
	}
	if stored.DeptId != to.Id {
		t.Fatalf("reassign did not take effect: got dept_id=%d, want %d", stored.DeptId, to.Id)
	}
}
