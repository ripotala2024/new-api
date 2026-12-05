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
	// Managed startup and online saves enforce the observed cgroup ceiling.
	MaxDuckDBMemoryMB = 32768
	DefaultDuckDBSpillMB = 256
)

type Config struct {
	SyncIntervalSeconds int
	CorrectionSeconds int
	IOBytesPerSecond int
	IOOpsPerSecond int
	DuckDBMemoryMB int
	Timezone string
	Threads int
	DuckDBSpillMB int
}

func Load() (Config,error){return LoadFrom(os.LookupEnv)}

// LoadFrom validates a candidate without mutating the process environment.
func LoadFrom(lookup func(string)(string,bool)) (Config, error) {
	c := Config{DefaultSyncInterval, DefaultCorrection, DefaultIOBytes, 0, DefaultDuckDBMemoryMB, "Asia/Shanghai", 1, DefaultDuckDBSpillMB}
	for _, field := range []struct { name string; dst *int }{
		{"ANALYTICS_SYNC_INTERVAL_SECONDS", &c.SyncIntervalSeconds},
		{"ANALYTICS_CORRECTION_SECONDS", &c.CorrectionSeconds},
		{"ANALYTICS_IO_BYTES_PER_SEC", &c.IOBytesPerSecond},
		{"ANALYTICS_IO_OPS_PER_SEC", &c.IOOpsPerSecond},
		{"ANALYTICS_DUCKDB_MEMORY_MB", &c.DuckDBMemoryMB},
		{"ANALYTICS_DUCKDB_THREADS", &c.Threads},
		{"ANALYTICS_DUCKDB_SPILL_MB", &c.DuckDBSpillMB},
	} {
		if value, ok := lookup(field.name); ok {
			n, err := strconv.Atoi(value)
			if err != nil { return Config{}, fmt.Errorf("%s must be an integer", field.name) }
			*field.dst = n
		}
	}
	return c, c.Validate()
}

// Persisted settings predating spill control have a zero field.
func (c Config) WithDefaults() Config { if c.DuckDBSpillMB==0{c.DuckDBSpillMB=DefaultDuckDBSpillMB}; return c }
func (c Config) Validate() error {
	c=c.WithDefaults()
	switch {
	case c.SyncIntervalSeconds < 60 || c.SyncIntervalSeconds > 3600:
		return fmt.Errorf("sync interval outside 60..3600 seconds")
	case c.CorrectionSeconds < DefaultCorrection || c.CorrectionSeconds > 86400:
		return fmt.Errorf("correction window outside 300..86400 seconds")
	case c.IOBytesPerSecond < 1 || c.IOBytesPerSecond > 1_000_000_000:
		return fmt.Errorf("invalid I/O byte budget")
	case c.IOOpsPerSecond < 0 || c.IOOpsPerSecond > 100_000:
		return fmt.Errorf("invalid application operation budget")
	case c.DuckDBMemoryMB < 128 || c.DuckDBMemoryMB > MaxDuckDBMemoryMB:
		return fmt.Errorf("DuckDB budget outside 128..%d MB bounds", MaxDuckDBMemoryMB)
	case c.DuckDBSpillMB < 256 || c.DuckDBSpillMB > 65536:
		return fmt.Errorf("DuckDB spill budget outside 256..65536 MB")
	case c.Timezone != "Asia/Shanghai" || c.Threads < 1 || c.Threads > 4:
		return fmt.Errorf("requires Asia/Shanghai and 1..4 DuckDB threads")
	}
	return nil
}
