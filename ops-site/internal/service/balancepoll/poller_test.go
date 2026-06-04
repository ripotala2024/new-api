package balancepoll

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/providerclient"
)

func TestPollAll_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	// 准备测试数据库
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	assert.NoError(t, err)

	db.AutoMigrate(&opsdb.UpstreamStation{}, &opsdb.BalanceHistory{})

	// 插入测试站点
	station := &opsdb.UpstreamStation{
		Name:         "test-station",
		Type:         "new-api",
		BaseURL:      "http://localhost:9999",
		UserTokenRef: "test-token",
		Enabled:      true,
	}
	db.Create(station)

	// 创建 mock provider client
	mockClient := &mockProviderClient{
		result: providerclient.BalanceResult{
			Quota:     100.0,
			UsedQuota: 50.0,
			Balance:   50.0,
			Currency:  "USD",
			Source:    "new-api",
		},
	}

	poller := NewPoller(db, mockClient, nil)
	err = poller.PollAll()
	assert.NoError(t, err)

	// 验证 balance_history 写入
	var history opsdb.BalanceHistory
	db.Where("station_id = ?", station.ID).First(&history)
	assert.NotZero(t, history.ID)
	assert.Equal(t, 100.0, history.Quota.Float64)
	assert.Equal(t, "cron", history.Source)
}

type mockProviderClient struct {
	result providerclient.BalanceResult
}

func (m *mockProviderClient) QueryBalance(station *opsdb.UpstreamStation) providerclient.BalanceResult {
	return m.result
}
