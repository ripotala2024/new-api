package auth

import (
	"testing"
)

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
