package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// encrypt: cipherB64 = base64(nonce(12B) || ciphertext); nonceHint = base64(nonce[:4]) 仅用于审计
func encrypt(key []byte, plaintext string) (cipherB64 string, nonceHint string, err error) {
	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return "", "", fmt.Errorf("new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", fmt.Errorf("new gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", "", fmt.Errorf("rand nonce: %w", err)
	}
	sealed := gcm.Seal(nil, nonce, []byte(plaintext), nil)
	combined := append(append([]byte{}, nonce...), sealed...)
	return base64.StdEncoding.EncodeToString(combined),
		base64.StdEncoding.EncodeToString(nonce[:4]), nil
}

func decrypt(key []byte, cipherB64 string) (string, error) {
	combined, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		return "", fmt.Errorf("%w: base64 decode: %v", ErrSecretDecryptFailed, err)
	}
	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return "", fmt.Errorf("%w: new cipher: %v", ErrSecretDecryptFailed, err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("%w: new gcm: %v", ErrSecretDecryptFailed, err)
	}
	if len(combined) < gcm.NonceSize() {
		return "", fmt.Errorf("%w: ciphertext too short", ErrSecretDecryptFailed)
	}
	nonce, ct := combined[:gcm.NonceSize()], combined[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", fmt.Errorf("%w: gcm open: %v", ErrSecretDecryptFailed, err)
	}
	return string(plain), nil
}

// EncryptWithMaster 用 master key 加密单字段，返回 base64 编码的密文。
// 与 secret.Manager 共享 AES-256-GCM 算法，但调用方自己负责存储。
func EncryptWithMaster(masterKey []byte, plaintext string) (string, error) {
	cipherB64, _, err := encrypt(masterKey, plaintext)
	return cipherB64, err
}

// DecryptWithMaster 解密 EncryptWithMaster 产生的 base64 密文。
func DecryptWithMaster(masterKey []byte, cipherB64 string) (string, error) {
	return decrypt(masterKey, cipherB64)
}
