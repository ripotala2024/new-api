// Package config defines the approved P1 resource contract. It has no network access.
package config

import (
	"fmt"
	"os"
	"strconv"
)

const (
	DefaultSyncInterval = 120
	DefaultCorrection = 300
	DefaultIOBytes = 4_000_000
	DefaultDuckDBMemoryMB = 400
)

type Config struct {
	SyncIntervalSeconds int
	CorrectionSeconds int
	IOBytesPerSecond int
	IOOpsPerSecond int
	DuckDBMemoryMB int
	Timezone string
	Threads int
}

func Load() (Config, error) {
	c := Config{DefaultSyncInterval, DefaultCorrection, DefaultIOBytes, 0, DefaultDuckDBMemoryMB, "Asia/Shanghai", 1}
	for _, field := range []struct { name string; dst *int }{
		{"ANALYTICS_SYNC_INTERVAL_SECONDS", &c.SyncIntervalSeconds},
		{"ANALYTICS_CORRECTION_SECONDS", &c.CorrectionSeconds},
		{"ANALYTICS_IO_BYTES_PER_SEC", &c.IOBytesPerSecond},
		{"ANALYTICS_IO_OPS_PER_SEC", &c.IOOpsPerSecond},
		{"ANALYTICS_DUCKDB_MEMORY_MB", &c.DuckDBMemoryMB},
	} {
		if value, ok := os.LookupEnv(field.name); ok {
			n, err := strconv.Atoi(value)
			if err != nil { return Config{}, fmt.Errorf("%s must be an integer", field.name) }
			*field.dst = n
		}
	}
	return c, c.Validate()
}

func (c Config) Validate() error {
	switch {
	case c.SyncIntervalSeconds < 60 || c.SyncIntervalSeconds > 3600:
		return fmt.Errorf("sync interval outside 60..3600 seconds")
	case c.CorrectionSeconds < DefaultCorrection || c.CorrectionSeconds > 86400:
		return fmt.Errorf("correction window outside 300..86400 seconds")
	case c.IOBytesPerSecond < 1 || c.IOBytesPerSecond > 1_000_000_000:
		return fmt.Errorf("invalid I/O byte budget")
	case c.IOOpsPerSecond < 0 || c.IOOpsPerSecond > 100_000:
		return fmt.Errorf("invalid application operation budget")
	case c.DuckDBMemoryMB < 128 || c.DuckDBMemoryMB > 500:
		return fmt.Errorf("DuckDB budget outside P1 128..500 MB bounds")
	case c.Timezone != "Asia/Shanghai" || c.Threads != 1:
		return fmt.Errorf("P1 requires Asia/Shanghai and one DuckDB thread")
	}
	return nil
}
