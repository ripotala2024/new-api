package config

import "testing"

func TestApprovedDefaults(t *testing.T) {
	for _, k := range []string{"ANALYTICS_SYNC_INTERVAL_SECONDS","ANALYTICS_CORRECTION_SECONDS","ANALYTICS_IO_BYTES_PER_SEC","ANALYTICS_IO_OPS_PER_SEC","ANALYTICS_DUCKDB_MEMORY_MB","ANALYTICS_DUCKDB_THREADS","ANALYTICS_DUCKDB_SPILL_MB"} {
		// Explicit default values isolate this test from the invoking environment.
		defaults := map[string]string{"ANALYTICS_SYNC_INTERVAL_SECONDS":"120","ANALYTICS_CORRECTION_SECONDS":"300","ANALYTICS_IO_BYTES_PER_SEC":"4000000","ANALYTICS_IO_OPS_PER_SEC":"0","ANALYTICS_DUCKDB_MEMORY_MB":"400","ANALYTICS_DUCKDB_THREADS":"1","ANALYTICS_DUCKDB_SPILL_MB":"256"}
		t.Setenv(k, defaults[k])
	}
	c, err := Load()
	if err != nil || c.IOBytesPerSecond != 4_000_000 || c.SyncIntervalSeconds != 120 || c.CorrectionSeconds != 300 || c.Threads != 1 || c.Timezone != "Asia/Shanghai" { t.Fatalf("defaults: %+v %v", c, err) }
	t.Setenv("ANALYTICS_SYNC_INTERVAL_SECONDS","180")
	c, err = Load()
	if err != nil || c.SyncIntervalSeconds != 180 { t.Fatalf("interval: %+v %v",c,err) }
	t.Setenv("ANALYTICS_DUCKDB_MEMORY_MB","512")
	if c,err=Load();err!=nil||c.DuckDBMemoryMB!=512{t.Fatalf("512 MB: %+v %v",c,err)}
	t.Setenv("ANALYTICS_DUCKDB_MEMORY_MB","800")
	if c,err=Load();err!=nil||c.DuckDBMemoryMB!=800{t.Fatalf("800 MB syntax: %+v %v",c,err)}
	t.Setenv("ANALYTICS_DUCKDB_MEMORY_MB","32769")
	if _, err = Load(); err == nil { t.Fatal("oversized memory budget accepted") }
}
