package main

import (
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/userbalance"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUserbalanceRegistered 用户余额监控必须登记进 allFeatures，否则路由与侧栏都不会出现。
func TestUserbalanceRegistered(t *testing.T) {
	var found bool
	for _, f := range allFeatures() {
		if f.ID() == "userbalance" {
			found = true
			assert.Equal(t, "用户余额监控", f.Title())
		}
	}
	require.True(t, found, "allFeatures() 缺少 userbalance feature")
}

// TestUserbalanceMigrationsRegistered 有状态 feature 的 NS 必须登记到 featureMigrations，
// 否则 LocalDB(ns) 会开出一个没有建表的空库，功能启动即降级为不可用。
func TestUserbalanceMigrationsRegistered(t *testing.T) {
	m := featureMigrations()
	ddl, ok := m[userbalance.NS]
	require.True(t, ok, "featureMigrations() 缺少 userbalance.NS")
	assert.NotEmpty(t, ddl)
}

// TestUserbalanceNamespaceIsolated 命名空间不得与其他有状态 feature 撞库（铁律 4：禁止跨功能共库）。
func TestUserbalanceNamespaceIsolated(t *testing.T) {
	seen := map[string]int{}
	for ns := range featureMigrations() {
		seen[ns]++
	}
	assert.Equal(t, 1, seen[userbalance.NS])
	assert.NotEqual(t, "datasource", userbalance.NS, "不得复用 datasource 库")
}
