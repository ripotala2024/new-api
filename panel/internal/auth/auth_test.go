package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestGenerateAndParseToken(t *testing.T) {
	InitJWT("test-secret-key")
	token, err := GenerateToken("admin", 1)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}
	claims, err := ParseToken(token)
	if err != nil {
		t.Fatalf("ParseToken failed: %v", err)
	}
	if claims.Username != "admin" {
		t.Errorf("expected admin, got %s", claims.Username)
	}
}

func TestParseToken_Invalid(t *testing.T) {
	InitJWT("test-secret-key")
	_, err := ParseToken("invalid-token")
	if err == nil {
		t.Error("expected error for invalid token")
	}
}

func TestParseToken_WrongSecret(t *testing.T) {
	InitJWT("secret-a")
	token, _ := GenerateToken("admin", 1)
	InitJWT("secret-b")
	_, err := ParseToken(token)
	if err == nil {
		t.Error("expected error for wrong secret")
	}
}

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("test123")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	InitAdmin(hash)
	if len(hash) < 50 {
		t.Error("hash too short")
	}
}

func TestLoginRateLimit(t *testing.T) {
	ip := "192.168.1.1"
	clearFail(ip)

	for i := 0; i < maxAttempts; i++ {
		recordFail(ip)
	}
	if !isLocked(ip) {
		t.Error("expected locked after max attempts")
	}

	clearFail(ip)
	if isLocked(ip) {
		t.Error("expected unlocked after clear")
	}
}

func TestLoginHandler_Success(t *testing.T) {
	InitJWT("test-secret")
	hash, _ := HashPassword("correct-password")
	InitAdmin(hash)
	clearFail("") // clear any leftover

	r := gin.New()
	r.POST("/login", LoginHandler)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/login", strings.NewReader(`{"password":"correct-password"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["token"] == nil || resp["token"] == "" {
		t.Error("expected token in response")
	}
}

func TestLoginHandler_WrongPassword(t *testing.T) {
	InitJWT("test-secret")
	hash, _ := HashPassword("correct-password")
	InitAdmin(hash)

	r := gin.New()
	r.POST("/login", LoginHandler)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/login", strings.NewReader(`{"password":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestLoginHandler_BadRequest(t *testing.T) {
	r := gin.New()
	r.POST("/login", LoginHandler)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/login", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 400 {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestLoginHandler_Locked(t *testing.T) {
	InitJWT("test-secret")
	hash, _ := HashPassword("correct-password")
	InitAdmin(hash)

	r := gin.New()
	r.POST("/login", LoginHandler)

	// 触发锁定
	for i := 0; i < maxAttempts; i++ {
		recordFail("") // gin test 的 ClientIP 返回空
	}

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/login", strings.NewReader(`{"password":"correct-password"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != 429 {
		t.Fatalf("expected 429, got %d", w.Code)
	}
	clearFail("")
}

func TestAuthMiddleware_NoToken(t *testing.T) {
	InitJWT("test-secret")
	r := gin.New()
	r.GET("/protected", AuthMiddleware(), func(c *gin.Context) {
		c.JSON(200, gin.H{"ok": true})
	})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/protected", nil)
	r.ServeHTTP(w, req)

	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestAuthMiddleware_InvalidToken(t *testing.T) {
	InitJWT("test-secret")
	r := gin.New()
	r.GET("/protected", AuthMiddleware(), func(c *gin.Context) {
		c.JSON(200, gin.H{"ok": true})
	})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/protected", nil)
	req.Header.Set("Authorization", "Bearer invalid-token")
	r.ServeHTTP(w, req)

	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestAuthMiddleware_ValidToken(t *testing.T) {
	InitJWT("test-secret")
	token, _ := GenerateToken("admin", 1)

	r := gin.New()
	r.GET("/protected", AuthMiddleware(), func(c *gin.Context) {
		username, _ := c.Get("username")
		c.JSON(200, gin.H{"user": username})
	})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["user"] != "admin" {
		t.Errorf("expected admin, got %v", resp["user"])
	}
}

func TestAuthMiddleware_CookieToken(t *testing.T) {
	InitJWT("test-secret")
	token, _ := GenerateToken("admin", 1)

	r := gin.New()
	r.GET("/protected", AuthMiddleware(), func(c *gin.Context) {
		c.JSON(200, gin.H{"ok": true})
	})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/protected", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: token})
	r.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}
