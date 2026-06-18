package main

import "testing"

// TestAllFeaturesIncludesChquality 验证渠道质量中心已登记。
func TestAllFeaturesIncludesChquality(t *testing.T) {
	found := false
	for _, f := range allFeatures() {
		if f.ID() == "chquality" {
			found = true
		}
	}
	if !found {
		t.Fatal("allFeatures() 缺少 chquality feature")
	}
}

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

// TestAllFeaturesIncludesP2 验证五个 P2 薄客户端均已登记，且 id 唯一。
func TestAllFeaturesIncludesP2(t *testing.T) {
	want := map[string]bool{
		"channel": false, "report": false, "sqltpl": false,
		"maintenance": false, "modeltest": false, "portal": false,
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
		if n > 1 {
			t.Errorf("feature id %q 重复登记 %d 次", id, n)
		}
	}
}
