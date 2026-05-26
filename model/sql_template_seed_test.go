package model

import "testing"

func TestSqlTemplateSeedItems(t *testing.T) {
	seeds := sqlTemplateSeedItems()
	if len(seeds) != 7 {
		t.Fatalf("expected 7 sql template seeds, got %d", len(seeds))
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
	}
	for _, name := range expected {
		if _, ok := seen[name]; !ok {
			t.Fatalf("missing expected seed: %s", name)
		}
	}
}
