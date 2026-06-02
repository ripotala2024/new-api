package secret

import (
	"crypto/rand"
	"errors"
	"testing"
)

func mustKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestEncryptDecrypt_RoundTrip(t *testing.T) {
	key := mustKey(t)
	plain := "hello-secret-世界"
	cipherB64, hint, err := encrypt(key, plain)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if cipherB64 == "" || hint == "" {
		t.Fatalf("empty cipher or hint: %q %q", cipherB64, hint)
	}
	got, err := decrypt(key, cipherB64)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if got != plain {
		t.Fatalf("plaintext mismatch: got=%q want=%q", got, plain)
	}
}

func TestEncrypt_DifferentNoncePerCall(t *testing.T) {
	key := mustKey(t)
	c1, _, _ := encrypt(key, "same-input")
	c2, _, _ := encrypt(key, "same-input")
	if c1 == c2 {
		t.Fatalf("nonce reuse detected: ciphertext identical")
	}
}

func TestDecrypt_WrongKeyReturnsErrSecretDecryptFailed(t *testing.T) {
	k1 := mustKey(t)
	k2 := mustKey(t)
	cipherB64, _, _ := encrypt(k1, "secret")
	_, err := decrypt(k2, cipherB64)
	if !errors.Is(err, ErrSecretDecryptFailed) {
		t.Fatalf("want ErrSecretDecryptFailed, got: %v", err)
	}
}

func TestDecrypt_CorruptedCiphertextReturnsErrSecretDecryptFailed(t *testing.T) {
	key := mustKey(t)
	cipherB64, _, _ := encrypt(key, "secret")
	// 翻转中间一个 byte，确保 GCM authentication 失败
	mid := len(cipherB64) / 2
	corrupted := cipherB64[:mid] + flipChar(cipherB64[mid:mid+1]) + cipherB64[mid+1:]
	_, err := decrypt(key, corrupted)
	if !errors.Is(err, ErrSecretDecryptFailed) {
		t.Fatalf("want ErrSecretDecryptFailed, got: %v", err)
	}
}

// flipChar 把 base64 字母表内的字符替换成字母表内的另一个字符（保证 base64 解码仍合法但密文被破坏）
func flipChar(s string) string {
	if s == "" {
		return "A"
	}
	c := s[0]
	if c == 'A' {
		return "B"
	}
	return "A"
}
