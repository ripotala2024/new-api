package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/localstore"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSecretKey = "0123456789abcdef0123456789abcdef" // 32 字节，满足 OPS_SECRET_KEY 下限

// seedStation 在临时 data 目录的 datasource 库中写入一条带 SK 的运营站点，供 buildDeps 从 DB 加载。
func seedStation(t *testing.T, rec datasourcestore.OperateRecord) {
	t.Helper()
	store := localstore.New("data")
	defer store.Close()
	db, err := store.DB(datasourcestore.NS, datasourcestore.Migrations())
	require.NoError(t, err)
	ds, err := datasourcestore.New(db, []byte(testSecretKey))
	require.NoError(t, err)
	require.NoError(t, ds.UpsertOperate(rec))
}

func TestBuildDeps_WiresStationsAndUpstream(t *testing.T) {
	// 新契约：站点唯一真源为本地 SQLite。切到临时目录并预置一条 DB 站点。
	t.Chdir(t.TempDir())
	t.Setenv("OPS_SECRET_KEY", testSecretKey)
	seedStation(t, datasourcestore.OperateRecord{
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

func TestBuildDeps_IsolatesDingTalkDestinations(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("OPS_SECRET_KEY", testSecretKey)
	t.Setenv("OPS_ADMIN_USER", "ops")
	t.Setenv("OPS_ADMIN_PASSWORD", "test")
	t.Setenv("OPS_SESSION_KEY", testSecretKey)

	requests := make(chan string, 3)
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Path
		if r.URL.Query().Get("sign") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	defer webhook.Close()

	t.Setenv("OPS_DINGTALK_WEBHOOK", webhook.URL+"/shared")
	t.Setenv("OPS_DINGTALK_SECRET", "shared-secret")
	t.Setenv("OPS_BILLINGALERT_DINGTALK_WEBHOOK", webhook.URL+"/billing")
	t.Setenv("OPS_BILLINGALERT_DINGTALK_SECRET", "billing-secret")
	t.Setenv("OPS_ERRMON_DINGTALK_WEBHOOK", webhook.URL+"/errors")
	t.Setenv("OPS_ERRMON_DINGTALK_SECRET", "errors-secret")
	cfg, err := config.Load()
	require.NoError(t, err)
	deps, store, err := buildDeps(cfg, featureMigrations())
	require.NoError(t, err)
	t.Cleanup(store.Close)

	require.NotNil(t, deps.BillingAlertNotify)
	require.NotNil(t, deps.ErrmonNotify)
	require.NoError(t, deps.Notify.Send(context.Background(), "shared"))
	require.NoError(t, deps.BillingAlertNotify.Send(context.Background(), "billing"))
	require.NoError(t, deps.ErrmonNotify.Send(context.Background(), "errors"))
	require.Len(t, requests, 3)
	assert.Equal(t, "/shared", <-requests)
	assert.Equal(t, "/billing", <-requests)
	assert.Equal(t, "/errors", <-requests)

	cfg.BillingAlertDingTalkURL = ""
	cfg.ErrmonDingTalkURL = ""
	unconfigured, emptyStore, err := buildDeps(cfg, featureMigrations())
	require.NoError(t, err)
	t.Cleanup(emptyStore.Close)
	assert.Nil(t, unconfigured.BillingAlertNotify)
	assert.Nil(t, unconfigured.ErrmonNotify)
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
