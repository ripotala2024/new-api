package secret

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type managerImpl struct {
	db  *gorm.DB
	key []byte
}

func New(db *gorm.DB, key []byte) Manager {
	return &managerImpl{db: db, key: key}
}

func (m *managerImpl) Set(ctx context.Context, name, plaintext string) error {
	cipherB64, hint, err := encrypt(m.key, plaintext)
	if err != nil {
		return fmt.Errorf("secret.Set encrypt: %w", err)
	}
	e := Entry{Name: name, Value: cipherB64, NonceHint: hint}
	return m.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "nonce_hint", "updated_at"}),
	}).Create(&e).Error
}

func (m *managerImpl) Get(ctx context.Context, name string) (string, error) {
	var e Entry
	err := m.db.WithContext(ctx).Where("name = ?", name).First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrSecretNotFound
	}
	if err != nil {
		return "", fmt.Errorf("secret.Get query: %w", err)
	}
	return decrypt(m.key, e.Value)
}

func (m *managerImpl) Delete(ctx context.Context, name string) error {
	return m.db.WithContext(ctx).Where("name = ?", name).Delete(&Entry{}).Error
}

func (m *managerImpl) List(ctx context.Context) ([]string, error) {
	var names []string
	err := m.db.WithContext(ctx).Model(&Entry{}).Pluck("name", &names).Error
	return names, err
}
