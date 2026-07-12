// Package datasourcestore 统一管理 ops-site 三类数据源的本地 SQLite 存储 + SK 加解密。
package datasourcestore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
)

// skCipher 用 AES-256-GCM 加解密令牌。密钥由 OPS_SECRET_KEY 经 SHA-256 派生成 32 字节。
type skCipher struct{ aead cipher.AEAD }

// newCipher 用 secret 构造加解密器。secret 长度须 >= 32 字节。
func newCipher(secret []byte) (*skCipher, error) {
	if len(secret) < 32 {
		return nil, errors.New("OPS_SECRET_KEY must be >= 32 bytes")
	}
	sum := sha256.Sum256(secret) // 归一到 32 字节 AES-256 密钥
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &skCipher{aead: aead}, nil
}

// seal 加密明文，返回密文与随机 nonce（各自独立存储）。
func (c *skCipher) seal(plaintext string) (ciphertext, nonce []byte, err error) {
	nonce = make([]byte, c.aead.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, err
	}
	ciphertext = c.aead.Seal(nil, nonce, []byte(plaintext), nil)
	return ciphertext, nonce, nil
}

// open 解密。密文被篡改或 nonce 错误时 GCM 认证失败，返回 error。
func (c *skCipher) open(ciphertext, nonce []byte) (string, error) {
	pt, err := c.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}
