package main

import "testing"

// TestAllFeaturesIncludesChannel 验证 channel 已登记到外壳的可用功能表。
func TestAllFeaturesIncludesChannel(t *testing.T) {
	found := false
	for _, f := range allFeatures() {
		if f.ID() == "channel" {
			found = true
		}
	}
	if !found {
		t.Fatal("allFeatures() 缺少 channel feature")
	}
}
