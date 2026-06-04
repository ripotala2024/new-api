package balancepoll

import (
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func (p *Poller) evaluateStatus(stationID int64, balance float64) string {
	var threshold opsdb.BalanceThreshold
	if err := p.db.Where("station_id = ?", stationID).First(&threshold).Error; err != nil {
		return "unknown"
	}

	if balance >= threshold.SufficientMin {
		return "sufficient"
	} else if balance >= threshold.WarningMin {
		return "warning"
	} else {
		return "insufficient"
	}
}
