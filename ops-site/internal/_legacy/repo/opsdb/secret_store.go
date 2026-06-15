package opsdb

import "time"

type SecretStore struct {
	Id        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name      string    `json:"name" gorm:"not null;uniqueIndex:uniq_secret_store_name"`
	Value     string    `json:"value" gorm:"not null"` // base64(AES-256-GCM 密文)
	NonceHint string    `json:"nonce_hint"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SecretStore) TableName() string { return "secret_store" }
