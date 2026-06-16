package main

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
)

func TestBuildDeps_WiresStationsAndUpstream(t *testing.T) {
	cfg := &config.Config{
		DefaultStation: "cn",
		Stations: []config.StationConfig{
			{ID: "cn", Name: "国内", BaseURL: "https://cn.x", SK: "sk-cn", UID: 1},
		},
		DingTalkURL: "",
	}
	deps, store, err := buildDeps(cfg, nil)
	if err != nil {
		t.Fatalf("buildDeps: %v", err)
	}
	defer store.Close()

	if s, ok := deps.Stations.Get("cn"); !ok || s.SK != "sk-cn" {
		t.Fatalf("station cn = %+v ok=%v", s, ok)
	}
	// Upstream 工厂应能按 station id 取得非 nil 客户端。
	up := deps.Upstream("cn")
	if up == nil {
		t.Fatal("Upstream(cn) returned nil")
	}
	// Notify 未配 webhook 时应为 Noop（Send 不报错）。
	if err := deps.Notify.Send(context.Background(), "x"); err != nil {
		t.Fatalf("noop notify: %v", err)
	}
}
