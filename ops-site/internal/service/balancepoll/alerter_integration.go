package balancepoll

import (
	"fmt"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type Alert struct {
	Type     string
	DedupKey string
	Title    string
	Message  string
	Severity string
}

func (p *Poller) checkAndAlert(stationID int64, stationName string, balance float64, currentStatus string) {
	if p.alerter == nil {
		return
	}

	// 获取上一次状态
	var lastHistory opsdb.BalanceHistory
	err := p.db.Where("station_id = ?", stationID).
		Where("status IS NOT NULL").
		Order("ts DESC").
		Offset(1).
		First(&lastHistory).Error

	if err != nil {
		// 没有上一次记录，不触发告警
		return
	}

	lastStatus := lastHistory.Status.String

	// 状态跳变检测：从非 insufficient 跳到 insufficient
	if lastStatus != "insufficient" && currentStatus == "insufficient" {
		alert := Alert{
			Type:     "balance_insufficient",
			DedupKey: fmt.Sprintf("balance:%d:insufficient", stationID),
			Title:    fmt.Sprintf("站点 %s 余额不足", stationName),
			Message:  fmt.Sprintf("当前余额: %.2f USD", balance),
			Severity: "high",
		}
		p.alerter.Send(alert)
	}
}
