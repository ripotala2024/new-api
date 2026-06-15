package balancepoll

import (
	"fmt"
	"time"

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

func (p *Poller) CheckPersistentInsufficient() error {
	if p.alerter == nil {
		return nil
	}

	var stations []opsdb.UpstreamStation
	if err := p.db.Where("enabled = ?", true).Find(&stations).Error; err != nil {
		return err
	}

	for _, station := range stations {
		// 查询最近 6 小时的历史记录
		var histories []opsdb.BalanceHistory
		sixHoursAgo := time.Now().Add(-6 * time.Hour)
		err := p.db.Where("station_id = ?", station.ID).
			Where("ts >= ?", sixHoursAgo).
			Where("status IS NOT NULL").
			Order("ts ASC").
			Find(&histories).Error

		if err != nil || len(histories) == 0 {
			continue
		}

		// 检查是否持续 insufficient
		allInsufficient := true
		for _, h := range histories {
			if h.Status.String != "insufficient" {
				allInsufficient = false
				break
			}
		}

		if allInsufficient {
			alert := Alert{
				Type:     "balance_persistent_insufficient",
				DedupKey: fmt.Sprintf("balance:%d:persistent_insufficient", station.ID),
				Title:    fmt.Sprintf("站点 %s 余额持续不足", station.Name),
				Message:  fmt.Sprintf("已持续 6 小时处于不足状态，请尽快充值"),
				Severity: "critical",
			}
			p.alerter.Send(alert)
		}

		time.Sleep(500 * time.Millisecond)
	}

	return nil
}
