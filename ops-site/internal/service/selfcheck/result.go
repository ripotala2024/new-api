package selfcheck

import "time"

type Severity string

const (
	SevHealthy  Severity = "healthy"
	SevDegraded Severity = "degraded"
	SevCritical Severity = "critical"
)

type CheckName string

const (
	CheckPG       CheckName = "mainstation_pg"
	CheckAdmin    CheckName = "mainstation_admin_api"
	CheckChannels CheckName = "alert_channels"
	CheckArchive  CheckName = "prior_month_archive"
)

type CheckFailure struct {
	Name     CheckName
	Err      error
	Critical bool
}

type ChannelResult struct {
	Channel string
	OK      bool
	Err     error
}

type ChannelStats struct {
	Total  int
	OK     int
	Failed int
}

type RunResult struct {
	Severity     Severity
	Failures     []CheckFailure
	ChannelStats ChannelStats
	Timestamp    time.Time
}
