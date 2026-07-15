package datasource

import (
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/stretchr/testify/assert"
)

func TestSumConsumeWindows(t *testing.T) {
	rows := []datasourcestore.DailyConsumeRow{
		{Date: "2026-07-01", QuotaUSD: 10}, // 本月内，7日外
		{Date: "2026-07-09", QuotaUSD: 2},  // 近7日内(含 today-6=07-09)
		{Date: "2026-07-14", QuotaUSD: 3},  // 近7日内
		{Date: "2026-07-15", QuotaUSD: 5},  // 今日
	}
	today, monthStart, last7Start := "2026-07-15", "2026-07-01", "2026-07-09"
	td, l7, mo := sumConsumeWindows(rows, today, monthStart, last7Start)
	assert.Equal(t, 5.0, td)  // 仅今日
	assert.Equal(t, 10.0, l7) // 07-09+07-14+07-15 = 2+3+5
	assert.Equal(t, 20.0, mo) // 全部四条
}

func TestSumConsumeWindows_Empty(t *testing.T) {
	td, l7, mo := sumConsumeWindows(nil, "2026-07-15", "2026-07-01", "2026-07-09")
	assert.Zero(t, td)
	assert.Zero(t, l7)
	assert.Zero(t, mo)
}
