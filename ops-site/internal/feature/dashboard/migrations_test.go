package dashboard

import (
	"strings"
	"testing"
)

func TestMigrationsIncludeChannelTables(t *testing.T) {
	all := strings.Join(Migrations(), "\n")
	for _, want := range []string{
		"channel_snapshot_5min", "channel_daily",
		"idx_channel_snapshot_5min", "idx_channel_daily",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("Migrations 缺少 %q", want)
		}
	}
}
