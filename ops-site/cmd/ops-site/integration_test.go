package main

import (
	"context"
	"sort"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
)

// statefulFeatures 是预期带本地库的有状态功能(NS, 至少一张表名)。
// 任一有状态 feature 漏登记 featureMigrations，会导致线上首开库时表缺失 → 在此兜底。
var statefulFeatures = []struct {
	ns    string
	table string
}{
	{"modeltest", "modeltest_template"},
	{"logdegrade", "degradation_rule"},
	{"dashboard", "health_snapshot"},
	{"benchmark", "bench_runs"},
	{"datasource", "ds_operate_stations"},
	{"authz", "ops_role"},
	{"userbalance", "ub_watch"},
	{"errmon", "error_event"},
	{"billingalert", "billing_alert"},
	{"latmon", "lat_event"},
	{"logsync", "logsync_rule"},
}

// TestFeatureMigrations_CoversAllStatefulNS 校验每个有状态 NS 都登记了非空 DDL。
func TestFeatureMigrations_CoversAllStatefulNS(t *testing.T) {
	m := featureMigrations()
	for _, sf := range statefulFeatures {
		ddls, ok := m[sf.ns]
		if !ok || len(ddls) == 0 {
			t.Errorf("featureMigrations 缺少 NS %q 的建表 DDL", sf.ns)
		}
	}
}

// TestBuildDeps_PerNSDBHasTables 端到端校验：buildDeps→LocalDB(ns) 为每个有状态
// 功能建出独立库文件且含预期表；薄客户端 NS 不建表也不报错。
func TestBuildDeps_PerNSDBHasTables(t *testing.T) {
	// buildDeps 不消费 cfg 的站点信息（DB 为唯一真源），空 Config 即可。
	cfg := &config.Config{}
	// buildDeps 用相对目录 "data" 建库；先切到临时目录避免污染工作区。
	t.Chdir(t.TempDir())
	// buildDeps 现要求 OPS_SECRET_KEY ≥32 字节，否则 fail fast。
	t.Setenv("OPS_SECRET_KEY", testSecretKey)
	deps, store, err := buildDeps(cfg, featureMigrations())
	if err != nil {
		t.Fatalf("buildDeps: %v", err)
	}
	defer store.Close()

	for _, sf := range statefulFeatures {
		db := deps.LocalDB(sf.ns)
		if db == nil {
			t.Errorf("LocalDB(%q) 返回 nil", sf.ns)
			continue
		}
		var name string
		err := db.QueryRowContext(context.Background(),
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, sf.table).Scan(&name)
		if err != nil {
			t.Errorf("NS %q 缺少表 %q: %v", sf.ns, sf.table, err)
		}
	}

	// 不同 NS 必须是不同库句柄(分库隔离)。
	if deps.LocalDB("datasource") == deps.LocalDB("dashboard") {
		t.Error("不同 NS 应分库，句柄不应相同")
	}
}

// TestFeatureMigrations_NoUnexpectedNS 防回归：featureMigrations 的 key 不应超出已知有状态集合。
func TestFeatureMigrations_NoUnexpectedNS(t *testing.T) {
	known := map[string]bool{}
	for _, sf := range statefulFeatures {
		known[sf.ns] = true
	}
	var unexpected []string
	for ns := range featureMigrations() {
		if !known[ns] {
			unexpected = append(unexpected, ns)
		}
	}
	sort.Strings(unexpected)
	if len(unexpected) > 0 {
		t.Errorf("featureMigrations 含未登记到 statefulFeatures 的 NS: %v（新增有状态功能时请同步本测试）", unexpected)
	}
}
