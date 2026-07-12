package station

import (
	"database/sql"
	"net/http"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/stationstore"
)

func TestFeature_Identity(t *testing.T) {
	f := NewFeature()
	assert.Equal(t, "station", f.ID())
	assert.Equal(t, "数据源站点", f.Title())
	assert.NotEmpty(t, f.Migrations()) // 复用 stationstore.Migrations
}

// recordRouter 记录注册的路由，用于测试 Mount 的降级行为。
type recordRouter struct {
	routes []string
}

func (r *recordRouter) Handle(method, pattern string, _ http.HandlerFunc) {
	r.routes = append(r.routes, method+" "+pattern)
}

// hasRoute 检查特定路由是否被注册。
func (r *recordRouter) hasRoute(method, pattern string) bool {
	target := method + " " + pattern
	for _, route := range r.routes {
		if route == target {
			return true
		}
	}
	return false
}

// TestFeature_Mount_LocalDBNil 测试 LocalDB 返回 nil 时的降级：仅注册读路由，不注册写路由。
func TestFeature_Mount_LocalDBNil(t *testing.T) {
	f := NewFeature()
	rr := &recordRouter{}
	deps := shell.Deps{
		Stations: station.New(nil, ""),
		LocalDB:  func(ns string) *sql.DB { return nil }, // 模拟 LocalDB 不可用
	}
	f.Mount(rr, deps)

	// 降级时只注册两条路由
	assert.True(t, rr.hasRoute(http.MethodGet, "/api/stations"), "GET /api/stations (503) should be registered")
	assert.True(t, rr.hasRoute(http.MethodGet, "/"), "GET / (UI) should be registered")

	// 写操作路由不应被注册
	assert.False(t, rr.hasRoute(http.MethodPost, "/api/stations"), "POST /api/stations should NOT be registered")
	assert.False(t, rr.hasRoute(http.MethodDelete, "/api/stations"), "DELETE /api/stations should NOT be registered")
	assert.False(t, rr.hasRoute(http.MethodPost, "/api/test"), "POST /api/test should NOT be registered")
}

// TestFeature_Mount_SecretKeyTooShort 测试 OPS_SECRET_KEY 过短（<32字节）时的降级。
func TestFeature_Mount_SecretKeyTooShort(t *testing.T) {
	f := NewFeature()
	rr := &recordRouter{}

	// 设置短密钥（<32字节）
	t.Setenv("OPS_SECRET_KEY", "short")

	// 创建内存数据库并应用迁移
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range stationstore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}

	deps := shell.Deps{
		Stations: station.New(nil, ""),
		LocalDB:  func(ns string) *sql.DB { return db },
	}
	f.Mount(rr, deps)

	// stationstore.New 因密钥过短而失败，应该降级
	assert.True(t, rr.hasRoute(http.MethodGet, "/api/stations"), "GET /api/stations should be registered")
	assert.True(t, rr.hasRoute(http.MethodGet, "/"), "GET / should be registered")
	assert.False(t, rr.hasRoute(http.MethodPost, "/api/stations"), "POST /api/stations should NOT be registered")
	assert.False(t, rr.hasRoute(http.MethodDelete, "/api/stations"), "DELETE /api/stations should NOT be registered")
	assert.False(t, rr.hasRoute(http.MethodPost, "/api/test"), "POST /api/test should NOT be registered")
}

// TestFeature_Mount_Normal 测试正常情况：LocalDB + OPS_SECRET_KEY 有效时，注册全部5条路由。
func TestFeature_Mount_Normal(t *testing.T) {
	f := NewFeature()
	rr := &recordRouter{}

	// 设置足够长的密钥（32字节）
	t.Setenv("OPS_SECRET_KEY", "0123456789abcdef0123456789abcdef")

	// 创建内存数据库并应用迁移
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range stationstore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}

	deps := shell.Deps{
		Stations: station.New(nil, ""),
		LocalDB:  func(ns string) *sql.DB { return db },
	}
	f.Mount(rr, deps)

	// 正常路由：所有8条都应该被注册
	assert.True(t, rr.hasRoute(http.MethodGet, "/api/stations"), "GET /api/stations should be registered")
	assert.True(t, rr.hasRoute(http.MethodPost, "/api/stations"), "POST /api/stations should be registered")
	assert.True(t, rr.hasRoute(http.MethodDelete, "/api/stations"), "DELETE /api/stations should be registered")
	assert.True(t, rr.hasRoute(http.MethodPost, "/api/test"), "POST /api/test should be registered")
	assert.True(t, rr.hasRoute(http.MethodGet, "/api/sql-exec"), "GET /api/sql-exec should be registered")
	assert.True(t, rr.hasRoute(http.MethodPost, "/api/sql-exec"), "POST /api/sql-exec should be registered")
	assert.True(t, rr.hasRoute(http.MethodPost, "/api/sql-exec/whitelist"), "POST /api/sql-exec/whitelist should be registered")
	assert.True(t, rr.hasRoute(http.MethodGet, "/"), "GET / should be registered")
	assert.Equal(t, 8, len(rr.routes), "should register exactly 8 routes")
}
