package secret

import (
	"context"
	"time"
)

// Manager 是 secret store 对外接口（铁律 5：admin token / 告警 secret / SMTP 凭据全部经此通道）
type Manager interface {
	Set(ctx context.Context, name, plaintext string) error
	Get(ctx context.Context, name string) (string, error)
	Delete(ctx context.Context, name string) error
	List(ctx context.Context) ([]string, error)
}

// Entry 与 internal/repo/opsdb.SecretStore 在 DB 层是同一张表；本类型仅用作内部读写中介
type Entry struct {
	Id        int64 `gorm:"primaryKey;autoIncrement"`
	Name      string `gorm:"not null;uniqueIndex:uniq_secret_store_name"`
	Value     string `gorm:"not null"`
	NonceHint string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (Entry) TableName() string { return "secret_store" }
