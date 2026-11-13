package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAllFeaturesRetiresLogdegradeAndChquality 验证已下线功能不再挂载。
func TestAllFeaturesRetiresLogdegradeAndChquality(t *testing.T) {
	ids := make(map[string]bool)
	for _, f := range allFeatures() {
		ids[f.ID()] = true
	}
	assert.False(t, ids["chquality"], "渠道质量功能已下线，不应再挂载")
	assert.False(t, ids["logdegrade"], "日志降级功能已下线，不应再挂载")
}

// TestAllFeaturesIncludesChannel 验证 channel 已登记到外壳的可用功能表。
func TestAllFeaturesIncludesChannel(t *testing.T) {
	found := false
	for _, f := range allFeatures() {
		if f.ID() == "channel" {
			found = true
		}
	}
	require.True(t, found, "allFeatures() 缺少 channel feature")
}

// TestAllFeaturesKeepsActiveFeatures 验证下线两个功能时其他功能仍完整登记，且 id 唯一。
func TestAllFeaturesKeepsActiveFeatures(t *testing.T) {
	want := map[string]bool{
		"dashboard": false, "channel": false,
		"logaggr": false, "errmon": false, "latmon": false, "tokenaggr": false,
		"userbalance": false, "datasource": false, "logsync": false, "sqltpl": false,
		"modeltest": false, "alert": false, "benchmark": false, "mhome": false,
	}
	seen := map[string]int{}
	for _, f := range allFeatures() {
		seen[f.ID()]++
		if _, ok := want[f.ID()]; ok {
			want[f.ID()] = true
		}
	}
	for id, ok := range want {
		if !ok {
			t.Errorf("allFeatures() 缺少 %q feature", id)
		}
	}
	for id, n := range seen {
		assert.LessOrEqual(t, n, 1, "feature id %q 重复登记", id)
	}
}
