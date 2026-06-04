package balancepoll

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func TestEvaluateStatus_Sufficient(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	db.AutoMigrate(&opsdb.BalanceThreshold{})

	threshold := &opsdb.BalanceThreshold{
		ChannelId:   1,
		EnoughAbove: 100.0,
		WarnBelow:   50.0,
		LowBelow:    10.0,
		Unit:        "USD",
	}
	db.Create(threshold)

	poller := &Poller{db: db}
	status := poller.evaluateStatus(1, 150.0)

	assert.Equal(t, "sufficient", status)
}

func TestEvaluateStatus_Warning(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	db.AutoMigrate(&opsdb.BalanceThreshold{})

	threshold := &opsdb.BalanceThreshold{
		ChannelId:   1,
		EnoughAbove: 100.0,
		WarnBelow:   50.0,
		LowBelow:    10.0,
		Unit:        "USD",
	}
	db.Create(threshold)

	poller := &Poller{db: db}
	status := poller.evaluateStatus(1, 75.0)

	assert.Equal(t, "warning", status)
}

func TestEvaluateStatus_Insufficient(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	db.AutoMigrate(&opsdb.BalanceThreshold{})

	threshold := &opsdb.BalanceThreshold{
		ChannelId:   1,
		EnoughAbove: 100.0,
		WarnBelow:   50.0,
		LowBelow:    10.0,
		Unit:        "USD",
	}
	db.Create(threshold)

	poller := &Poller{db: db}
	status := poller.evaluateStatus(1, 30.0)

	assert.Equal(t, "insufficient", status)
}

func TestEvaluateStatus_Unknown(t *testing.T) {
	db, _ := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	db.AutoMigrate(&opsdb.BalanceThreshold{})

	poller := &Poller{db: db}
	status := poller.evaluateStatus(999, 100.0)

	assert.Equal(t, "unknown", status)
}
