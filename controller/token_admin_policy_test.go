package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
	_ = i18n.Init()
}

// makeCtxWithRole returns a gin context with role set, ready to call applyAdminTokenPolicy.
func makeCtxWithRole(role int) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("role", role)
	c.Request = httptest.NewRequest("POST", "/api/token/", nil)
	return c, w
}

// 1. 普通用户 → 三字段被静默清零，不报错。
func TestApplyAdminTokenPolicy_CommonUserSilenced(t *testing.T) {
	c, w := makeCtxWithRole(common.RoleCommonUser)
	tok := &model.Token{
		RPMLimit:            999,
		ChannelRouteEnabled: true,
		ChannelRouteId:      42,
	}
	if !applyAdminTokenPolicy(c, tok) {
		t.Fatalf("expected ok=true for common user")
	}
	if w.Code != 200 && w.Code != 0 {
		t.Fatalf("expected no response written, got status=%d body=%s", w.Code, w.Body.String())
	}
	if tok.RPMLimit != 0 || tok.ChannelRouteEnabled || tok.ChannelRouteId != 0 {
		t.Fatalf("admin-only fields not cleared: %+v", tok)
	}
}

// 2. 管理员 + 合法字段 → 原样保留。
func TestApplyAdminTokenPolicy_AdminPassthrough(t *testing.T) {
	c, w := makeCtxWithRole(common.RoleAdminUser)
	tok := &model.Token{
		RPMLimit:            120,
		ChannelRouteEnabled: true,
		ChannelRouteId:      7,
	}
	if !applyAdminTokenPolicy(c, tok) {
		t.Fatalf("expected ok=true; body=%s", w.Body.String())
	}
	if tok.RPMLimit != 120 || !tok.ChannelRouteEnabled || tok.ChannelRouteId != 7 {
		t.Fatalf("admin fields mutated: %+v", tok)
	}
}

// 3. 管理员 + RPMLimit 负数 → 归零，仍通过。
func TestApplyAdminTokenPolicy_NegativeRPMNormalized(t *testing.T) {
	c, _ := makeCtxWithRole(common.RoleAdminUser)
	tok := &model.Token{RPMLimit: -10}
	if !applyAdminTokenPolicy(c, tok) {
		t.Fatalf("expected ok=true")
	}
	if tok.RPMLimit != 0 {
		t.Fatalf("expected RPMLimit normalized to 0, got %d", tok.RPMLimit)
	}
}

// 4. 管理员 + ChannelRouteEnabled=true 且 ChannelRouteId<=0 → 写错误响应并返回 false。
//    项目内 ApiErrorI18n 风格：HTTP 200 + body{"success":false,"message":...}。
func TestApplyAdminTokenPolicy_RouteEnabledRequiresId(t *testing.T) {
	for _, id := range []int{0, -3} {
		c, w := makeCtxWithRole(common.RoleAdminUser)
		tok := &model.Token{ChannelRouteEnabled: true, ChannelRouteId: id}
		if applyAdminTokenPolicy(c, tok) {
			t.Fatalf("id=%d: expected ok=false (validation)", id)
		}
		body := w.Body.String()
		if !strings.Contains(body, "\"success\":false") {
			t.Fatalf("id=%d: expected success=false in body, got: %s", id, body)
		}
	}
}

// 5. 管理员 + ChannelRouteEnabled=false → ChannelRouteId 任意值都通过（仅在启用时强制）。
func TestApplyAdminTokenPolicy_DisabledRouteSkipsIdCheck(t *testing.T) {
	c, _ := makeCtxWithRole(common.RoleAdminUser)
	tok := &model.Token{ChannelRouteEnabled: false, ChannelRouteId: 0}
	if !applyAdminTokenPolicy(c, tok) {
		t.Fatalf("expected ok=true when route disabled")
	}
}

// 6. RoleRootUser 也被视为管理员（>= RoleAdminUser）。
func TestApplyAdminTokenPolicy_RootUserKeepsFields(t *testing.T) {
	c, _ := makeCtxWithRole(common.RoleRootUser)
	tok := &model.Token{RPMLimit: 60, ChannelRouteEnabled: true, ChannelRouteId: 9}
	if !applyAdminTokenPolicy(c, tok) {
		t.Fatalf("expected ok=true for root user")
	}
	if tok.RPMLimit != 60 || !tok.ChannelRouteEnabled || tok.ChannelRouteId != 9 {
		t.Fatalf("root fields mutated: %+v", tok)
	}
}
