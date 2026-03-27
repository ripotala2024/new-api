package auth

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

var (
	adminPasswordHash string
	failedAttempts     = make(map[string]failRecord)
	failMu             sync.Mutex
)

type failRecord struct {
	Count    int
	LockedAt time.Time
}

const (
	maxAttempts  = 5
	lockDuration = 15 * time.Minute
	tokenExpireH = 24
)

func InitAdmin(passwordHash string) {
	adminPasswordHash = passwordHash
}

func HashPassword(password string) (string, error) {
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(bytes), err
}

func isLocked(ip string) bool {
	failMu.Lock()
	defer failMu.Unlock()
	rec, ok := failedAttempts[ip]
	if !ok {
		return false
	}
	if rec.Count >= maxAttempts && time.Since(rec.LockedAt) < lockDuration {
		return true
	}
	if time.Since(rec.LockedAt) >= lockDuration {
		delete(failedAttempts, ip)
	}
	return false
}

func recordFail(ip string) {
	failMu.Lock()
	defer failMu.Unlock()
	rec := failedAttempts[ip]
	rec.Count++
	rec.LockedAt = time.Now()
	failedAttempts[ip] = rec
}

func clearFail(ip string) {
	failMu.Lock()
	defer failMu.Unlock()
	delete(failedAttempts, ip)
}

func LoginHandler(c *gin.Context) {
	ip := c.ClientIP()
	if isLocked(ip) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "登录失败次数过多，请 15 分钟后重试"})
		return
	}

	var req struct {
		Password string `json:"password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(adminPasswordHash), []byte(req.Password)); err != nil {
		recordFail(ip)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "密码错误"})
		return
	}

	clearFail(ip)
	token, err := GenerateToken("admin", tokenExpireH)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成 token 失败"})
		return
	}

	c.SetCookie("token", token, tokenExpireH*3600, "/", "", false, true)
	c.JSON(http.StatusOK, gin.H{"token": token})
}

func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tokenStr := ""
		// 优先从 Authorization header 获取
		if auth := c.GetHeader("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			tokenStr = strings.TrimPrefix(auth, "Bearer ")
		}
		// 其次从 cookie 获取
		if tokenStr == "" {
			tokenStr, _ = c.Cookie("token")
		}
		if tokenStr == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
			return
		}
		claims, err := ParseToken(tokenStr)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "token 无效"})
			return
		}
		c.Set("username", claims.Username)
		c.Next()
	}
}
