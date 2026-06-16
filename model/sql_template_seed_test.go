package model

import (
	"strings"
	"testing"
)

// findSeedTemplate 在 seed 列表中按 name 查找模板（测试辅助）。
func findSeedTemplate(name string) *SqlTemplate {
	seeds := sqlTemplateSeedItems()
	for i := range seeds {
		if seeds[i].Name == name {
			return &seeds[i]
		}
	}
	return nil
}

func TestErrorCountByChannelTemplateSeeded(t *testing.T) {
	tpl := findSeedTemplate("report.error_count_by_channel")
	if tpl == nil {
		t.Fatal("report.error_count_by_channel template not found in seed")
	}
	if tpl.DbOp != "query" {
		t.Errorf("DbOp = %q, want query", tpl.DbOp)
	}
	// 入参必须是秒级 from_sec（不是毫秒）
	if !strings.Contains(tpl.ParamsSchema, "from_sec") {
		t.Errorf("ParamsSchema must use from_sec, got %s", tpl.ParamsSchema)
	}
	// 必须按 channel 分组、只计 type=5 错误
	if !strings.Contains(tpl.SqlText, "channel_id") || !strings.Contains(tpl.SqlText, "type = 5") {
		t.Errorf("SqlText must group by channel_id and filter type=5, got %s", tpl.SqlText)
	}
}

func TestSqlTemplateSeedItems(t *testing.T) {
	seeds := sqlTemplateSeedItems()
	if len(seeds) != 19 {
		t.Fatalf("expected 19 sql template seeds, got %d", len(seeds))
	}

	seen := make(map[string]struct{}, len(seeds))
	for i, s := range seeds {
		if s.Name == "" {
			t.Fatalf("seed %d has empty name", i)
		}
		if s.DbOp == "" {
			t.Fatalf("seed %s has empty db op", s.Name)
		}
		if s.SqlText == "" {
			t.Fatalf("seed %s has empty sql text", s.Name)
		}
		if _, ok := seen[s.Name]; ok {
			t.Fatalf("duplicate seed name: %s", s.Name)
		}
		seen[s.Name] = struct{}{}
	}

	expected := []string{
		"report.consume_by_user_top_n",
		"report.consume_by_dept_daily",
		"report.consume_by_model_daily",
		"report.token_usage_distribution",
		"report.error_logs_recent",
		"maintenance.purge_old_logs",
		"maintenance.purge_old_quota_data",
		"channels_list_all",
		"channels_list_enabled",
		"report.error_count_by_channel",
		"dashboard.kpi_summary",
		"dashboard.rank_by_channel",
		"dashboard.rank_by_user",
		"dashboard.rank_by_token",
		"dashboard.rank_by_model",
		"dashboard.trend_daily",
		"dashboard.user_list",
	}
	for _, name := range expected {
		if _, ok := seen[name]; !ok {
			t.Fatalf("missing expected seed: %s", name)
		}
	}
}
