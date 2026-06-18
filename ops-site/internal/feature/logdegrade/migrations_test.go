package logdegrade

import (
	"strings"
	"testing"
)

func TestMigrationsAddRuleColumns(t *testing.T) {
	all := strings.Join(Migrations(), "\n")
	for _, c := range []string{"status_codes", "message_regex", "priority"} {
		if !strings.Contains(all, c) {
			t.Fatalf("迁移缺少新列 %q", c)
		}
	}
}
