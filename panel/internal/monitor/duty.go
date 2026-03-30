package monitor

import (
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
)

type DutyChecker struct{}

func NewDutyChecker() *DutyChecker {
	return &DutyChecker{}
}

func (d *DutyChecker) IsOnDuty(cfg *store.DutyConfig, now time.Time) bool {
	switch cfg.ManualOverride {
	case 1:
		return true
	case 2:
		return false
	}

	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	localNow := now.In(loc)

	weekday := int(localNow.Weekday())
	if weekday == 0 {
		weekday = 7
	}
	workDays := parseWorkDays(cfg.WorkDays)
	if !workDays[weekday] {
		return false
	}

	startH, startM := parseTime(cfg.WorkStart)
	endH, endM := parseTime(cfg.WorkEnd)

	nowMinutes := localNow.Hour()*60 + localNow.Minute()
	startMinutes := startH*60 + startM
	endMinutes := endH*60 + endM

	return nowMinutes >= startMinutes && nowMinutes < endMinutes
}

func parseWorkDays(s string) map[int]bool {
	m := make(map[int]bool)
	for _, part := range strings.Split(s, ",") {
		if d, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
			m[d] = true
		}
	}
	return m
}

func parseTime(s string) (int, int) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, 0
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	return h, m
}
