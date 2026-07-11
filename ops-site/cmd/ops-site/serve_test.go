package main

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/localstore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/stationstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSecretKey = "0123456789abcdef0123456789abcdef" // 32 字节，满足 OPS_SECRET_KEY 下限

// seedStation 在临时 data 目录的 station 库中写入一条带 SK 的站点，供 buildDeps 从 DB 加载。
func seedStation(t *testing.T, rec stationstore.Record) {
	t.Helper()
	store := localstore.New("data")
	defer store.Close()
	db, err := store.DB(stationstore.NS, stationstore.Migrations())
	require.NoError(t, err)
	ss, err := stationstore.New(db, []byte(testSecretKey))
	require.NoError(t, err)
	require.NoError(t, ss.Upsert(rec))
}

func TestBuildDeps_WiresStationsAndUpstream(t *testing.T) {
	// 新契约：站点唯一真源为本地 SQLite。切到临时目录并预置一条 DB 站点。
	t.Chdir(t.TempDir())
	t.Setenv("OPS_SECRET_KEY", testSecretKey)
	seedStation(t, stationstore.Record{
		ID: "cn", Name: "国内", BaseURL: "https://cn.x", SK: "sk-cn", UID: 1, IsDefault: true,
	})

	cfg := &config.Config{DingTalkURL: ""}
	deps, store, err := buildDeps(cfg, featureMigrations())
	require.NoError(t, err)
	defer store.Close()

	// 站点应来自 DB，且 SK 解密还原。
	s, ok := deps.Stations.Get("cn")
	require.True(t, ok)
	assert.Equal(t, "sk-cn", s.SK)

	// Upstream 工厂应能按 station id 取得非 nil 客户端。
	assert.NotNil(t, deps.Upstream("cn"))

	// Notify 未配 webhook 时应为 Noop（Send 不报错）。
	assert.NoError(t, deps.Notify.Send(context.Background(), "x"))
}

// TestBuildDeps_FailsWithoutSecretKey 校验缺失/过短 OPS_SECRET_KEY 时启动 fail fast。
func TestBuildDeps_FailsWithoutSecretKey(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := &config.Config{}

	t.Run("missing", func(t *testing.T) {
		t.Setenv("OPS_SECRET_KEY", "")
		_, _, err := buildDeps(cfg, featureMigrations())
		require.Error(t, err)
	})

	t.Run("too short", func(t *testing.T) {
		t.Setenv("OPS_SECRET_KEY", "short-key")
		_, _, err := buildDeps(cfg, featureMigrations())
		require.Error(t, err)
	})
}
