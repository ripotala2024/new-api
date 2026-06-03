package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
)

func makeTestCfg(mainURL string, cacheTTL int) *config.Config {
	return &config.Config{
		MainStationURL:          mainURL,
		MainStationAuthEndpoint: "/api/user/self",
		AuthCacheTTLSec:         cacheTTL,
	}
}

func makeRouter(cfg *config.Config) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(MainStationAuth(cfg))
	r.GET("/test", func(c *gin.Context) {
		c.JSON(200, gin.H{"id": c.GetInt("id"), "username": c.GetString("username")})
	})
	return r
}

func mockMainStation(handler http.HandlerFunc) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(handler))
}

// 用例 1: 主站 200 + role=10 + 有 cache → cache hit 跳过 HTTP
func TestMainStationAuth_CacheHit(t *testing.T) {
	called := 0
	ms := mockMainStation(func(w http.ResponseWriter, r *http.Request) {
		called++
	})
	defer ms.Close()

	cfg := makeTestCfg(ms.URL, 60)

	// 预热 cache
	key := generateCacheKey("tok", "42", "")
	authCache.Store(key, cacheEntry{
		User:     UserInfo{ID: 42, Username: "admin", Role: 10},
		ExpireAt: time.Now().Add(60 * time.Second),
	})
	defer authCache.Delete(key)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("New-Api-User", "42")
	makeRouter(cfg).ServeHTTP(w, req)

	assert.Equal(t, 200, w.Code)
	assert.Equal(t, 0, called, "should not call main station on cache hit")
}

// 用例 2: 主站 200 + role=10 + 无 cache → HTTP 一次 + 写 cache + c.Next()
func TestMainStationAuth_CacheMiss_Success(t *testing.T) {
	called := 0
	ms := mockMainStation(func(w http.ResponseWriter, r *http.Request) {
		called++
		assert.Equal(t, "Bearer mytoken", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"data":    map[string]interface{}{"id": 99, "username": "admin", "role": 10},
		})
	})
	defer ms.Close()

	cfg := makeTestCfg(ms.URL, 0) // TTL=0 关闭 cache

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer mytoken")
	makeRouter(cfg).ServeHTTP(w, req)

	assert.Equal(t, 200, w.Code)
	assert.Equal(t, 1, called)
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, float64(99), resp["id"])
}

// 用例 3: 主站 200 + role=1（普通用户）→ 403 envelope
func TestMainStationAuth_RoleForbidden(t *testing.T) {
	ms := mockMainStation(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"data":    map[string]interface{}{"id": 1, "username": "user", "role": 1},
		})
	})
	defer ms.Close()

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer user-token")
	makeRouter(makeTestCfg(ms.URL, 0)).ServeHTTP(w, req)

	assert.Equal(t, 403, w.Code)
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "role_forbidden", resp["code"])
}

// 用例 4: 主站 401 → 401 envelope + 不写 cache
func TestMainStationAuth_Unauthorized(t *testing.T) {
	ms := mockMainStation(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "message": "token invalid"})
	})
	defer ms.Close()

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer bad-token")
	makeRouter(makeTestCfg(ms.URL, 0)).ServeHTTP(w, req)

	assert.Equal(t, 401, w.Code)
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "unauthorized", resp["code"])
}

// 用例 5: 主站 5xx / timeout → 502 envelope
func TestMainStationAuth_MainStationDown(t *testing.T) {
	ms := mockMainStation(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
	})
	defer ms.Close()

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer token")
	makeRouter(makeTestCfg(ms.URL, 0)).ServeHTTP(w, req)

	assert.Equal(t, 502, w.Code)
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "main_station_unreachable", resp["code"])
}

// 用例 6: 缺失 Authorization 与 cookie → 401 envelope
func TestMainStationAuth_MissingCredentials(t *testing.T) {
	ms := mockMainStation(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": false, "message": "missing credentials"})
	})
	defer ms.Close()

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/test", nil)
	// 无 Authorization header、无 Cookie
	makeRouter(makeTestCfg(ms.URL, 0)).ServeHTTP(w, req)

	assert.Equal(t, 401, w.Code)
}
