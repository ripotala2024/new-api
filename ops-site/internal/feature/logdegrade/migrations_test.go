package logdegrade

import (
	"database/sql"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/require"
)

func TestMigrationsAddRuleColumns(t *testing.T) {
	all := strings.Join(Migrations(), "\n")
	for _, c := range []string{"status_codes", "message_regex", "priority"} {
		if !strings.Contains(all, c) {
			t.Fatalf("迁移缺少新列 %q", c)
		}
	}
}

func TestMigrationsFailureRateColumns(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	for _, m := range Migrations() {
		_, err := db.Exec(m)
		// ADD COLUMN 对已存在列会报 duplicate，测试里忽略该类错误（生产由 localstore 执行器幂等容忍）
		if err != nil {
			require.Contains(t, err.Error(), "duplicate column")
		}
	}
	// 新列可写
	_, err = db.Exec(`INSERT INTO degradation_rule(name,type,channel_id,fail_count,window_sec,window_count,action,enabled,status_codes,message_regex,priority,created_at,station_id,channel_ids,min_samples,fail_rate_bp,recover_enabled,recover_windows) VALUES('r','failure_rate',0,0,300,0,'disable',1,'','',100,0,'cn','12,15',20,3000,1,2)`)
	require.NoError(t, err)
	// degrade_state 表可写
	_, err = db.Exec(`INSERT INTO degrade_state(rule_id,station_id,channel_id,state,healthy_windows,degraded_at,updated_at) VALUES(1,'cn',12,'degraded',0,100,100)`)
	require.NoError(t, err)
}
