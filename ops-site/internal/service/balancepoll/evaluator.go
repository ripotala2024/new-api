package balancepoll

import (
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func (p *Poller) evaluateStatus(channelID int64, balance float64) string {
	var threshold opsdb.BalanceThreshold
	if err := p.db.Where("channel_id = ?", channelID).First(&threshold).Error; err != nil {
		return "unknown"
	}

	if balance >= threshold.EnoughAbove {
		return "sufficient"
	} else if balance >= threshold.WarnBelow {
		return "warning"
	} else {
		return "insufficient"
	}
}
