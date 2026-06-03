package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
)

// UserInfo 主站用户信息
type UserInfo struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Role     int    `json:"role"`
}

// cacheEntry auth cache 项
type cacheEntry struct {
	User     UserInfo
	ExpireAt time.Time
}

// authCache 全局 cache 实例
var (
	authCache     sync.Map
	cleanerOnce   sync.Once
	cleanerTicker *time.Ticker
)

// MainStationAuth 主站鉴权 middleware
// 落地路径：D2.1 复用主站 admin 登录；不引入二套登录系统；缓存防雪崩 60s
func MainStationAuth(cfg *config.Config) gin.HandlerFunc {
	// 启动后台清理 goroutine（仅一次）
	if cfg.AuthCacheTTLSec > 0 {
		cleanerOnce.Do(func() {
			cleanerTicker = time.NewTicker(30 * time.Second)
			go cleanAuthCache(cleanerTicker)
		})
	}

	return func(c *gin.Context) {
		// Step 1: 提取凭据
		token := c.GetHeader("Authorization")
		if token != "" {
			// 去掉 "Bearer " 前缀
			if len(token) > 7 && token[:7] == "Bearer " {
				token = token[7:]
			}
		}
		userIDHeader := c.GetHeader("New-Api-User")
		cookie := c.GetHeader("Cookie")

		// 生成 cache key（hash 凭据）
		cacheKey := generateCacheKey(token, userIDHeader, cookie)

		// Step 2: cache 命中检查
		if cfg.AuthCacheTTLSec > 0 {
			if cached, ok := authCache.Load(cacheKey); ok {
				entry := cached.(cacheEntry)
				if time.Now().Before(entry.ExpireAt) {
					// cache hit
					c.Set("id", entry.User.ID)
					c.Set("username", entry.User.Username)
					c.Set("role", entry.User.Role)
					c.Next()
					return
				}
				// 过期则删除
				authCache.Delete(cacheKey)
			}
		}

		// Step 3: cache 穿透，调主站 /api/user/self
		user, errCode, errMsg := callMainStationAuth(cfg, token, userIDHeader, cookie)
		if errCode != "" {
			c.JSON(resolveHTTPStatus(errCode), gin.H{
				"success": false,
				"code":    errCode,
				"message": errMsg,
			})
			c.Abort()
			return
		}

		// Step 4: role 校验（admin role >= 10）
		if user.Role < 10 {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "role_forbidden",
				"message": "admin role required",
			})
			c.Abort()
			return
		}

		// Step 5: 写 cache + 设置 context
		if cfg.AuthCacheTTLSec > 0 {
			authCache.Store(cacheKey, cacheEntry{
				User:     user,
				ExpireAt: time.Now().Add(time.Duration(cfg.AuthCacheTTLSec) * time.Second),
			})
		}

		c.Set("id", user.ID)
		c.Set("username", user.Username)
		c.Set("role", user.Role)
		c.Next()
	}
}

// callMainStationAuth 调用主站 /api/user/self
func callMainStationAuth(cfg *config.Config, token, userIDHeader, cookie string) (UserInfo, string, string) {
	endpoint := cfg.MainStationURL + cfg.MainStationAuthEndpoint
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return UserInfo{}, "main_station_unreachable", fmt.Sprintf("create request failed: %v", err)
	}

	// 透传凭据
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if userIDHeader != "" {
		req.Header.Set("New-Api-User", userIDHeader)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}

	// 3s 超时（鉴权链路要求更激进）
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return UserInfo{}, "main_station_unreachable", fmt.Sprintf("request failed: %v", err)
	}
	defer resp.Body.Close()

	// 5xx / timeout → 502
	if resp.StatusCode >= 500 {
		return UserInfo{}, "main_station_unreachable", fmt.Sprintf("main station returned %d", resp.StatusCode)
	}

	// 401
	if resp.StatusCode == 401 {
		return UserInfo{}, "unauthorized", "main station auth failed"
	}

	// 解析响应
	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Success bool     `json:"success"`
		Message string   `json:"message"`
		Data    UserInfo `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return UserInfo{}, "main_station_unreachable", fmt.Sprintf("parse response failed: %v", err)
	}

	if !result.Success {
		return UserInfo{}, "unauthorized", result.Message
	}

	return result.Data, "", ""
}

// generateCacheKey 生成 cache key（hash 凭据）
func generateCacheKey(token, userIDHeader, cookie string) string {
	h := sha256.New()
	h.Write([]byte(token))
	h.Write([]byte(userIDHeader))
	h.Write([]byte(cookie))
	return hex.EncodeToString(h.Sum(nil))
}

// cleanAuthCache 后台清理过期 cache
func cleanAuthCache(ticker *time.Ticker) {
	for range ticker.C {
		now := time.Now()
		authCache.Range(func(key, value interface{}) bool {
			entry := value.(cacheEntry)
			if now.After(entry.ExpireAt) {
				authCache.Delete(key)
			}
			return true
		})
	}
}

// resolveHTTPStatus 根据 errCode 返回 HTTP 状态码
func resolveHTTPStatus(errCode string) int {
	switch errCode {
	case "unauthorized":
		return http.StatusUnauthorized
	case "role_forbidden":
		return http.StatusForbidden
	case "main_station_unreachable":
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

