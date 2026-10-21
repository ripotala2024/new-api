package httpapi

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
)

// disablePublic 关掉公开页开关，模拟运维在配置页上的操作。
func (f *serverFixture) disablePublic(t *testing.T) {
	t.Helper()
	enabled := false
	_, err := f.live.Save(context.Background(),
		&config.Override{PublicEnabled: &enabled}, "test: disable public")
	require.NoError(t, err)
}

// publicReadEndpoints 是受 public.enabled 约束的公开读端点。
//
// 四个质量侧端点是**既有行为的改动**（本计划唯一一处），两个可用性端点
// 是新增。一并受约束的理由：同一个开关在两个页面上行为不一致，比两边
// 都不生效更糟。
var publicReadEndpoints = []string{
	"/api/config",
	"/api/overview",
	"/api/detail?tier=tier1&model=claude-opus-5-5",
	"/api/runs?tier=tier1&model=claude-opus-5-5",
	"/api/availability",
	"/api/availability/probes?tier=tier1&group=tier1-g1&model=claude-opus-5-5",
}

func TestPublicDisabled_BlocksPublicReadEndpoints(t *testing.T) {
	f := newServerFixture(t)
	f.disablePublic(t)

	for _, target := range publicReadEndpoints {
		t.Run(target, func(t *testing.T) {
			rec := f.do(t, "GET", target, "", false)
			// 404 而非 403：403 等于确认"这里有东西但不给你看"，
			// 而关掉公开页的意图是让它整个不存在。
			assert.Equal(t, 404, rec.Code)
		})
	}
}

func TestPublicDisabled_AdminStillSeesEverything(t *testing.T) {
	// 关掉公开页不该影响管理员——他要能登进来看、能改回去。
	f := newServerFixture(t)
	f.disablePublic(t)

	for _, target := range publicReadEndpoints {
		t.Run(target, func(t *testing.T) {
			rec := f.do(t, "GET", target, "", true)
			assert.Equal(t, 200, rec.Code)
		})
	}
}

func TestPublicDisabled_KeepsHealthzReachable(t *testing.T) {
	// **这条必须有**：k8s 探针不带 cookie。被 404 会让 Pod 被判不健康
	// 而反复重启——一个本该只影响对外展示的开关，变成了服务不可用。
	f := newServerFixture(t)
	f.disablePublic(t)

	rec := f.do(t, "GET", "/api/healthz", "", false)
	assert.Equal(t, 200, rec.Code)
}

func TestPublicDisabled_KeepsLoginReachable(t *testing.T) {
	// 否则管理员被锁在门外：公开页关了，而登录也 404，没有任何方式改回去。
	f := newServerFixture(t)
	f.disablePublic(t)

	rec := f.do(t, "GET", "/api/session", "", false)
	assert.Equal(t, 200, rec.Code)

	rec = f.do(t, "POST", "/api/login", `{"password":"`+testPassword+`"}`, false)
	assert.Equal(t, 200, rec.Code, "登录必须可达")
}

func TestPublicDisabled_AdminOnlyEndpointsUnaffected(t *testing.T) {
	// 管理员专属端点与这个开关无关，仍然只看鉴权。
	f := newServerFixture(t)
	f.disablePublic(t)

	rec := f.do(t, "GET", "/api/history", "", true)
	assert.Equal(t, 200, rec.Code)

	rec = f.do(t, "GET", "/api/history", "", false)
	assert.Equal(t, 401, rec.Code, "未登录仍是 401 而非 404")
}

func TestPublicEnabled_BehaviorUnchanged(t *testing.T) {
	// 回归：开关为 true 时（默认）行为与改动前完全一致。
	// 这条守的是"本次改动不该影响任何现有部署"。
	f := newServerFixture(t)

	for _, target := range publicReadEndpoints {
		t.Run(target, func(t *testing.T) {
			rec := f.do(t, "GET", target, "", false)
			assert.Equal(t, 200, rec.Code)
		})
	}
}
