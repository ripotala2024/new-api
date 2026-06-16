package logdegrade

import "testing"

func TestFilterByChannel(t *testing.T) {
	logs := []ErrorLog{
		{ID: 1, ChannelID: 10}, {ID: 2, ChannelID: 20}, {ID: 3, ChannelID: 10},
	}
	t.Run("筛选指定渠道", func(t *testing.T) {
		got := FilterByChannel(logs, 10)
		if len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
			t.Fatalf("filter mismatch: %+v", got)
		}
	})
	t.Run("channel0不筛", func(t *testing.T) {
		if got := FilterByChannel(logs, 0); len(got) != 3 {
			t.Fatalf("want all 3, got %d", len(got))
		}
	})
}

func TestErrorLogsToProbes(t *testing.T) {
	logs := []ErrorLog{{ID: 1, CreatedAt: 100}, {ID: 2, CreatedAt: 200}}
	probes := ErrorLogsToProbes(logs)
	if len(probes) != 2 {
		t.Fatalf("want 2 probes, got %d", len(probes))
	}
	for _, p := range probes {
		if p.Success {
			t.Errorf("error log probe must be Success=false: %+v", p)
		}
	}
	if probes[0].ID != 1 || probes[0].TS != 100 {
		t.Errorf("probe field mapping mismatch: %+v", probes[0])
	}
}

func TestDedupKey(t *testing.T) {
	if got := DedupKey(3, 42); got != "degrade:3:42" {
		t.Errorf("DedupKey=%q want degrade:3:42", got)
	}
}
