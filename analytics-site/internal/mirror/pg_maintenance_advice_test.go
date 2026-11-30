package mirror

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestPGMaintenanceAssessment(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	settings := pgHealthSection{OK: true, Data: json.RawMessage(`[
  {"name":"autovacuum_vacuum_threshold","value":"50"},
  {"name":"autovacuum_vacuum_scale_factor","value":"0.01"},
  {"name":"autovacuum_analyze_threshold","value":"50"},
  {"name":"autovacuum_analyze_scale_factor","value":"0.01"}
 ]`)}
	previous := &pgMaintenanceRecord{Finished: now.Unix() - 600, AnalyzeComplete: true, After: json.RawMessage(`{"modified_since_analyze":4000}`)}
	for _, tc := range []struct {
		name, logs, vacuum, analyze, gate string
		previous                          *pgMaintenanceRecord
	}{
		{"维护后估计处于阈值内", `{"estimated_rows":10000,"dead_rows":150,"visible_pct":95,"modified_since_analyze":10,"request_id_exists":true,"request_id_stats":true}`, "not_needed", "not_needed", "PG_MAINTENANCE_NOT_NEEDED", nil},
		{"负担超过阈值且缺列统计", `{"estimated_rows":10000,"dead_rows":151,"visible_pct":95,"modified_since_analyze":2,"request_id_exists":true,"request_id_stats":false}`, "recommended", "recommended", "", nil},
		{"定向分析未清零修改计数，不重复执行", `{"estimated_rows":10000,"dead_rows":0,"visible_pct":95,"modified_since_analyze":4001,"request_id_exists":true,"request_id_stats":true}`, "not_needed", "not_needed", "PG_MAINTENANCE_NOT_NEEDED", previous},
		{"上次定向分析后已有足量新修改", `{"estimated_rows":10000,"dead_rows":300,"modified_since_analyze":4200,"request_id_exists":true,"request_id_stats":true}`, "recommended", "recommended", "", previous},
		{"表级参数覆盖数据库默认值", `{"estimated_rows":10000,"dead_rows":151,"visible_pct":95,"modified_since_analyze":30,"request_id_exists":true,"request_id_stats":true,"autovacuum_options":{"autovacuum_vacuum_threshold":"100"}}`, "not_needed", "not_needed", "PG_MAINTENANCE_NOT_NEEDED", nil},
		{"刚清理后等统计刷新", `{"estimated_rows":10000,"dead_rows":300,"visible_pct":100,"last_vacuum":1999999990,"modified_since_analyze":300,"last_analyze":1999999990,"request_id_exists":true,"request_id_stats":true}`, "not_needed", "not_needed", "PG_MAINTENANCE_NOT_NEEDED", nil},
  {"低可见页且零死元组", `{"estimated_rows":10000,"dead_rows":0,"visible_pct":72,"modified_since_analyze":0,"request_id_exists":true,"request_id_stats":true}`, "recommended","not_needed","PG_MAINTENANCE_NOT_NEEDED",nil},
  {"低可见页且死元组低于阈值", `{"estimated_rows":10000,"dead_rows":5,"visible_pct":89.99,"modified_since_analyze":0,"request_id_exists":true,"request_id_stats":true}`, "recommended","not_needed","PG_MAINTENANCE_NOT_NEEDED",nil},
  {"低可见页刚维护需要复检", `{"estimated_rows":10000,"dead_rows":0,"visible_pct":72,"last_vacuum":1999999990,"modified_since_analyze":0,"request_id_exists":true,"request_id_stats":true}`, "recheck","not_needed","PG_MAINTENANCE_ASSESSMENT_UNAVAILABLE",nil},
  {"死元组正常但可见页未知", `{"estimated_rows":10000,"dead_rows":0,"modified_since_analyze":0,"request_id_exists":true,"request_id_stats":true}`, "unknown","not_needed","PG_MAINTENANCE_ASSESSMENT_UNAVAILABLE",nil},
  {"可见页正好90", `{"estimated_rows":10000,"dead_rows":0,"visible_pct":90,"modified_since_analyze":0,"request_id_exists":true,"request_id_stats":true}`, "not_needed","not_needed","PG_MAINTENANCE_NOT_NEEDED",nil},
		{"统计不可见时拒绝执行", `{"estimated_rows":10000,"dead_rows":null,"request_id_exists":true,"request_id_stats":null}`, "unknown", "unknown", "PG_MAINTENANCE_ASSESSMENT_UNAVAILABLE", nil},
		{"有一项无需执行时拒绝组合操作", `{"estimated_rows":10000,"dead_rows":5,"visible_pct":95,"request_id_exists":true,"request_id_stats":false}`, "not_needed", "recommended", "PG_MAINTENANCE_NOT_NEEDED", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			advice := assessPGMaintenance(pgHealthSection{OK: true, Data: json.RawMessage(tc.logs)}, settings, now, tc.previous)
			assert.Equal(t, tc.vacuum, advice.Vacuum.State)
			assert.Equal(t, tc.analyze, advice.Analyze.State)
			assert.Equal(t, tc.gate, advice.mayRun("vacuum-analyze"))
   if tc.vacuum=="recommended"{assert.Empty(t,advice.mayRun("vacuum"))}
			if tc.analyze == "recommended" {
				assert.Empty(t, advice.mayRun("analyze"))
			}
		})
	}
}
